package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"fervidbudget/internal/money"
)

// CR-03/05 W2-2: adversarial store tests for Accounts review, deductions and
// statutory payments. Races, the switch flipped mid-flight, money
// invariants over many mixed requests, report month grouping across time
// zones, and validation at the edges.

// cr5Race runs fns at the same instant and returns their errors in order.
func cr5Race(fns ...func() error) []error {
	start := make(chan struct{})
	errs := make([]error, len(fns))
	var wg sync.WaitGroup
	// Launch in a random order: the scheduler tends to run the goroutine
	// started last first, which would make one side always win.
	for _, i := range rand.Perm(len(fns)) {
		wg.Add(1)
		go func(i int, fn func() error) {
			defer wg.Done()
			<-start
			errs[i] = fn()
		}(i, fns[i])
	}
	close(start)
	wg.Wait()
	return errs
}

// cr5OneWinner asserts exactly one nil error and returns its index.
func cr5OneWinner(t *testing.T, errs []error) int {
	t.Helper()
	win := -1
	for i, err := range errs {
		if err == nil {
			if win >= 0 {
				t.Fatalf("two winners: %d and %d (%v)", win, i, errs)
			}
			win = i
			continue
		}
		if !errors.Is(err, ErrValidation) && !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrAlreadyReserved) && !errors.Is(err, ErrRequestNotApproved) {
			t.Errorf("loser %d failed with an unexpected error: %v", i, err)
		}
		if strings.Contains(strings.ToLower(err.Error()), "locked") || strings.Contains(strings.ToLower(err.Error()), "busy") {
			t.Errorf("loser %d hit the database lock: %v", i, err)
		}
	}
	if win < 0 {
		t.Fatalf("no winner: %v", errs)
	}
	return win
}

// cr5Writable proves the database still takes a write promptly.
func cr5Writable(t *testing.T, s *Store, admin User) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		v, err := s.AppSetting(context.Background(), SettingAccountsReview)
		if err != nil {
			done <- err
			return
		}
		done <- s.SetAppSetting(context.Background(), admin, SettingAccountsReview, v)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("write after the race: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("write after the race blocked: the write lock is wedged")
	}
}

// cr5Integrity checks the whole database for half-written CR-03/05 state.
func cr5Integrity(t *testing.T, s *Store) {
	t.Helper()
	checks := []struct{ name, q string }{
		{"orphan payment_deductions", `SELECT COUNT(*) FROM payment_deductions WHERE payment_id NOT IN (SELECT id FROM payments)`},
		{"orphan payment_splits", `SELECT COUNT(*) FROM payment_splits WHERE payment_id NOT IN (SELECT id FROM payments)`},
		{"orphan request_deductions", `SELECT COUNT(*) FROM request_deductions WHERE request_id NOT IN (SELECT id FROM payment_requests)`},
		{"orphan request_splits", `SELECT COUNT(*) FROM request_splits WHERE request_id NOT IN (SELECT id FROM payment_requests)`},
		{"deductions_total differs from its lines", `SELECT COUNT(*) FROM payments py WHERE py.deductions_total <>
			(SELECT COALESCE(SUM(amount),0) FROM payment_deductions WHERE payment_id=py.id)`},
		{"split lines not summing to the payment", `SELECT COUNT(*) FROM payments py WHERE EXISTS(SELECT 1 FROM payment_splits WHERE payment_id=py.id)
			AND py.amount <> (SELECT SUM(amount) FROM payment_splits WHERE payment_id=py.id)`},
		{"negative split share", `SELECT COUNT(*) FROM payment_splits WHERE amount<0`},
		{"bank amount not positive", `SELECT COUNT(*) FROM payments WHERE amount - deductions_total <= 0`},
		{"paid over the approved amount", `SELECT COUNT(*) FROM payment_requests r WHERE
			(SELECT COALESCE(SUM(amount),0) FROM payments WHERE request_id=r.id AND voided_at IS NULL) > COALESCE(r.approved_amount,r.amount)`},
		{"processing with no holder", `SELECT COUNT(*) FROM payment_requests WHERE status='processing' AND processing_by IS NULL`},
		{"in review but still held", `SELECT COUNT(*) FROM payment_requests WHERE status='accounts_review' AND (processing_by IS NOT NULL OR assigned_by IS NOT NULL)`},
		// R1-10: a payment takes its request's deduction lines over, so a
		// settled request has none left for a later payment to carry again.
		{"deduction lines left on a settled request", `SELECT COUNT(*) FROM request_deductions rd JOIN payment_requests r ON r.id=rd.request_id
			WHERE r.status IN ('completed','completed_partial','partial_review')`},
	}
	for _, c := range checks {
		var n int
		if err := s.DB().QueryRow(c.q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if n != 0 {
			t.Errorf("integrity: %s (%d rows)", c.name, n)
		}
	}
}

func cr5Count(t *testing.T, s *Store, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := s.DB().QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// ---------------------------------------------------------------- races

// Five Accounts Managers approve the same request at once, each with their
// own deductions and assignee: one wins, and what is saved is exactly the
// winner's decision, never a mix.
func TestAdvRaceFiveAccountsManagersApprove(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ams := []User{f.am}
	for i := 0; i < 4; i++ {
		ams = append(ams, withRole(t, f.s, f.admin, fmt.Sprintf("am%d@example.com", i), fmt.Sprintf("AM %d", i), "Accounts Manager"))
	}
	for round := 0; round < 3; round++ {
		id := f.inReview(t, nil)
		rev := f.revision(t, id)
		var fns []func() error
		decisions := make([]AccountsDecision, len(ams))
		for i, am := range ams {
			assignee := f.acc1.ID
			if i%2 == 1 {
				assignee = f.acc2.ID
			}
			decisions[i] = AccountsDecision{AssigneeID: assignee, Revision: rev, Note: am.Name,
				Deductions: []Deduction{{Kind: "tds", Section: "194C", Amount: int64(100000 * (i + 1))}, {Kind: "gst", Amount: int64(1000 * (i + 1))}}}
			am, d := am, decisions[i]
			fns = append(fns, func() error { return f.s.AccountsApprove(context.Background(), am, id, d, true) })
		}
		errs := cr5Race(fns...)
		win := cr5OneWinner(t, errs)
		for i, err := range errs {
			if i != win && !strings.Contains(err.Error(), "Already decided by "+ams[win].Name) {
				t.Errorf("loser %d: %v, want 'Already decided by %s'", i, err, ams[win].Name)
			}
		}
		ds, err := f.s.RequestDeductions(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		want := decisions[win].Deductions
		if len(ds) != 2 || ds[0].Amount != want[0].Amount || ds[1].Amount != want[1].Amount {
			t.Fatalf("saved deductions %+v, want the winner's %+v", ds, want)
		}
		req, _ := f.s.Request(context.Background(), id)
		if req.ProcessingBy == nil || *req.ProcessingBy != decisions[win].AssigneeID || req.AssignNote != ams[win].Name ||
			req.AccountsReviewedBy == nil || *req.AccountsReviewedBy != ams[win].ID {
			t.Fatalf("saved decision %+v is not the winner's (%s)", req, ams[win].Name)
		}
		if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='accounts_approve'`, id); n != 1 {
			t.Fatalf("%d approval audit rows, want 1", n)
		}
	}
	cr5Integrity(t, f.s)
	cr5Writable(t, f.s, f.admin)
}

// Approve-and-assign against send-back on the same request, repeatedly: one
// wins each time and the request is wholly in one state or the other.
func TestAdvRaceApproveVsSendBack(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	am2 := withRole(t, f.s, f.admin, "meera@example.com", "Meera Das", "Accounts Manager")
	wins := map[int]int{}
	for round := 0; round < 8; round++ {
		id := f.inReview(t, nil)
		rev := f.revision(t, id)
		errs := cr5Race(
			func() error {
				return f.s.AccountsApprove(context.Background(), f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: reviewTDS2000, Revision: rev}, true)
			},
			func() error {
				return f.s.AccountsSendBack(context.Background(), am2, id, "Invoice is for another block", rev, 0, true)
			},
		)
		win := cr5OneWinner(t, errs)
		wins[win]++
		req, err := f.s.Request(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		switch win {
		case 0:
			if req.Status != "processing" || req.ApprovedAmount == nil || req.ProcessingBy == nil || req.AssignedBy == nil {
				t.Fatalf("approve won but request reads %+v", req)
			}
		case 1:
			if req.Status != "pending" || req.ApprovedAmount != nil || req.ApprovedBy != nil || req.ProcessingBy != nil || req.AssignedBy != nil || req.AccountsReviewedBy != nil {
				t.Fatalf("send back won but request reads status %q approved %v holder %v assigned %v reviewed %v",
					req.Status, req.ApprovedAmount, req.ProcessingBy, req.AssignedBy, req.AccountsReviewedBy)
			}
			if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM request_deductions WHERE request_id=?`, id); n != 0 {
				t.Fatalf("send back won but the loser's deductions were saved (%d lines)", n)
			}
		}
	}
	t.Logf("approve won %d, send back won %d", wins[0], wins[1])
	cr5Integrity(t, f.s)
	cr5Writable(t, f.s, f.admin)
}

// The requester asks to cancel while the Accounts Manager approves it. Either
// the ask lands first, and the approval is refused, or the approval lands
// first and the ask then freezes the assigned request (decision 12): the
// assignee keeps it, and a declined cancellation hands it back to them. The
// request is never half in one state and half in the other.
func TestAdvRaceApproveVsCancellationRequest(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	for round := 0; round < 8; round++ {
		id := f.inReview(t, nil)
		rev := f.revision(t, id)
		errs := cr5Race(
			func() error {
				return f.s.AccountsApprove(context.Background(), f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: reviewTDS2000, Revision: rev}, true)
			},
			func() error {
				return f.s.RequestCancellation(context.Background(), f.requester, id, "Vendor cancelled the order")
			},
		)
		if errs[1] != nil {
			t.Fatalf("the ask to cancel failed: %v", errs[1])
		}
		req, _ := f.s.Request(context.Background(), id)
		var pre string
		if err := f.s.DB().QueryRow(`SELECT pre_cancel_status FROM payment_requests WHERE id=?`, id).Scan(&pre); err != nil {
			t.Fatal(err)
		}
		if req.Status != "cancellation_requested" {
			t.Fatalf("after both: status %q", req.Status)
		}
		if errs[0] == nil {
			// Approved first: frozen while assigned, the holder kept.
			if pre != "processing" || req.ProcessingBy == nil || *req.ProcessingBy != f.acc1.ID {
				t.Fatalf("approve then ask: pre %q holder %v", pre, req.ProcessingBy)
			}
			if err := f.s.DecideCancellation(context.Background(), f.manager, id, false, "still owed"); err != nil {
				t.Fatal(err)
			}
			if back, _ := f.s.Request(context.Background(), id); back.Status != "processing" || back.ProcessingBy == nil || *back.ProcessingBy != f.acc1.ID {
				t.Fatalf("declined: status %q holder %v, want processing with acc1", back.Status, back.ProcessingBy)
			}
			continue
		}
		if !errors.Is(errs[0], ErrValidation) {
			t.Fatalf("approve after the ask failed with %v", errs[0])
		}
		if pre != "accounts_review" || req.ProcessingBy != nil || req.AssignedBy != nil {
			t.Fatalf("cancel won: status %q pre %q holder %v", req.Status, pre, req.ProcessingBy)
		}
		if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM request_deductions WHERE request_id=?`, id); n != 0 {
			t.Fatalf("cancel won but deductions were saved")
		}
		// Declining puts it back in review, where it can still be approved.
		if err := f.s.DecideCancellation(context.Background(), f.manager, id, false, "still owed"); err != nil {
			t.Fatal(err)
		}
		if err := f.s.AccountsApprove(context.Background(), f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true); err != nil {
			t.Fatalf("approve after a declined cancellation: %v", err)
		}
	}
	cr5Integrity(t, f.s)
	cr5Writable(t, f.s, f.admin)
}

// cr5Assigned puts a fresh request through review to acc1 with ds.
func (f *reviewFixture) cr5Assigned(t *testing.T, ds []Deduction) int64 {
	t.Helper()
	id := f.inReview(t, nil)
	if err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: ds, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	return id
}

// The assignee releases it while recording its payment.
func TestAdvRaceReleaseVsPayment(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	for round := 0; round < 8; round++ {
		id := f.cr5Assigned(t, reviewTDS2000)
		key := fmt.Sprintf("k-%d", round)
		var payID int64
		errs := cr5Race(
			func() error {
				_, err := f.s.ReleaseRequest(context.Background(), f.acc1, id, "bank amount must differ", true, false)
				return err
			},
			func() error {
				var err error
				payID, err = f.s.RecordPaymentForRequest(context.Background(), f.acc1, id,
					PaymentInput{PaidOn: todayISO(), Amount: 9800000, PaymentMode: "neft", ReferenceNo: "UTR" + key, SubmissionKey: key}, "settled", "", nil)
				return err
			},
		)
		win := cr5OneWinner(t, errs)
		req, _ := f.s.Request(context.Background(), id)
		pays := cr5Count(t, f.s, `SELECT COUNT(*) FROM payments WHERE request_id=?`, id)
		switch win {
		case 0:
			if req.Status != "accounts_review" || pays != 0 {
				t.Fatalf("release won: status %q, %d payments", req.Status, pays)
			}
		case 1:
			if req.Status != "completed" || pays != 1 || req.PaidAmount != 10000000 {
				t.Fatalf("payment won: status %q, %d payments, paid %d", req.Status, pays, req.PaidAmount)
			}
			if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM payment_deductions WHERE payment_id=?`, payID); n != 1 {
				t.Fatalf("payment carries %d deduction lines", n)
			}
		}
	}
	cr5Integrity(t, f.s)
	cr5Writable(t, f.s, f.admin)
}

// The same payment submitted twice at once (two tabs, two keys), settled and
// as installments: one is recorded, carrying the deductions once.
func TestAdvRaceDoublePaymentWithDeductions(t *testing.T) {
	for _, settlement := range []string{"settled", "installment", "partial"} {
		t.Run(settlement, func(t *testing.T) {
			f := newReviewFixture(t)
			f.enable(t, true)
			ds := []Deduction{{Kind: "tds", Section: "194J", Amount: 1000000}, {Kind: "tcs", Amount: 10000}, {Kind: "gst", Amount: 180000}}
			for round := 0; round < 5; round++ {
				id := f.cr5Assigned(t, ds)
				bank := int64(10000000 - 1190000)
				reason := ""
				if settlement != "settled" {
					bank = 3000000
				}
				if settlement == "partial" {
					reason = "Vendor short-supplied"
				}
				pay := func(key string) func() error {
					return func() error {
						_, err := f.s.RecordPaymentForRequest(context.Background(), f.acc1, id,
							PaymentInput{PaidOn: todayISO(), Amount: bank, PaymentMode: "neft", ReferenceNo: "UTR-" + key, SubmissionKey: key}, settlement, reason, nil)
						return err
					}
				}
				cr5OneWinner(t, cr5Race(pay(fmt.Sprintf("a%d", round)), pay(fmt.Sprintf("b%d", round))))
				if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM payments WHERE request_id=?`, id); n != 1 {
					t.Fatalf("%d payments recorded", n)
				}
				if got := cr5Count(t, f.s, `SELECT deductions_total FROM payments WHERE request_id=?`, id); got != 1190000 {
					t.Fatalf("deductions_total = %d", got)
				}
				if got := cr5Count(t, f.s, `SELECT amount FROM payments WHERE request_id=?`, id); got != bank+1190000 {
					t.Fatalf("settled amount = %d, want bank %d + deductions", got, bank)
				}
			}
			cr5Integrity(t, f.s)
			cr5Writable(t, f.s, f.admin)
		})
	}
}

// A split EPF statutory request paid twice at once: one payment, its split
// lines sum to it, each head charged its line.
func TestAdvRaceDoubleSplitStatutoryPayment(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	admin := seedUser(t, s, "root@example.com", "Root", "admin")
	for round := 0; round < 4; round++ {
		id := seedStatutoryRequest(t, s, f, 700+round, "epf", 1000001, f.line(t, s, f.headA, 333333), f.line(t, s, f.headB, 666668))
		if err := s.ReserveRequest(t.Context(), f.acc, id); err != nil {
			t.Fatal(err)
		}
		if err := backdateApproval(t.Context(), s.DB(), id, "2026-06-15"); err != nil {
			t.Fatal(err)
		}
		pay := func(key string, amount int64, settlement string) func() error {
			return func() error {
				_, err := s.RecordPaymentForRequest(context.Background(), f.acc, id,
					PaymentInput{PaidOn: "2026-06-15", Amount: amount, PaymentMode: "neft", ReferenceNo: "CH-" + key, SubmissionKey: key}, settlement, "", nil)
				return err
			}
		}
		cr5OneWinner(t, cr5Race(pay(fmt.Sprintf("x%d", round), 1000001, "settled"), pay(fmt.Sprintf("y%d", round), 400000, "installment")))
	}
	got, total := gridActuals(t, s)
	paid := cr5Count(t, s, `SELECT COALESCE(SUM(amount),0) FROM payments`)
	if total != paid || got[f.headA]+got[f.headB] != paid {
		t.Fatalf("grid total %d (A %d + B %d) vs paid %d", total, got[f.headA], got[f.headB], paid)
	}
	cr5Integrity(t, s)
	cr5Writable(t, s, admin)
}

// ---------------------------------------------------------------- switch

// Managers approve while an admin flips the switch back and forth. Every
// approval lands in exactly one of the two states, and its history line
// says which.
func TestAdvSwitchFlippedDuringApprovals(t *testing.T) {
	f := newReviewFixture(t)
	const n = 16
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = auditRequest(t, f.s, f.requester, f.manager, f.headID, 500000)
	}
	var fns []func() error
	for _, id := range ids {
		id := id
		fns = append(fns, func() error { return f.s.ApproveRequest(context.Background(), f.manager, id, 500000, "") })
	}
	for i := 0; i < 8; i++ {
		v := fmt.Sprint(i % 2)
		fns = append(fns, func() error { return f.s.SetAppSetting(context.Background(), f.admin, SettingAccountsReview, v) })
	}
	for i, err := range cr5Race(fns...) {
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	for _, id := range ids {
		st := requestStatus(t, f.s, id)
		sum := lastAuditSummary(t, f.s, id, "approve")
		inReview := strings.Contains(sum, "Now waiting for Accounts review")
		if (st == "accounts_review") != inReview || (st != "accounts_review" && st != "approved") {
			t.Fatalf("request %d is %q but its history says %q", id, st, sum)
		}
	}
	cr5Integrity(t, f.s)
	cr5Writable(t, f.s, f.admin)
}

// On, off, on: what entered review stays actionable in review; what was
// approved while off stays in the open pool for any accountant; plain
// Accounts can never take a review row.
func TestAdvSwitchOnOffOnKeepsEachRowWhereItWas(t *testing.T) {
	f := newReviewFixture(t)
	ctx := context.Background()
	f.enable(t, true)
	a := auditRequest(t, f.s, f.requester, f.manager, f.headID, 500000)
	if err := f.s.ApproveRequest(ctx, f.manager, a, 500000, ""); err != nil {
		t.Fatal(err)
	}
	f.enable(t, false)
	b := auditRequest(t, f.s, f.requester, f.manager, f.headID, 500000)
	if err := f.s.ApproveRequest(ctx, f.manager, b, 500000, ""); err != nil {
		t.Fatal(err)
	}
	f.enable(t, true)
	if got := requestStatus(t, f.s, a); got != "accounts_review" {
		t.Fatalf("a = %q", got)
	}
	if got := requestStatus(t, f.s, b); got != "approved" {
		t.Fatalf("b = %q (approved while off must not be pulled into review)", got)
	}
	if err := f.s.ReserveRequest(ctx, f.acc2, a); !errors.Is(err, ErrRequestNotApproved) {
		t.Fatalf("plain Accounts reserving a review row = %v, want ErrRequestNotApproved", err)
	}
	if err := f.s.ReserveRequest(ctx, f.acc2, b); err != nil {
		t.Fatalf("reserving the in-flight approved row with the switch on: %v", err)
	}
	f.enable(t, false)
	if err := f.s.ReserveRequest(ctx, f.acc2, a); !errors.Is(err, ErrRequestNotApproved) {
		t.Fatalf("with the switch off a review row must still not be self-reserved: %v", err)
	}
	if err := f.s.AccountsApprove(ctx, f.am, a, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: reviewTDS2000[:0], Revision: f.revision(t, a)}, true); err != nil {
		t.Fatalf("approve a review row with the switch off: %v", err)
	}
	cr5Integrity(t, f.s)
}

// With the switch on, an installment on an assigned request must not put
// the balance in an open pool that any accountant can take: release and
// continue-after-partial both return to Accounts review (spec §7.1).
func TestAdvInstallmentWithSwitchOnStaysOutOfOpenPool(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := context.Background()
	id := f.cr5Assigned(t, reviewTDS2000)
	if _, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 4800000, PaymentMode: "neft", ReferenceNo: "UTR-I1"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	req, _ := f.s.Request(ctx, id)
	if req.Status == "approved" {
		err := f.s.ReserveRequest(ctx, f.acc2, id)
		t.Fatalf("installment with Accounts review on returns the request to the open 'approved' pool (assigned_by still set: %v); another accountant self-reserves it: ReserveRequest err=%v", req.AssignedBy != nil, err)
	}
	if req.Status != "accounts_review" || req.ProcessingBy != nil || req.AssignedBy != nil {
		t.Fatalf("after the installment: status %q holder %v assigned %v", req.Status, req.ProcessingBy, req.AssignedBy)
	}
}

// ---------------------------------------------------------- deductions

// Review -> partial payment with deductions -> continue -> review again:
// the first payment's deductions cannot change, a review with no new lines
// sends the second payment with none, the request settles at the gross and
// the grid counts it once. (Ruling R1-10: lines posted at the second review
// would be new deductions on the balance; r1_review_deductions_test.go.)
func TestAdvDeductionsLockedAcrossPartialAndContinue(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := context.Background()
	ds := []Deduction{{Kind: "tds", Section: "194C", Rate: "2", Amount: 200000}, {Kind: "other", Note: "retention", Amount: 300000}}
	id := f.cr5Assigned(t, ds)
	first, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 4500000, PaymentMode: "neft", ReferenceNo: "UTR-P1"}, "partial", "Half delivered", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a, d := paymentColumns(t, f.s, first); a != 5000000 || d != 500000 {
		t.Fatalf("first payment %d/%d", a, d)
	}
	if err := f.s.ContinuePartial(ctx, f.manager, id, "pay the balance"); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, f.s, id); got != "accounts_review" {
		t.Fatalf("continue after partial = %q, want accounts_review", got)
	}
	if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatalf("reassign with no new deductions: %v", err)
	}
	if lines, _ := f.s.PaymentDeductions(ctx, first); len(lines) != 2 || DeductionsTotal(lines) != 500000 {
		t.Fatalf("first payment's lines after the second review = %+v", lines)
	}
	// Bank over what is left is refused; the exact balance settles.
	if _, err := f.s.RecordPaymentForRequest(ctx, f.acc2, id, PaymentInput{PaidOn: todayISO(), Amount: 5000001, PaymentMode: "neft", ReferenceNo: "UTR-P2"}, "settled", "", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("overpay of the balance: %v", err)
	}
	second, err := f.s.RecordPaymentForRequest(ctx, f.acc2, id, PaymentInput{PaidOn: todayISO(), Amount: 5000000, PaymentMode: "neft", ReferenceNo: "UTR-P2"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a, d := paymentColumns(t, f.s, second); a != 5000000 || d != 0 {
		t.Fatalf("second payment %d/%d, want 5000000/0", a, d)
	}
	req, _ := f.s.Request(ctx, id)
	if req.Status != "completed" || req.PaidAmount != 10000000 {
		t.Fatalf("status %q paid %d", req.Status, req.PaidAmount)
	}
	if got := gridActual(t, f.s, todayISO()[:7], f.headID); got != 10000000 {
		t.Fatalf("grid = %d, want the gross once", got)
	}
	if n := cr5Count(t, f.s, `SELECT COALESCE(SUM(pd.amount),0) FROM payment_deductions pd JOIN payments py ON py.id=pd.payment_id WHERE py.request_id=?`, id); n != 500000 {
		t.Fatalf("deductions recorded across payments = %d, want 500000 once", n)
	}
	cr5Integrity(t, f.s)
}

// A deduction-carrying first payment that leaves less than the deductions
// for the bank: the net check is against what remains.
func TestAdvBankAmountBoundaries(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := context.Background()
	ds := []Deduction{{Kind: "tds", Amount: 9999999}} // leaves ₹0.01
	id := f.cr5Assigned(t, ds)
	for _, bank := range []int64{0, -1, 2} {
		if _, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: bank, PaymentMode: "neft", ReferenceNo: "UTR"}, "settled", "", nil); !errors.Is(err, ErrValidation) {
			t.Fatalf("bank %d: %v, want refused", bank, err)
		}
	}
	if _, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 1, PaymentMode: "neft", ReferenceNo: "UTR"}, "settled", "", nil); err != nil {
		t.Fatalf("one paisa to the bank: %v", err)
	}
	cr5Integrity(t, f.s)
}

// ----------------------------------------------------- money invariants

// Many mixed requests through the real writers: vendor requests with 0-3
// deduction lines paid in one go or two installments, EPF statutory
// requests split across 1-3 heads, TDS statutory payments, recoverables.
// The grid's spend always equals the gross of budget payments, deductions
// are never counted twice, split lines sum to their payment.
func TestAdvMoneyInvariantsAcrossMixedRequests(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := context.Background()
	rng := rand.New(rand.NewSource(20261127))
	heads := []int64{f.headID, seedHead(t, f.s, "Headquarters", "Staff"), seedHead(t, f.s, "Site B", "Labour")}
	const month = "2026-06"
	day := func() string { return fmt.Sprintf("%s-%02d", month, 1+rng.Intn(28)) }
	kinds := []string{"tds", "tcs", "gst", "other"}
	var wantSpend, wantDeducted int64
	payOnce := func(id, approved int64, ds []Deduction, holder User) {
		t.Helper()
		dedTotal := DeductionsTotal(ds)
		paidOn := day()
		if rng.Intn(2) == 0 {
			// Two installments: the deductions travel on the first only.
			firstGross := dedTotal + 1 + rng.Int63n(approved-dedTotal-1)
			if _, err := historicalSettlement(ctx, f.s, holder, id, PaymentInput{PaidOn: paidOn, Amount: firstGross - dedTotal, PaymentMode: "neft", ReferenceNo: "UTR"}, "installment", "", nil); err != nil {
				t.Fatalf("installment: %v", err)
			}
			switch requestStatus(t, f.s, id) {
			case "approved":
				if err := f.s.ReserveRequest(ctx, holder, id); err != nil {
					t.Fatal(err)
				}
			case "accounts_review":
				// R1-10: the lines already went on the first installment;
				// any posted now would come off the balance as well.
				if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: holder.ID, Revision: f.revision(t, id)}, true); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := historicalSettlement(ctx, f.s, holder, id, PaymentInput{PaidOn: paidOn, Amount: approved - firstGross, PaymentMode: "neft", ReferenceNo: "UTR"}, "settled", "", nil); err != nil {
				t.Fatalf("balance: %v", err)
			}
			return
		}
		if _, err := historicalSettlement(ctx, f.s, holder, id, PaymentInput{PaidOn: paidOn, Amount: approved - dedTotal, PaymentMode: "neft", ReferenceNo: "UTR"}, "settled", "", nil); err != nil {
			t.Fatalf("settle: %v", err)
		}
	}
	for i := 0; i < 40; i++ {
		head := heads[rng.Intn(len(heads))]
		amount := int64(10000 + rng.Intn(5_000_000_00))
		switch rng.Intn(4) {
		case 0, 1: // vendor invoice through review
			id := f.inReview(t, requestRow{"head_id": head, "project_id": projectOfHead(t, f.s, head), "amount": amount, "approved_amount": amount})
			var ds []Deduction
			left := amount / 2
			for k := rng.Intn(4); k > 0 && left > 1; k-- {
				a := 1 + rng.Int63n(left)
				left -= a
				ds = append(ds, Deduction{Kind: kinds[rng.Intn(len(kinds))], Section: "194C", Amount: a})
			}
			if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: ds, Revision: f.revision(t, id)}, true); err != nil {
				t.Fatalf("approve %d: %v", i, err)
			}
			payOnce(id, amount, ds, f.acc1)
			wantSpend += amount
			for _, d := range ds {
				if d.Kind == "tds" {
					wantDeducted += d.Amount
				}
			}
		case 2: // EPF split across 1-3 heads
			nLines := 1 + rng.Intn(3)
			id := f.inReview(t, requestRow{"type": "statutory", "statutory_category": "epf", "statutory_period": "2026-05",
				"head_id": heads[0], "project_id": projectOfHead(t, f.s, heads[0]), "amount": amount, "approved_amount": amount, "vendor_payee": "EPFO"})
			left := amount
			for k := 0; k < nLines; k++ {
				a := left
				if k < nLines-1 {
					a = 1 + rng.Int63n(left-int64(nLines-k-1))
				}
				left -= a
				h := heads[k]
				if _, err := f.s.DB().Exec(`INSERT INTO request_splits(request_id,project_id,head_id,amount,sort_order) VALUES(?,?,?,?,?)`, id, projectOfHead(t, f.s, h), h, a, k); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Revision: f.revision(t, id)}, true); err != nil {
				t.Fatalf("approve epf %d: %v", i, err)
			}
			payOnce(id, amount, nil, f.acc2)
			wantSpend += amount
		case 3: // TDS paid to the government: outside the budget
			id := f.inReview(t, requestRow{"type": "statutory", "statutory_category": "tds", "statutory_period": "2026-05",
				"head_id": nil, "project_id": nil, "amount": amount, "approved_amount": amount, "vendor_payee": "Income Tax Department (TDS)"})
			if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Revision: f.revision(t, id)}, true); err != nil {
				t.Fatalf("approve tds %d: %v", i, err)
			}
			payOnce(id, amount, nil, f.acc2)
		}
	}
	// A recoverable deposit on a head: never spend.
	rec := insertRequestRow(t, f.s, requestRow{"number": "PR-2026-009999", "status": "completed", "treatment": "recoverable", "type": "recoverable",
		"recoverable_category": "emd", "recoverable_category_id": recoverableCategoryID(t, f.s, "emd"), "head_id": heads[1], "project_id": projectOfHead(t, f.s, heads[1]),
		"amount": int64(777700), "approved_amount": int64(777700), "purpose": "EMD", "counterparty": "Metro", "expected_return_date": r4TextReturnDate,
		"repayment_notes": "Refund", "requester_id": f.requester.ID, "manager_id": f.manager.ID, "submitted_at": sqlNow})
	if _, err := f.s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,777700,'Metro',?,?,'settled')`, heads[1], month+"-10", f.acc1.ID, rec); err != nil {
		t.Fatal(err)
	}

	check := func(label string) {
		t.Helper()
		g, err := f.s.Grid(ctx, month, "", "")
		if err != nil {
			t.Fatal(err)
		}
		var sumRows int64
		for _, r := range g.Rows {
			sumRows += r.Actual
		}
		budgetPaid := cr5Count(t, f.s, `SELECT COALESCE(SUM(py.amount),0) FROM payments py LEFT JOIN payment_requests r ON r.id=py.request_id
			WHERE py.voided_at IS NULL AND COALESCE(r.treatment,'')<>'recoverable'
			AND NOT (COALESCE(r.type,'')='statutory' AND r.statutory_category IN ('tds','tcs','gst','income_tax'))`)
		if g.Total.Actual != sumRows || sumRows != budgetPaid || budgetPaid != wantSpend {
			t.Fatalf("%s: grid total %d, rows %d, budget payments %d, expected spend %d", label, g.Total.Actual, sumRows, budgetPaid, wantSpend)
		}
		cmp, err := f.s.DeductionComparison(ctx, month, month, allPayments)
		if err != nil {
			t.Fatal(err)
		}
		var deducted int64
		for _, r := range cmp {
			if r.Kind == "tds" {
				deducted += r.Deducted
			}
		}
		if deducted != wantDeducted {
			t.Fatalf("%s: comparison TDS deducted %d, want %d", label, deducted, wantDeducted)
		}
		if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM payment_requests r WHERE r.status='completed' AND r.treatment='budget'
			AND (SELECT COALESCE(SUM(amount),0) FROM payments WHERE request_id=r.id AND voided_at IS NULL) <> r.approved_amount`); n != 0 {
			t.Fatalf("%s: %d completed requests not settled at their approved amount", label, n)
		}
		cr5Integrity(t, f.s)
	}
	check("all paid")
	if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM payment_requests WHERE status NOT IN ('completed')`); n != 0 {
		t.Fatalf("%d requests left unfinished", n)
	}

	// Void a third of the request payments straight in the table (as the
	// report tests do; the app refuses to void request-linked payments) and
	// re-derive what should drop.
	rows, err := f.s.DB().Query(`SELECT py.id,py.amount,r.type,r.statutory_category,py.request_id FROM payments py JOIN payment_requests r ON r.id=py.request_id WHERE r.treatment='budget' AND py.id % 3 = 0`)
	if err != nil {
		t.Fatal(err)
	}
	type v struct {
		id, amount, req int64
		typ, cat        string
	}
	var vs []v
	for rows.Next() {
		var x v
		if err := rows.Scan(&x.id, &x.amount, &x.typ, &x.cat, &x.req); err != nil {
			t.Fatal(err)
		}
		vs = append(vs, x)
	}
	rows.Close()
	for _, x := range vs {
		if x.typ != "statutory" || x.cat == "epf" {
			wantSpend -= x.amount
		}
		wantDeducted -= cr5Count(t, f.s, `SELECT COALESCE(SUM(amount),0) FROM payment_deductions WHERE payment_id=? AND kind='tds'`, x.id)
		if _, err := f.s.DB().Exec(`UPDATE payments SET voided_at=CURRENT_TIMESTAMP, voided_by=?, void_reason='test' WHERE id=?`, f.admin.ID, x.id); err != nil {
			t.Fatal(err)
		}
	}
	if len(vs) == 0 {
		t.Fatal("nothing voided")
	}
	// Completed-at-approved no longer holds for voided ones; check the money only.
	g, _ := f.s.Grid(ctx, month, "", "")
	budgetPaid := cr5Count(t, f.s, `SELECT COALESCE(SUM(py.amount),0) FROM payments py LEFT JOIN payment_requests r ON r.id=py.request_id
		WHERE py.voided_at IS NULL AND COALESCE(r.treatment,'')<>'recoverable' AND NOT (COALESCE(r.type,'')='statutory' AND r.statutory_category<>'epf')`)
	if g.Total.Actual != budgetPaid || budgetPaid != wantSpend {
		t.Fatalf("after voids: grid %d, budget payments %d, expected %d", g.Total.Actual, budgetPaid, wantSpend)
	}
	cmp, _ := f.s.DeductionComparison(ctx, month, month, allPayments)
	var deducted int64
	for _, r := range cmp {
		if r.Kind == "tds" {
			deducted += r.Deducted
		}
	}
	if deducted != wantDeducted {
		t.Fatalf("after voids: TDS deducted %d, want %d", deducted, wantDeducted)
	}
}

// Split allocation over many installments: every payment's lines sum to it
// exactly, never negative, and a fully paid request charges each head
// exactly its line, whatever the rounding.
func TestAdvSplitAllocationExactOverInstallments(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	headC := seedHead(t, s, "Site C", "Salaries")
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 6; round++ {
		lines := []int64{1 + rng.Int63n(99_999_99), 1 + rng.Int63n(7), 1 + rng.Int63n(money.MaxAmount/4)}
		total := lines[0] + lines[1] + lines[2]
		id := seedStatutoryRequest(t, s, f, 800+round, "epf", total, f.line(t, s, f.headA, lines[0]), f.line(t, s, f.headB, lines[1]), f.line(t, s, headC, lines[2]))
		paid := int64(0)
		for k := 0; paid < total; k++ {
			amount := 1 + rng.Int63n(total-paid)
			if k >= 6 {
				amount = total - paid
			}
			settlement := "installment"
			if paid+amount == total {
				settlement = "settled"
			}
			if _, err := payStatutory(t, s, f, id, amount, settlement); err != nil {
				t.Fatalf("round %d payment %d (%d of %d): %v", round, k, amount, total-paid, err)
			}
			paid += amount
		}
		for i, h := range []int64{f.headA, f.headB, headC} {
			got := cr5Count(t, s, `SELECT COALESCE(SUM(ps.amount),0) FROM payment_splits ps JOIN payments py ON py.id=ps.payment_id WHERE py.request_id=? AND ps.head_id=?`, id, h)
			if got != lines[i] {
				t.Fatalf("round %d head %d charged %d, want its line %d", round, i, got, lines[i])
			}
		}
	}
	cr5Integrity(t, s)
}

// ------------------------------------------------- reports and time zones

// paid_on is a local calendar date string. The comparison and the grid
// group it by its own text, whatever the server's time zone, and a payment
// made just after midnight IST on an approval stamped the previous UTC day
// is accepted and counts in the IST month.
func TestAdvComparisonMonthAcrossTimezones(t *testing.T) {
	saved := time.Local
	t.Cleanup(func() { time.Local = saved })
	for _, zone := range []*time.Location{time.FixedZone("IST", 5*3600+1800), time.FixedZone("UTC-8", -8*3600), time.UTC} {
		t.Run(zone.String(), func(t *testing.T) {
			time.Local = zone
			f := newReviewFixture(t)
			f.enable(t, true)
			ctx := context.Background()
			pay := func(approvedAtUTC, paidOn string, now time.Time) int64 {
				id := f.inReview(t, requestRow{"approved_at": approvedAtUTC})
				if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: reviewTDS2000, Revision: f.revision(t, id)}, true); err != nil {
					t.Fatal(err)
				}
				pid, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, PaymentInput{PaidOn: paidOn, Amount: 9800000, PaymentMode: "neft", ReferenceNo: "UTR" + paidOn, Now: now}, "settled", "", nil)
				if err != nil {
					t.Fatalf("pay on %s (approved %s UTC, zone %s): %v", paidOn, approvedAtUTC, zone, err)
				}
				return pid
			}
			pay("2026-10-30 10:00:00", "2026-10-31", time.Date(2026, 11, 2, 12, 0, 0, 0, zone))
			if zone.String() == "IST" {
				// 20:00 UTC on 31 October is 01:30 IST on 1 November.
				pay("2026-10-31 20:00:00", "2026-11-01", time.Date(2026, 11, 1, 2, 0, 0, 0, zone))
			} else {
				pay("2026-10-30 10:00:00", "2026-11-01", time.Date(2026, 11, 2, 12, 0, 0, 0, zone))
			}
			rows, err := f.s.DeductionComparison(ctx, "2026-09", "2026-12", allPayments)
			if err != nil {
				t.Fatal(err)
			}
			by := comparisonByKey(rows)
			if by["2026-10/tds"].Deducted != 200000 || by["2026-11/tds"].Deducted != 200000 || len(rows) != 2 {
				t.Fatalf("zone %s: comparison %+v", zone, rows)
			}
			if gridActual(t, f.s, "2026-10", f.headID) != 10000000 || gridActual(t, f.s, "2026-11", f.headID) != 10000000 {
				t.Fatalf("zone %s: grid October %d November %d", zone, gridActual(t, f.s, "2026-10", f.headID), gridActual(t, f.s, "2026-11", f.headID))
			}
			det, err := f.s.DeductionDetail(ctx, "2026-11", "tds", allPayments)
			if err != nil || len(det) != 1 || det[0].PaidOn != "2026-11-01" {
				t.Fatalf("zone %s: November detail %+v %v", zone, det, err)
			}
		})
	}
}

// C10: paid to government counts in the statutory period, not the month
// paid; quarter and financial-year periods land in their last month in the
// register and never appear in the TDS/TCS comparison.
func TestAdvStatutoryPeriodsInReports(t *testing.T) {
	p := newStRepParty(t)
	ctx := context.Background()
	oct := p.statutory(t, "completed", "tds", "2026-10", "2026-11-07", 500000, 10000, "")
	p.payment(t, oct, 0, "2026-11-07", 500000, 0, "CH-OCT", false)
	mar := p.statutory(t, "completed", "tcs", "2027-03", "", 300000, 0, "")
	p.payment(t, mar, 0, "2027-04-29", 300000, 0, "CH-MAR", false)
	q3 := p.statutory(t, "completed", "income_tax", "FY2026-27-Q3", "2026-12-15", 900000, 0, "")
	p.payment(t, q3, 0, "2026-12-14", 900000, 0, "CH-Q3", false)
	q4 := p.statutory(t, "approved", "income_tax", "FY2026-27-Q4", "2027-03-15", 900000, 0, "")
	fy := p.statutory(t, "approved", "income_tax", "FY2026-27", "2027-03-31", 100000, 0, "")

	cmp, err := p.s.DeductionComparison(ctx, "2026-01", "2027-12", allPayments)
	if err != nil {
		t.Fatal(err)
	}
	by := comparisonByKey(cmp)
	if r := by["2026-10/tds"]; r.Paid != 490000 || r.Penalty != 10000 {
		t.Fatalf("October TDS paid in November: %+v", r)
	}
	if r := by["2027-03/tcs"]; r.Paid != 300000 || r.DueOn != "2027-04-30" {
		t.Fatalf("March TCS: %+v", r)
	}
	if _, ok := by["2026-11/tds"]; ok {
		t.Fatalf("TDS counted in the month paid: %+v", cmp)
	}
	for _, r := range cmp {
		if r.Kind != "tds" && r.Kind != "tcs" {
			t.Fatalf("income tax in the comparison: %+v", r)
		}
	}
	reg := func(from, to string) []int64 {
		rows, err := statrepRows(ctx, p.s, StatutoryRegisterOptions{From: from, To: to, Category: "income_tax", Access: allPayments})
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, r := range rows {
			ids = append(ids, r.RequestID)
		}
		return ids
	}
	if got := reg("2026-12", "2026-12"); fmt.Sprint(got) != fmt.Sprint([]int64{q3}) {
		t.Fatalf("December register = %v, want Q3 only", got)
	}
	if got := reg("2027-03", "2027-03"); len(got) != 2 || !(got[0] == q4 || got[1] == q4) || !(got[0] == fy || got[1] == fy) {
		t.Fatalf("March 2027 register = %v, want Q4 and the FY", got)
	}
	if got := reg("2026-04", "2026-11"); len(got) != 0 {
		t.Fatalf("Apr–Nov 2026 register = %v, want none", got)
	}
}

// ----------------------------------------------------- validation edges

func TestAdvStatutoryValidationEdges(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := seedStatutoryParty(t, s)
	retired := seedHead(t, s, "Closed Site", "Staff")
	retiredProject := projectOfHead(t, s, retired)
	if _, err := s.DB().Exec(`UPDATE projects SET active=0 WHERE id=?`, retiredProject); err != nil {
		t.Fatal(err)
	}
	period := 0
	nextPeriod := func() string { period++; return fmt.Sprintf("%04d-%02d", 2000+period/12, 1+period%12) }
	cases := []struct {
		name   string
		base   func() RequestInput
		edit   func(in *RequestInput)
		accept bool
	}{
		{"amount at the 100 crore cap", p.tdsInput, func(in *RequestInput) { in.Amount = money.MaxAmount }, true},
		{"amount over the cap", p.tdsInput, func(in *RequestInput) { in.Amount = money.MaxAmount + 1 }, false},
		{"amount MaxInt64", p.tdsInput, func(in *RequestInput) { in.Amount = math.MaxInt64 }, false},
		{"zero split line", p.epfInput, func(in *RequestInput) { in.Splits = append(in.Splits, Split{ProjectID: p.hqProject, HeadID: p.hqHead}) }, false},
		{"negative split line", p.epfInput, func(in *RequestInput) {
			in.Splits[0].Amount += 100
			in.Splits = append(in.Splits, Split{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: -100})
		}, false},
		{"split line over the cap, total still equal", p.epfInput, func(in *RequestInput) {
			in.Amount = 1000
			in.Splits = []Split{{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: money.MaxAmount + 1}, {ProjectID: p.metProject, HeadID: p.metHead, Amount: 1000 - (money.MaxAmount + 1)}}
		}, false},
		{"inactive project on a line", p.epfInput, func(in *RequestInput) {
			in.Splits[1] = Split{ProjectID: retiredProject, HeadID: retired, Amount: in.Splits[1].Amount}
		}, false},
		{"penalty equals amount", p.tdsInput, func(in *RequestInput) { in.PenaltyAmount = in.Amount }, true},
		{"period with leading space", p.tdsInput, func(in *RequestInput) { in.StatutoryPeriod = " 2026-10" }, false},
		{"period with trailing newline", p.tdsInput, func(in *RequestInput) { in.StatutoryPeriod = "2026-10\n" }, false},
		{"period in full-width digits", p.tdsInput, func(in *RequestInput) { in.StatutoryPeriod = "２０２６-１０" }, false},
		{"period in Arabic-Indic digits", p.tdsInput, func(in *RequestInput) { in.StatutoryPeriod = "٢٠٢٦-١٠" }, false},
		{"period month 00", p.tdsInput, func(in *RequestInput) { in.StatutoryPeriod = "2026-00" }, false},
		{"FY with wrong second year", p.tdsInput, func(in *RequestInput) {
			in.StatutoryCategory, in.StatutoryPeriod = "income_tax", "FY2026-28"
		}, false},
		{"FY quarter Q5", p.tdsInput, func(in *RequestInput) {
			in.StatutoryCategory, in.StatutoryPeriod = "income_tax", "FY2026-27-Q5"
		}, false},
		{"month period on income tax", p.tdsInput, func(in *RequestInput) {
			in.StatutoryCategory, in.StatutoryPeriod = "income_tax", "2026-10"
		}, false},
		{"FY period on TDS", p.tdsInput, func(in *RequestInput) { in.StatutoryPeriod = "FY2026-27" }, false},
		{"category in upper case", p.tdsInput, func(in *RequestInput) { in.StatutoryCategory = "TDS" }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.base()
			if strings.HasPrefix(in.StatutoryPeriod, "2026-") {
				in.StatutoryPeriod = nextPeriod()
			}
			tc.edit(&in)
			id, err := s.CreateRequest(ctx, p.am, in)
			if tc.accept {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				got, _ := s.Request(ctx, id)
				if got.PenaltyAmount != in.PenaltyAmount || got.Amount != in.Amount {
					t.Fatalf("stored %+v", got)
				}
				return
			}
			if err == nil {
				t.Fatalf("accepted %+v", in)
			}
			if !errors.Is(err, ErrValidation) && !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrInactiveHead) {
				t.Fatalf("refused with a non-validation error: %v", err)
			}
		})
	}
	// Nothing refused left split lines behind.
	if n := cr5Count(t, s, `SELECT COUNT(*) FROM request_splits WHERE request_id NOT IN (SELECT id FROM payment_requests)`); n != 0 {
		t.Fatalf("%d orphan split lines", n)
	}
}

// Split lines whose int64 sum wraps around to the amount must be refused.
func TestAdvStatutorySplitOverflow(t *testing.T) {
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	in := p.epfInput()
	in.Amount = 1000
	in.Splits = []Split{
		{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: math.MaxInt64},
		{ProjectID: p.metProject, HeadID: p.metHead, Amount: math.MaxInt64},
		{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: 1002},
	}
	id, err := s.CreateRequest(t.Context(), p.am, in)
	if err == nil {
		t.Fatalf("split lines %d+%d+1002 wrap to the amount ₹10 and are accepted (request %d); validateStatutoryTx sums without an overflow or per-line cap check", int64(math.MaxInt64), int64(math.MaxInt64), id)
	}
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v", err)
	}
}

// Two lines on the same head are allowed or refused, but if allowed the
// payment charges that head the sum, exactly once.
func TestAdvStatutoryDuplicateHeadLines(t *testing.T) {
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	acc := seedUser(t, s, "acc@example.com", "Acc", "admin")
	in := p.epfInput()
	in.Splits = []Split{
		{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: 10000000},
		{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: 14600000},
	}
	id, err := s.CreateRequest(t.Context(), p.am, in)
	if err != nil {
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("refused with %v", err)
		}
		return
	}
	if err := s.ApproveRequest(t.Context(), p.approver, id, in.Amount, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(t.Context(), acc, id); err != nil {
		t.Fatal(err)
	}
	if _, err := historicalSettlement(t.Context(), s, acc, id, PaymentInput{PaidOn: "2026-06-15", Amount: in.Amount, PaymentMode: "neft", ReferenceNo: "CH1"}, "settled", "", nil); err != nil {
		t.Fatalf("pay: %v", err)
	}
	if got := gridActual(t, s, "2026-06", p.hqHead); got != in.Amount {
		t.Fatalf("head charged %d, want %d", got, in.Amount)
	}
	cr5Integrity(t, s)
}

// Deduction lines whose int64 sum wraps must not pass the net-positive rule.
func TestAdvDeductionOverflow(t *testing.T) {
	_, err := CleanDeductions(10000000, []Deduction{{Kind: "tds", Amount: math.MaxInt64}, {Kind: "tds", Amount: math.MaxInt64}, {Kind: "tds", Amount: 2}})
	if err == nil {
		t.Fatal("CleanDeductions accepts lines of MaxInt64+MaxInt64+2 paise on a ₹1,00,000 gross: the int64 total wraps to 0, so 'net > 0' passes (no per-line MaxAmount cap)")
	}
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v", err)
	}
}

// The other deduction edge inputs.
func TestAdvDeductionEdges(t *testing.T) {
	cases := []struct {
		name string
		ds   []Deduction
		ok   bool
	}{
		{"one paisa left", []Deduction{{Kind: "tds", Amount: 9999999}}, true},
		{"exactly the gross", []Deduction{{Kind: "tds", Amount: 5000000}, {Kind: "gst", Amount: 5000000}}, false},
		{"zero line", []Deduction{{Kind: "tds", Amount: 0}}, false},
		{"negative offsets positive", []Deduction{{Kind: "tds", Amount: 10000000}, {Kind: "other", Amount: -1}}, false},
		{"unknown kind", []Deduction{{Kind: "vat", Amount: 1}}, false},
		{"kind with spaces and case", []Deduction{{Kind: " GST ", Amount: 1}}, true},
		{"over the gross on its own", []Deduction{{Kind: "tds", Amount: math.MaxInt64}}, false},
	}
	for _, c := range cases {
		_, err := CleanDeductions(10000000, c.ds)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

// §8: an assignee deactivated between the review form opening and the
// approval is refused inside the transaction, and nothing is saved.
func TestAdvAssigneeDeactivatedMidReview(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, nil)
	rev := f.revision(t, id)
	if _, err := f.s.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, f.acc2.ID); err != nil {
		t.Fatal(err)
	}
	err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Deductions: reviewTDS2000, Revision: rev}, true)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v", err)
	}
	if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM request_deductions WHERE request_id=?`, id); n != 0 {
		t.Fatalf("refused approval left %d deduction lines", n)
	}
	if got := requestStatus(t, f.s, id); got != "accounts_review" {
		t.Fatalf("status %q", got)
	}
}
