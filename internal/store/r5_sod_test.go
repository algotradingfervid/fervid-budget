package store

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Round 5, task SOD5: separation of duties, the remaining gaps (ruling R5-1).

// sod5World is sodWorld with an Accounts Manager and two administrators.
type sod5World struct {
	*sodWorld
	am, admin, admin2 User
}

func sod5Setup(t *testing.T) *sod5World {
	t.Helper()
	w := sodSetup(t)
	return &sod5World{sodWorld: w,
		am:     sodUser(t, w.s, "am@x.t", "Anita AccMgr", "Accounts Manager"),
		admin:  sodUser(t, w.s, "admin@x.t", "Ajay Admin", "Admin"),
		admin2: sodUser(t, w.s, "admin2@x.t", "Bina Admin", "Admin"),
	}
}

// sod5Raise is a ₹1,00,000 budget request raised by by and routed to approver.
func (w *sod5World) sod5Raise(t *testing.T, by, approver User, urgent bool) int64 {
	t.Helper()
	in := RequestInput{Treatment: "budget", Type: "vendor_invoice", ProjectID: projectOfHead(t, w.s, w.head), HeadID: w.head,
		VendorID: w.vend, ShortTitle: "Wiring", Amount: 10000000, Purpose: "p", InvoiceNo: "INV5-" + time.Now().Format("150405.000000000"),
		InvoiceDate: time.Now().Format("2006-01-02"), ManagerID: approver.ID}
	if urgent {
		in.Urgent, in.UrgencyReason = true, "Generator down"
	}
	id, err := w.s.CreateRequest(t.Context(), by, in)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// sod5Approved is sod5Raise approved in full by approver.
func (w *sod5World) sod5Approved(t *testing.T, by, approver User, urgent bool) int64 {
	t.Helper()
	id := w.sod5Raise(t, by, approver, urgent)
	if err := w.s.ApproveRequestAtRevision(t.Context(), approver, id, 10000000, "", w.rev(t, id)); err != nil {
		t.Fatal(err)
	}
	return id
}

func (w *sod5World) sod5Review(t *testing.T, on bool) {
	t.Helper()
	if err := w.s.SetAccountsReviewEnabled(t.Context(), w.admin, on); err != nil {
		t.Fatal(err)
	}
}

func sod5Request(t *testing.T, s *Store, id int64) Request {
	t.Helper()
	r, err := s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func sod5Perms(t *testing.T, s *Store, u User) PermissionSet {
	t.Helper()
	ps, err := s.EffectivePermissions(t.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

// ACC-01: the requester (an Accounts Manager, who holds payment:hold) may not
// lift the hold Accounts put on their request, nor may its approver; another
// accountant may. Neither may place one either, so whoever places a hold can
// always lift it.
func TestSOD5RaiserAndApproverMayNotKeepHolds(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	// The requester's case: am raised it, mgr approved it, acc2 holds it.
	raised := w.sod5Approved(t, w.am, w.mgr, false)
	if err := w.s.HoldRequest(ctx, w.acc2, raised, "Send the GST invoice before we pay"); err != nil {
		t.Fatal(err)
	}
	if r := sod5Request(t, w.s, raised); MayUnhold(sod5Perms(t, w.s, w.am), w.am.ID, r) {
		t.Fatal("MayUnhold offers the requester the Release hold button")
	}
	if err := w.s.UnholdRequest(ctx, w.am, raised); !errors.Is(err, ErrHoldOwn) {
		t.Fatalf("the requester lifts Accounts' hold = %v, want ErrHoldOwn", err)
	}
	if r := sod5Request(t, w.s, raised); !r.OnHold {
		t.Fatal("a refused unhold lifted the hold")
	}
	// The approver's case: x (Manager and Accounts) approved it.
	approved := w.sod5Approved(t, w.req, w.x, false)
	if err := w.s.HoldRequest(ctx, w.acc2, approved, "Which PO is this?"); err != nil {
		t.Fatal(err)
	}
	if err := w.s.UnholdRequest(ctx, w.x, approved); !errors.Is(err, ErrHoldOwn) {
		t.Fatalf("the approver lifts Accounts' hold = %v, want ErrHoldOwn", err)
	}
	// Positive control: an accountant who neither raised nor approved it.
	for _, id := range []int64{raised, approved} {
		if !MayUnhold(sod5Perms(t, w.s, w.y), w.y.ID, sod5Request(t, w.s, id)) {
			t.Fatalf("MayUnhold refuses a colleague on request %d", id)
		}
		if err := w.s.UnholdRequest(ctx, w.y, id); err != nil {
			t.Fatalf("a colleague lifts the hold on %d: %v", id, err)
		}
	}
	// Placing one follows the same rule.
	if err := w.s.HoldRequest(ctx, w.am, raised, "Pause it"); !errors.Is(err, ErrHoldOwn) {
		t.Fatalf("the requester holds their own request = %v, want ErrHoldOwn", err)
	}
	if err := w.s.HoldRequest(ctx, w.x, approved, "Pause it"); !errors.Is(err, ErrHoldOwn) {
		t.Fatalf("the approver holds the request = %v, want ErrHoldOwn", err)
	}
	if err := w.s.HoldRequest(ctx, w.y, raised, "Pause it"); err != nil {
		t.Fatalf("a colleague holds the request: %v", err)
	}
}

// ACC-01: neither the requester nor the approver may hand a reservation to
// someone of their choice; an administrator who did neither may.
func TestSOD5RaiserAndApproverMayNotReassignTheReservation(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	raised := w.sod5Approved(t, w.am, w.mgr, false)
	approved := w.sod5Approved(t, w.req, w.admin, false)
	for _, id := range []int64{raised, approved} {
		if err := w.s.ReserveRequest(ctx, w.acc2, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.s.ReassignReservation(ctx, w.am, raised, w.y.ID, "Yusuf will pay this one today", true, true); !errors.Is(err, ErrReassignOwn) {
		t.Fatalf("the requester reassigns the reservation = %v, want ErrReassignOwn", err)
	}
	if err := w.s.ReassignReservation(ctx, w.admin, approved, w.y.ID, "Yusuf will pay this one today", true, true); !errors.Is(err, ErrReassignOwn) {
		t.Fatalf("the approver reassigns the reservation = %v, want ErrReassignOwn", err)
	}
	for _, id := range []int64{raised, approved} {
		if r := sod5Request(t, w.s, id); r.ProcessingBy == nil || *r.ProcessingBy != w.acc2.ID {
			t.Fatalf("a refused reassign moved request %d to %v", id, r.ProcessingBy)
		}
	}
	// Positive controls: an administrator, and the Accounts Manager on a
	// request they did not raise.
	if err := w.s.ReassignReservation(ctx, w.admin2, raised, w.y.ID, "Yusuf will pay this one today", true, false); err != nil {
		t.Fatalf("an administrator reassigns: %v", err)
	}
	if err := w.s.ReassignReservation(ctx, w.am, approved, w.y.ID, "Yusuf will pay this one today", true, true); err != nil {
		t.Fatalf("the Accounts Manager reassigns a request they did not raise: %v", err)
	}
}

// DAT-01: "Paid earlier on verbal approval" follows the one verbal-pay rule.
// While Accounts review is on, a plain accountant may not record it.
func TestSOD5PaidEarlierOnVerbalFollowsTheVerbalRule(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	today := time.Now().Format("2006-01-02")
	w.sod5Review(t, true)
	id := w.sod5Approved(t, w.req, w.mgr, true)
	if err := w.s.AccountsApprove(ctx, w.am, id, AccountsDecision{AssigneeID: w.acc2.ID, Revision: w.rev(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	if MayPayVerbal(sod5Perms(t, w.s, w.acc2), true) {
		t.Fatal("fixture: the accountant may pay on a verbal approval under review")
	}
	_, err := w.s.RecordPaymentForRequest(ctx, w.acc2, id, PaymentInput{PaidOn: today, Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-B4",
		Verbal: &VerbalApproval{How: "phone", On: today}, VerbalAuthorized: true}, "settled", "", nil)
	if !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "only an Accounts Manager") {
		t.Fatalf("B4 by a plain accountant under review = %v, want the verbal-pay refusal", err)
	}
	if r := sod5Request(t, w.s, id); r.PaidOnVerbal || r.Status != "processing" {
		t.Fatalf("a refused B4 payment left paid_on_verbal=%v status=%s", r.PaidOnVerbal, r.Status)
	}
	// Positive control: the same payment without the verbal tick goes through.
	if _, err := w.s.RecordPaymentForRequest(ctx, w.acc2, id, PaymentInput{PaidOn: today, Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-B4"}, "settled", "", nil); err != nil {
		t.Fatalf("the ordinary payment: %v", err)
	}
}

// sod5Backdated is an urgent request submitted five days ago and approved
// three days ago, reserved by acc2, with Accounts review off.
func (w *sod5World) sod5Backdated(t *testing.T) int64 {
	t.Helper()
	id := w.sod5Approved(t, w.req, w.mgr, true)
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET submitted_at=datetime('now','-5 days'), approved_at=datetime('now','-3 days') WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := w.s.ReserveRequest(t.Context(), w.acc2, id); err != nil {
		t.Fatal(err)
	}
	return id
}

// DAT-01: the verbal approval must come on or before the in-app approval;
// otherwise an ordinary payment would be relabelled as a verbal pay-out.
func TestSOD5PaidEarlierOnVerbalMustPrecedeTheApproval(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	today := time.Now().Format("2006-01-02")
	day := func(n int) string { return time.Now().AddDate(0, 0, -n).Format("2006-01-02") }
	after := w.sod5Backdated(t)
	_, err := w.s.RecordPaymentForRequest(ctx, w.acc2, after, PaymentInput{PaidOn: today, Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-LATE",
		Verbal: &VerbalApproval{How: "phone", On: day(1)}, VerbalAuthorized: true}, "settled", "", nil)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "on or before") {
		t.Fatalf("a verbal approval two days after the approval = %v, want the date refusal", err)
	}
	if r := sod5Request(t, w.s, after); r.PaidOnVerbal {
		t.Fatal("a refused B4 payment set paid_on_verbal")
	}
	// Positive controls: the verbal approval the day before the approval, and
	// on the approval day itself.
	for i, n := range []int{4, 3} {
		id := after
		if i > 0 {
			id = w.sod5Backdated(t)
		}
		if _, err := w.s.RecordPaymentForRequest(ctx, w.acc2, id, PaymentInput{PaidOn: today, Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-EARLY",
			Verbal: &VerbalApproval{How: "phone", On: day(n)}, VerbalAuthorized: true}, "settled", "", nil); err != nil {
			t.Fatalf("a verbal approval %d days ago: %v", n, err)
		}
		if r := sod5Request(t, w.s, id); !r.PaidOnVerbal || r.Status != "completed" {
			t.Fatalf("B4 payment left paid_on_verbal=%v status=%s", r.PaidOnVerbal, r.Status)
		}
	}
}

// DAT-04 case (b): the Accounts Manager who checked a verbal pay-out handled
// its money, so may not close its balance; an accountant who did not may.
func TestSOD5VerbalCheckerMayNotCloseTheBalance(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	today := time.Now().Format("2006-01-02")
	w.sod5Review(t, true)
	id := w.sod5Raise(t, w.req, w.mgr, false)
	if _, err := w.s.MarkUrgent(ctx, w.req, id, "site down", &VerbalApproval{How: "phone", On: today}, true); err != nil {
		t.Fatal(err)
	}
	if err := w.s.PayOnVerbalAndAssign(ctx, w.am, id, true, nil, AccountsDecision{AssigneeID: w.acc2.ID, Revision: w.rev(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.RecordPaymentForRequest(ctx, w.acc2, id, PaymentInput{PaidOn: today, Amount: 3000000, PaymentMode: "neft", ReferenceNo: "UTR-I1"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	r := sod5Request(t, w.s, id)
	if r.VerbalCheckedBy == nil || *r.VerbalCheckedBy != w.am.ID || !r.BalanceClosable() {
		t.Fatalf("fixture: checked by %v, closable %v", r.VerbalCheckedBy, r.BalanceClosable())
	}
	if err := w.s.CloseBalance(ctx, w.am, id, "vendor cancelled the remaining work"); !errors.Is(err, ErrDecideOwnPayment) {
		t.Fatalf("the verbal checker closes the balance = %v, want ErrDecideOwnPayment", err)
	}
	if got := requestStatus(t, w.s, id); got != "accounts_review" {
		t.Fatalf("a refused close moved the request to %s", got)
	}
	if err := w.s.CloseBalance(ctx, w.y, id, "vendor cancelled the remaining work"); err != nil {
		t.Fatalf("an accountant who did not handle it closes the balance: %v", err)
	}
}

// R5-1: accepting a shortfall, recording the approval and accepting a
// cancellation all refuse anyone in the handler set, not only whoever
// recorded a payment. The rows are planted as an old reassignment left them.
func TestSOD5DecisionsRefuseEveryHandler(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	checkedBy := func(id, uid int64) {
		t.Helper()
		if _, err := w.s.DB().Exec(`UPDATE payment_requests SET verbal_checked_by=? WHERE id=?`, uid, id); err != nil {
			t.Fatal(err)
		}
	}

	// Accept partial: x paid short; y checked it.
	partial := w.partialReview(t)
	checkedBy(partial, w.y.ID)
	w.forceManager(t, partial, w.y.ID)
	if err := w.s.AcceptPartial(ctx, w.y, partial, ""); !errors.Is(err, ErrDecideOwnPayment) {
		t.Fatalf("the verbal checker accepts the shortfall = %v, want ErrDecideOwnPayment", err)
	}
	w.forceManager(t, partial, w.mgr2.ID)
	if err := w.s.AcceptPartial(ctx, w.mgr2, partial, ""); err != nil {
		t.Fatalf("an approver who did not handle it accepts: %v", err)
	}

	// Record approval: x took the pay-out on a verbal approval, y held the
	// reservation and paid it. x recorded no payment, but checked it.
	verbal := w.raise(t, true)
	if err := w.s.PayOnVerbalApproval(ctx, w.x, verbal, true, &VerbalApproval{How: "phone", On: time.Now().Format("2006-01-02")}, w.rev(t, verbal), true); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, w.y.ID, verbal); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.RecordPaymentForRequest(ctx, w.y, verbal, PaymentInput{PaidOn: time.Now().Format("2006-01-02"), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-RA"}, "settled", "", nil); err != nil {
		t.Fatal(err)
	}
	w.forceManager(t, verbal, w.x.ID)
	if err := w.s.RecordApproval(ctx, w.x, verbal, "", w.rev(t, verbal), true); !errors.Is(err, ErrDecideOwnPayment) {
		t.Fatalf("the verbal checker records the approval = %v, want ErrDecideOwnPayment", err)
	}
	w.forceManager(t, verbal, w.mgr.ID)
	if err := w.s.RecordApproval(ctx, w.mgr, verbal, "", w.rev(t, verbal), true); err != nil {
		t.Fatalf("the approver records the approval: %v", err)
	}

	// Accept cancellation: y checked it; nothing stands paid.
	cancel := w.raise(t, false)
	if err := w.s.ApproveRequestAtRevision(ctx, w.mgr, cancel, 10000000, "", w.rev(t, cancel)); err != nil {
		t.Fatal(err)
	}
	if err := w.s.RequestCancellation(ctx, w.req, cancel, "Ordered twice"); err != nil {
		t.Fatal(err)
	}
	checkedBy(cancel, w.y.ID)
	w.forceManager(t, cancel, w.y.ID)
	if err := w.s.DecideCancellation(ctx, w.y, cancel, true, "", w.rev(t, cancel)); !errors.Is(err, ErrDecideOwnPayment) {
		t.Fatalf("the verbal checker accepts the cancellation = %v, want ErrDecideOwnPayment", err)
	}
	w.forceManager(t, cancel, w.mgr2.ID)
	if err := w.s.DecideCancellation(ctx, w.mgr2, cancel, true, "", w.rev(t, cancel)); err != nil {
		t.Fatalf("an approver who did not handle it accepts the cancellation: %v", err)
	}
}

// DAT-03: a written-off balance names whoever wrote it off, from the audit
// trail, not the request's current approver.
func TestSOD5WrittenOffByNamesWhoDecided(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	closed := w.sod5Approved(t, w.req, w.mgr, false)
	if err := w.s.ReserveRequest(ctx, w.x, closed); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.RecordPaymentForRequest(ctx, w.x, closed, PaymentInput{PaidOn: time.Now().Format("2006-01-02"), Amount: 4000000, PaymentMode: "neft", ReferenceNo: "UTR-C"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	if r := sod5Request(t, w.s, closed); r.WrittenOffBy != "" {
		t.Fatalf("an open balance names a write-off by %q", r.WrittenOffBy)
	}
	if err := w.s.CloseBalance(ctx, w.y, closed, "vendor cancelled the rest of the order"); err != nil {
		t.Fatal(err)
	}
	if r := sod5Request(t, w.s, closed); r.WrittenOffBy != w.y.Name {
		t.Fatalf("closed balance written off by %q, want %q (approver %s)", r.WrittenOffBy, w.y.Name, r.ManagerName)
	}
	accepted := w.partialReview(t)
	w.forceManager(t, accepted, w.mgr2.ID)
	if err := w.s.AcceptPartial(ctx, w.mgr2, accepted, ""); err != nil {
		t.Fatal(err)
	}
	w.forceManager(t, accepted, w.mgr.ID) // the approval moved on afterwards
	if r := sod5Request(t, w.s, accepted); r.WrittenOffBy != w.mgr2.Name {
		t.Fatalf("accepted shortfall written off by %q, want %q", r.WrittenOffBy, w.mgr2.Name)
	}
}

// DAT-03: the written-off-by lookup reads one request's history through the
// (entity_type, entity_id, created_at) index, never the whole audit log.
func TestSOD5WrittenOffByUsesTheEntityIndex(t *testing.T) {
	s := newTestStore(t)
	plan := queryPlan(t, s, writtenOffBySQL, []any{int64(1)})
	if !strings.Contains(plan, "idx_audit_entity_id_created") || strings.Contains(plan, "SCAN audit_log") {
		t.Fatalf("written-off-by plan:\n%s", plan)
	}
}

// Review MAJOR 1: neither the requester nor the approver may release a
// reservation someone else holds; the holder may release their own, and an
// administrator who did neither may release it.
func TestSOD5RaiserAndApproverMayNotReleaseAnothersReservation(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	raised := w.sod5Approved(t, w.am, w.mgr, false)
	approved := w.sod5Approved(t, w.req, w.admin, false)
	own := w.sod5Approved(t, w.req, w.mgr, false)
	for _, id := range []int64{raised, approved, own} {
		if err := w.s.ReserveRequest(ctx, w.acc2, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.s.ReleaseRequest(ctx, w.am, raised, "Back to the pool", true, true); !errors.Is(err, ErrReleaseOwn) {
		t.Fatalf("the requester releases Accounts' reservation = %v, want ErrReleaseOwn", err)
	}
	if _, err := w.s.ReleaseRequest(ctx, w.admin, approved, "Back to the pool", true, true); !errors.Is(err, ErrReleaseOwn) {
		t.Fatalf("the approver releases Accounts' reservation = %v, want ErrReleaseOwn", err)
	}
	for _, id := range []int64{raised, approved} {
		if r := sod5Request(t, w.s, id); r.Status != "processing" || r.ProcessingBy == nil || *r.ProcessingBy != w.acc2.ID {
			t.Fatalf("a refused release moved request %d: %s, %v", id, r.Status, r.ProcessingBy)
		}
	}
	// Positive controls: the holder releases their own; an administrator who
	// neither raised nor approved it releases someone else's.
	if _, err := w.s.ReleaseRequest(ctx, w.acc2, own, "Wrong vendor bank", true, false); err != nil {
		t.Fatalf("the holder releases their own reservation: %v", err)
	}
	if _, err := w.s.ReleaseRequest(ctx, w.admin2, raised, "Back to the pool", true, true); err != nil {
		t.Fatalf("an administrator releases it: %v", err)
	}
}

// Review MAJOR 2 (the reviewer's scenario): the Admin gives a verbal
// approval, acc2 pays part of it, the approval moves to Manoj, who records
// it. The Admin approved it once, so stays barred from paying it, holding it
// and handing on its reservation; a colleague who never approved it is not.
func TestSOD5AnApproverWhoseApprovalMovedStaysBarred(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	today := time.Now().Format("2006-01-02")
	id := w.sod5Raise(t, w.req, w.admin, false)
	if _, err := w.s.MarkUrgent(ctx, w.req, id, "Generator down", &VerbalApproval{How: "phone", On: today}, true); err != nil {
		t.Fatal(err)
	}
	if err := w.s.PayOnVerbalApproval(ctx, w.acc2, id, true, nil, w.rev(t, id), true); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.RecordPaymentForRequest(ctx, w.acc2, id, PaymentInput{PaidOn: today, Amount: 3000000, PaymentMode: "neft", ReferenceNo: "UTR-MV"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	// The approval to record moves only once its giver has left (decision 7);
	// Ajay is back afterwards.
	verbalGiverSetActive(t, w.s, w.admin.ID, false)
	if err := w.s.ReassignRequest(ctx, w.admin2, id, w.mgr.ID, "Ajay is travelling", true); err != nil {
		t.Fatal(err)
	}
	if err := w.s.RecordApproval(ctx, w.mgr, id, "", w.rev(t, id), true); err != nil {
		t.Fatal(err)
	}
	verbalGiverSetActive(t, w.s, w.admin.ID, true)
	r := sod5Request(t, w.s, id)
	if r.ManagerID == w.admin.ID || (r.ApprovedBy != nil && *r.ApprovedBy == w.admin.ID) || r.Status != "approved" {
		t.Fatalf("fixture: manager %d, approved_by %v, status %s", r.ManagerID, r.ApprovedBy, r.Status)
	}
	if !r.RaisedOrApprovedBy(w.admin.ID) {
		t.Fatalf("RaisedOrApprovedBy forgets the verbal approver once the approval moved (past approvers %v)", r.PastApprovers)
	}
	if err := w.s.HoldRequest(ctx, w.admin, id, "Which PO?"); !errors.Is(err, ErrHoldOwn) {
		t.Fatalf("the former approver holds it = %v, want ErrHoldOwn", err)
	}
	if err := w.s.ReserveRequest(ctx, w.admin, id); !errors.Is(err, ErrPayOwnApproved) {
		t.Fatalf("the former approver takes it to pay = %v, want ErrPayOwnApproved", err)
	}
	if err := w.s.ReserveRequest(ctx, w.y, id); err != nil {
		t.Fatalf("a colleague takes it to pay: %v", err)
	}
	if err := w.s.ReassignReservation(ctx, w.admin, id, w.acc2.ID, "Asha knows this vendor", true, false); !errors.Is(err, ErrReassignOwn) {
		t.Fatalf("the former approver reassigns it = %v, want ErrReassignOwn", err)
	}
	// Positive control: an administrator who never approved it.
	if err := w.s.ReassignReservation(ctx, w.admin2, id, w.acc2.ID, "Asha knows this vendor", true, false); err != nil {
		t.Fatalf("an administrator who never approved it reassigns: %v", err)
	}
	// The SQL form agrees: the queue's pool does not count it as takeable
	// for the former approver.
	var barred bool
	if err := w.s.DB().QueryRow(`SELECT `+raisedOrApprovedBySQL+` FROM payment_requests r WHERE r.id=?`,
		append(raisedOrApprovedByArgs(w.admin.ID), id)...).Scan(&barred); err != nil || !barred {
		t.Fatalf("raisedOrApprovedBySQL for the former approver = %v (%v)", barred, err)
	}
	if err := w.s.DB().QueryRow(`SELECT `+raisedOrApprovedBySQL+` FROM payment_requests r WHERE r.id=?`,
		append(raisedOrApprovedByArgs(w.admin2.ID), id)...).Scan(&barred); err != nil || barred {
		t.Fatalf("raisedOrApprovedBySQL for a bystander = %v (%v)", barred, err)
	}
}

// Review MAJOR 2: the past-approver lookups read history through the
// (entity_type, entity_id, created_at) index: the batched page lookup and
// the SQL form both.
func TestSOD5PastApproversUseTheEntityIndex(t *testing.T) {
	s := newTestStore(t)
	for name, c := range map[string]struct {
		q    string
		args []any
	}{
		"batched lookup":        {fmt.Sprintf(pastApproversSQL, "?,?"), []any{int64(1), int64(2)}},
		"raisedOrApprovedBySQL": {`SELECT ` + raisedOrApprovedBySQL + ` FROM payment_requests r WHERE r.id=?`, append(raisedOrApprovedByArgs(7), int64(1))},
	} {
		plan := queryPlan(t, s, c.q, c.args)
		if !strings.Contains(plan, "idx_audit_entity_id_created") || strings.Contains(plan, "SCAN a") {
			t.Fatalf("%s plan:\n%s", name, plan)
		}
	}
}

// Review round 2: lists do not look up who approved each row. The paged
// list and EachRequest (the CSV export) read no approval history at all; a
// per-row lookup would show as a search of audit_log under the alias a.
func TestSOD5ListsDoNoPerRowApproverLookup(t *testing.T) {
	s := newTestStore(t)
	perRow := regexp.MustCompile(`(?m)^(SEARCH|SCAN) a( |$)`)
	for name, opts := range map[string]RequestPageOptions{
		"paged list":  {RequestListOptions: RequestListOptions{Scope: ScopeAll, Limit: 50}},
		"EachRequest": {RequestListOptions: RequestListOptions{Scope: ScopeAll, Limit: RequestsUnlimited}},
	} {
		q, args := requestListQuery(opts)
		if plan := queryPlan(t, s, q, args); perRow.MatchString(plan) {
			t.Fatalf("%s reads approval history per row:\n%s", name, plan)
		}
	}
}

// Review MINOR 1: a send-back clears the hold, so the Accounts Manager who
// raised a statutory request may not send it back while a colleague's hold is
// on it; that colleague may.
func TestSOD5SendBackOfAHeldOwnRequest(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	// The colleague is an administrator: a second Accounts Manager would
	// take the review from the raiser altogether (decision 14).
	am2 := f.admin
	id := f.inReview(t, requestRow{"requester_id": f.am.ID, "type": "statutory", "treatment": "budget"})
	if err := f.s.HoldRequest(t.Context(), am2, id, "Which challan is this for?"); err != nil {
		t.Fatal(err)
	}
	comment := "Attach the challan before it is paid."
	if err := f.s.AccountsSendBack(t.Context(), f.am, id, comment, f.revision(t, id), 0, true); !errors.Is(err, ErrSendBackHeldOwn) {
		t.Fatalf("the raiser sends back a held request = %v, want ErrSendBackHeldOwn", err)
	}
	if r, _ := f.s.Request(t.Context(), id); !r.OnHold || r.Status != "accounts_review" {
		t.Fatalf("a refused send-back left status %s, on hold %v", r.Status, r.OnHold)
	}
	if err := f.s.AccountsSendBack(t.Context(), am2, id, comment, f.revision(t, id), 0, true); err != nil {
		t.Fatalf("a colleague sends it back: %v", err)
	}
}

// Review round 2: Accounts review refuses anyone who approved the request at
// any point, after the approval moved on too. Positive controls: an
// administrator who never approved it reviews it, and the Accounts Manager
// who raised a statutory request still may (the spec's exemption).
func TestSOD5PastApproverMayNotReview(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	w.sod5Review(t, true)
	moved := w.sod5Approved(t, w.req, w.admin, false)
	// The approval moved to Manoj afterwards, as an old reassignment left it.
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET manager_id=?, approved_by=? WHERE id=?`, w.mgr.ID, w.mgr.ID, moved); err != nil {
		t.Fatal(err)
	}
	if r := sod5Request(t, w.s, moved); r.Status != "accounts_review" || r.ManagerID == w.admin.ID {
		t.Fatalf("fixture: status %s, manager %d", r.Status, r.ManagerID)
	}
	decision := func(id int64) AccountsDecision {
		return AccountsDecision{AssigneeID: w.acc2.ID, Revision: w.rev(t, id)}
	}
	if err := w.s.AccountsApprove(ctx, w.admin, moved, decision(moved), true); !errors.Is(err, ErrOwnReview) {
		t.Fatalf("the former approver reviews it = %v, want ErrOwnReview", err)
	}
	if err := w.s.AccountsApprove(ctx, w.admin2, moved, decision(moved), true); err != nil {
		t.Fatalf("an administrator who never approved it reviews it: %v", err)
	}
	statutory := w.sod5Approved(t, w.am, w.mgr, false)
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET type='statutory' WHERE id=?`, statutory); err != nil {
		t.Fatal(err)
	}
	if err := w.s.AccountsApprove(ctx, w.am, statutory, decision(statutory), true); err != nil {
		t.Fatalf("the Accounts Manager reviews the statutory request they raised: %v", err)
	}
}

// Re-review MINOR 2: the refusal reads true for the current approver and for
// one whose approval was moved on: "you approved this request".
func TestSOD5PayOwnRefusalSaysYouApprovedIt(t *testing.T) {
	w := sod5Setup(t)
	ctx := t.Context()
	current := w.sod5Approved(t, w.req, w.admin, false)
	moved := w.sod5Approved(t, w.req, w.admin, false)
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET manager_id=?, approved_by=? WHERE id=?`, w.mgr.ID, w.mgr.ID, moved); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]int64{"current approver": current, "former approver": moved} {
		err := w.s.ReserveRequest(ctx, w.admin, id)
		if !errors.Is(err, ErrPayOwnApproved) || !strings.Contains(strings.ToLower(err.Error()), "you approved this request, so someone else must pay it") {
			t.Fatalf("%s takes it to pay = %v, want the you-approved-it refusal", name, err)
		}
	}
	// Positive control: an administrator who approved neither takes one.
	if err := w.s.ReserveRequest(ctx, w.admin2, current); err != nil {
		t.Fatalf("an administrator who approved neither: %v", err)
	}
}
