package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// staleVerbalFixture is a pending urgent request with a verbal approval the
// requester recorded, plus a second approver to reassign or route it to.
func staleVerbalFixture(t *testing.T) (*Store, User, User, User, int64) {
	t.Helper()
	s, requester, manager, id := markUrgentFixture(t, requestRow{
		"urgent": 1, "urgency_reason": "Generator down",
	})
	if _, err := s.DB().Exec(`UPDATE payment_requests SET verbal_how='phone', verbal_on=date('now','localtime'), verbal_note='on call', verbal_recorded_by=? WHERE id=?`, requester.ID, id); err != nil {
		t.Fatal(err)
	}
	other := seedUser(t, s, "other-approver@example.com", "Olga Other", "admin")
	return s, requester, manager, other, id
}

// assertNoVerbal checks the verbal approval is gone and the newest audit row
// carries the clearing in its Before/After snapshots.
func assertNoVerbal(t *testing.T, s *Store, id int64) {
	t.Helper()
	r, err := s.Request(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if r.VerbalHow != "" || r.VerbalOn != "" || r.VerbalNote != "" || r.VerbalRecordedBy != nil {
		t.Fatalf("verbal approval kept: how=%q on=%q note=%q by=%v", r.VerbalHow, r.VerbalOn, r.VerbalNote, r.VerbalRecordedBy)
	}
	a := latestMarkAudit(t, s, id)
	if !strings.Contains(a.BeforeJSON, `"VerbalHow":"phone"`) || !strings.Contains(a.AfterJSON, `"VerbalHow":""`) {
		t.Fatalf("audit %s does not record the cleared verbal approval:\nbefore %s\nafter %s", a.Action, a.BeforeJSON, a.AfterJSON)
	}
}

// plantOwnVerbalReservation is a request raised by holder, taken on a verbal
// approval and reserved by that same holder: a row no screen should be able to
// reach, which the store must still refuse to pay.
func plantOwnVerbalReservation(t *testing.T, s *Store, seq int, holder User, managerID, headID int64) int64 {
	t.Helper()
	return seedUrgentPending(t, s, seq, holder.ID, managerID, headID, requestRow{
		"status": "processing", "processing_by": holder.ID, "processing_at": sqlNow,
		"approved_amount": int64(18500000), "approved_by": managerID, "approved_at": sqlNow,
		"verbal_how": "phone", "verbal_on": localDay(3), "verbal_recorded_by": holder.ID, "paid_on_verbal": 1,
	})
}

func TestRecordPaymentRefusesTheRequesterOfAVerbalRequest(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, mgrID, headID := seedRequestParty(t, s)
	id := plantOwnVerbalReservation(t, s, 1, acc, mgrID, headID)
	if _, err := s.RecordPaymentForRequest(ctx, acc, id, verbalPayment(localDay(0)), "settled", "", nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("requester pays their own verbal request: err = %v, want ErrForbidden", err)
	}
	// Ruling R3-5: an ordinary request's requester may not pay it either, and
	// a holder who neither raised nor approved it may.
	plain := seedApprovedRequest(t, s, 2, acc.ID, mgrID, headID, 500000, 500000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, acc.ID, plain); err != nil {
		t.Fatal(err)
	}
	pay := PaymentInput{PaidOn: localDay(0), Amount: 500000, PaymentMode: "neft", ReferenceNo: "UTR-1"}
	if _, err := s.RecordPaymentForRequest(ctx, acc, plain, pay, "settled", "", nil); !errors.Is(err, ErrPayOwnRaised) {
		t.Fatalf("ordinary request paid by its requester: err = %v, want ErrPayOwnRaised", err)
	}
	other := seedUser(t, s, "other-payer@example.com", "Omar Payer", "admin")
	if _, err := s.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, other.ID, plain); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, other, plain, pay, "settled", "", nil); err != nil {
		t.Fatalf("ordinary request paid by someone else: %v", err)
	}
}

func TestReassignReservationRefusesTheRequesterOfAVerbalRequest(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, "")
	refused := func(err error) bool {
		return errors.Is(err, ErrValidation) && strings.Contains(strings.ToLower(err.Error()), "raised or approved this request")
	}
	if err := s.ReassignReservation(ctx, p.other, id, p.requester.ID, "cover", true, false); !refused(err) {
		t.Fatalf("reservation handed to the requester: err = %v, want the raised-or-approved refusal", err)
	}
	// Ruling R3-5: an ordinary reservation may not go to its requester
	// either, and still goes to anyone else active.
	plain := seedApprovedRequest(t, s, 2, p.requester.ID, p.manager.ID, p.headID, 500000, 500000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, p.accountant.ID, plain); err != nil {
		t.Fatal(err)
	}
	if err := s.ReassignReservation(ctx, p.other, plain, p.requester.ID, "cover", true, false); !refused(err) {
		t.Fatalf("ordinary reservation to its requester: err = %v, want the raised-or-approved refusal", err)
	}
	if err := s.ReassignReservation(ctx, p.accountant, plain, p.other.ID, "cover", true, false); err != nil {
		t.Fatalf("ordinary reservation to a colleague: %v", err)
	}
}

func TestPayOnVerbalApprovalRefusesTheApprover(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	_, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requesterVerbal(requester.ID))
	manager, err := s.UserByID(ctx, mgrID)
	if err != nil {
		t.Fatal(err)
	}
	err = s.PayOnVerbalApproval(ctx, manager, id, true, nil, r2VerbalRevision(t, s, id), true)
	if !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "you approved this request") {
		t.Fatalf("approver pays on their own verbal approval: err = %v, want the approver refusal", err)
	}
	if got := requestStatus(t, s, id); got != "pending" {
		t.Fatalf("status = %q after the refusal", got)
	}
}

// R3-4: paying on a verbal approval stands in for the approval, and approval
// no longer checks the lock of the needed-by month. The payment that follows is
// judged by its own paid_on (TestLOCKOverdueStatutoryApprovedAndPaidWhileItsDueMonthIsLocked).
func TestPayOnVerbalApprovalIgnoresTheNeededByMonthLock(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requestRow{
		"needed_by": "2026-10-15", "verbal_how": "phone", "verbal_on": localDay(3), "verbal_recorded_by": requester.ID,
	})
	if err := s.LockMonth(ctx, acc, "2026-10", "closed"); err != nil {
		t.Fatal(err)
	}
	if err := s.PayOnVerbalApproval(ctx, acc, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("pay on verbal with the needed-by month locked: %v", err)
	}
	if got := requestStatus(t, s, id); got != "processing" {
		t.Fatalf("status = %q after pay on verbal, want processing", got)
	}
}

func TestMarkUrgentAndRecordApprovalFailClosedWithoutTheGrant(t *testing.T) {
	ctx := context.Background()
	s, requester, _, id := markUrgentFixture(t, nil)
	if _, err := s.MarkUrgent(ctx, requester, id, "Generator down", nil, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("MarkUrgent unauthorized: err = %v, want ErrForbidden", err)
	}
	if r, _ := s.Request(ctx, id); r.Urgent {
		t.Fatal("MarkUrgent wrote without the grant")
	}

	s2 := newTestStore(t)
	p := seedVerbalParty(t, s2)
	paid := plantVerbalPaid(t, s2, p, 1, "2026-11-18")
	if err := s2.RecordApproval(ctx, p.manager, paid, "", r2VerbalRevision(t, s2, paid), false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("RecordApproval unauthorized: err = %v, want ErrForbidden", err)
	}
	if r, _ := s2.Request(ctx, paid); !r.ApprovalToRecord() {
		t.Fatal("RecordApproval wrote without the grant")
	}
}

// The handler's grant is not trusted alone: the store reads the actor's
// permissions in the write transaction and refuses without payment:pay_verbal.
func TestPayOnVerbalApprovalChecksTheGrantInTheStore(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requesterVerbal(requester.ID))
	viewer := seedUser(t, s, "viewer@example.com", "Vera Viewer", "data_entry")
	roleID, err := s.CreateRole(ctx, acc, "Sees every request", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRolePermissions(ctx, acc, roleID, []Grant{{"request", "view"}}, []ScopeGrant{{"request", ScopeAll}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`DELETE FROM user_roles WHERE user_id=?`, viewer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO user_roles(user_id,role_id) VALUES(?,?)`, viewer.ID, roleID); err != nil {
		t.Fatal(err)
	}
	if err := s.PayOnVerbalApproval(ctx, viewer, id, true, nil, r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("pay without the grant in the store: err = %v, want ErrForbidden", err)
	}
	if got := requestStatus(t, s, id); got != "pending" {
		t.Fatalf("status = %q after the refusal", got)
	}
}

// B4 marks the request paid on a verbal approval inside the payment; the
// request's audit row for that payment carries the verbal columns it wrote.
func TestPaidEarlierOnVerbalApprovalAuditsTheVerbalColumns(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, mgrID, headID, 500000, 500000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET urgent=1, submitted_at=datetime('now','-5 days') WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(ctx, acc, id); err != nil {
		t.Fatal(err)
	}
	in := PaymentInput{PaidOn: localDay(3), Amount: 500000, PaymentMode: "neft", ReferenceNo: "UTR-B4",
		Verbal: &VerbalApproval{How: "phone", On: localDay(3), Note: "on call"}, VerbalAuthorized: true}
	if _, err := s.RecordPaymentForRequest(ctx, acc, id, in, "settled", "", nil); err != nil {
		t.Fatal(err)
	}
	var before, after string
	if err := s.DB().QueryRow(`SELECT COALESCE(before_json,''), COALESCE(after_json,'') FROM audit_log
		WHERE entity_type='payment_request' AND entity_id=? AND after_json LIKE '%payment_id%' ORDER BY id DESC LIMIT 1`, id).Scan(&before, &after); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"paid_on_verbal":1`, `"verbal_how":"phone"`, `"verbal_on":"` + localDay(3) + `"`, `"verbal_note":"on call"`,
		`"verbal_recorded_by":`, `"verbal_checked_by":`, `"approval_recorded_at":`} {
		if !strings.Contains(after, want) {
			t.Errorf("audit after %s lacks %s", after, want)
		}
	}
	if !strings.Contains(before, `"paid_on_verbal":0`) {
		t.Errorf("audit before %s lacks paid_on_verbal 0", before)
	}
}

func TestVerbalHowPhrase(t *testing.T) {
	for how, want := range map[string]string{"phone": "by phone", "in_person": "in person", "message": "by message", "": ""} {
		if got := VerbalHowPhrase(how); got != want {
			t.Errorf("VerbalHowPhrase(%q) = %q, want %q", how, got, want)
		}
	}
	// The audit line of a paid-earlier verbal approval reads like every other.
	if got, want := payVerbalLabel(VerbalApproval{How: "in_person", On: "2026-11-18"}), "in person, 18 Nov 2026"; got != want {
		t.Errorf("payVerbalLabel = %q, want %q", got, want)
	}
}

func TestApprovalGapDaysIsExportedInLocalDays(t *testing.T) {
	recorded := time.Date(2026, 11, 21, 10, 0, 0, 0, time.Local)
	if got, err := ApprovalGapDays(recorded, "2026-11-18"); err != nil || got != 3 {
		t.Fatalf("ApprovalGapDays = %d, %v; want 3", got, err)
	}
}

func TestApprovalToRecordIsFalseWhenCancelled(t *testing.T) {
	r := Request{PaidOnVerbal: true, Status: "processing"}
	if !r.ApprovalToRecord() {
		t.Fatal("processing: ApprovalToRecord() = false, want true")
	}
	r.Status = "cancelled"
	if r.ApprovalToRecord() {
		t.Fatal("cancelled: ApprovalToRecord() = true, want false")
	}
}

func TestReturnClearsTheVerbalApproval(t *testing.T) {
	s, _, manager, _, id := staleVerbalFixture(t)
	if err := s.ReturnRequest(context.Background(), manager, id, "Fix the invoice"); err != nil {
		t.Fatal(err)
	}
	assertNoVerbal(t, s, id)
}

func TestReassignWhilePendingClearsTheVerbalApproval(t *testing.T) {
	s, _, manager, other, id := staleVerbalFixture(t)
	if err := s.ReassignRequest(context.Background(), manager, id, other.ID, "On leave", false); err != nil {
		t.Fatal(err)
	}
	assertNoVerbal(t, s, id)
}

func TestEditClearsTheVerbalApprovalWhenApproverAmountOrUrgencyChange(t *testing.T) {
	cases := map[string]func(in *RequestInput, other User){
		"approver": func(in *RequestInput, other User) { in.ManagerID = other.ID },
		"amount":   func(in *RequestInput, _ User) { in.Amount += 100 },
		"urgent off": func(in *RequestInput, _ User) {
			in.Urgent, in.UrgencyReason = false, ""
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s, requester, _, other, id := staleVerbalFixture(t)
			r, err := s.Request(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			in := requestInputOf(r)
			change(&in, other)
			if err := s.UpdateRequest(context.Background(), requester, id, in); err != nil {
				t.Fatal(err)
			}
			assertNoVerbal(t, s, id)
		})
	}
}

func TestEditKeepsTheVerbalApprovalForOtherChanges(t *testing.T) {
	s, requester, _, _, id := staleVerbalFixture(t)
	r, err := s.Request(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	in := requestInputOf(r)
	in.Purpose = "Generator alternator repair"
	if err := s.UpdateRequest(context.Background(), requester, id, in); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.Request(context.Background(), id); after.VerbalHow != "phone" || after.VerbalOn == "" {
		t.Fatalf("an unrelated edit dropped the verbal approval: %+v", after)
	}
}
