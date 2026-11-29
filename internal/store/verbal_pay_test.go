package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// localDay is the server-local YYYY-MM-DD daysAgo days before now, the shape
// paid_on and verbal_on are stored in.
func localDay(daysAgo int) string {
	return time.Now().AddDate(0, 0, -daysAgo).Format("2006-01-02")
}

// seedUrgentPending plants a pending urgent request submitted five days ago.
// extra columns override or add to the row (for example a recorded verbal
// approval).
func seedUrgentPending(t *testing.T, s *Store, seq int, requesterID, managerID, headID int64, extra requestRow) int64 {
	t.Helper()
	row := requestRow{
		"number": fmt.Sprintf("PR-2026-%06d", seq), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(18500000),
		"purpose": "Generator alternator repair", "vendor_payee": "Shakti Power Systems",
		"requester_id": requesterID, "manager_id": managerID, "urgent": 1, "urgency_reason": "Generator down",
		"submitted_at": time.Now().UTC().AddDate(0, 0, -5).Format("2006-01-02 15:04:05"),
	}
	for k, v := range extra {
		row[k] = v
	}
	return insertRequestRow(t, s, row)
}

// requesterVerbal is a verbal approval the requester recorded three days ago.
func requesterVerbal(requesterID int64) requestRow {
	return requestRow{"verbal_how": "phone", "verbal_on": localDay(3), "verbal_note": "approved on call 10:40", "verbal_recorded_by": requesterID}
}

// verbalPayment is a full payment of the seeded urgent request on paidOn.
func verbalPayment(paidOn string) PaymentInput {
	return PaymentInput{PaidOn: paidOn, Amount: 18500000, PaymentMode: "neft", ReferenceNo: "UTR-VERBAL"}
}

type verbalRow struct {
	Status, VerbalHow, VerbalOn, VerbalNote                                 string
	ProcessingBy, ApprovedBy, VerbalRecordedBy, VerbalCheckedBy, ApprovedAm sql.NullInt64
	ProcessingAt, ApprovedAt, ApprovalRecordedAt                            sql.NullString
	PaidOnVerbal                                                            int
}

func readVerbalRow(t *testing.T, s *Store, id int64) verbalRow {
	t.Helper()
	var v verbalRow
	if err := s.DB().QueryRow(`SELECT status, verbal_how, COALESCE(verbal_on,''), verbal_note, processing_by, approved_by,
		verbal_recorded_by, verbal_checked_by, approved_amount, processing_at, approved_at, approval_recorded_at, paid_on_verbal
		FROM payment_requests WHERE id=?`, id).Scan(&v.Status, &v.VerbalHow, &v.VerbalOn, &v.VerbalNote, &v.ProcessingBy, &v.ApprovedBy,
		&v.VerbalRecordedBy, &v.VerbalCheckedBy, &v.ApprovedAm, &v.ProcessingAt, &v.ApprovedAt, &v.ApprovalRecordedAt, &v.PaidOnVerbal); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPayOnVerbalApprovalRefusals(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	withVerbal := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requesterVerbal(requester.ID))
	notUrgent := seedUrgentPending(t, s, 2, requester.ID, mgrID, headID, requestRow{"urgent": 0, "urgency_reason": ""})
	approved := seedApprovedRequest(t, s, 3, requester.ID, mgrID, headID, 500000, 500000)
	noVerbal := seedUrgentPending(t, s, 4, requester.ID, mgrID, headID, nil)
	// The requester holding the grant still may not pay their own request.
	selfPay := seedUrgentPending(t, s, 5, acc.ID, mgrID, headID, requesterVerbal(acc.ID))
	good := &VerbalApproval{How: "phone", On: localDay(2)}

	cases := []struct {
		name       string
		actor      User
		id         int64
		checked    bool
		v          *VerbalApproval
		authorized bool
		want       error
	}{
		{"without the grant", acc, withVerbal, true, nil, false, ErrForbidden},
		{"unticked", acc, withVerbal, false, nil, true, ErrValidation},
		{"actor is the requester", acc, selfPay, true, nil, true, ErrForbidden},
		{"not urgent", acc, notUrgent, true, good, true, ErrForbidden},
		{"not pending", acc, approved, true, good, true, ErrForbidden},
		{"no verbal approval recorded or given", acc, noVerbal, true, nil, true, ErrValidation},
		{"verbal approval in the future", acc, noVerbal, true, &VerbalApproval{How: "phone", On: localDay(-1)}, true, ErrValidation},
		{"verbal approval before submission", acc, noVerbal, true, &VerbalApproval{How: "phone", On: localDay(9)}, true, ErrValidation},
		{"bad how", acc, noVerbal, true, &VerbalApproval{How: "telepathy", On: localDay(2)}, true, ErrValidation},
		{"missing request", acc, 987654, true, good, true, ErrNotFound},
	}
	for _, c := range cases {
		err := s.PayOnVerbalApproval(ctx, c.actor, c.id, c.checked, c.v, r2VerbalRevision(t, s, c.id), c.authorized)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
	for _, id := range []int64{withVerbal, notUrgent, noVerbal, selfPay} {
		if got := readVerbalRow(t, s, id); got.Status != "pending" || got.PaidOnVerbal != 0 || got.ApprovedAt.Valid {
			t.Errorf("request %d changed after a refusal: %+v", id, got)
		}
	}
}

func TestPayOnVerbalApprovalRefusesARequestOutOfScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requesterVerbal(requester.ID))
	outsider := seedUser(t, s, "outsider@example.com", "Outsider", "data_entry")
	roleID, err := s.CreateRole(ctx, acc, "Own-scoped accounts", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRolePermissions(ctx, acc, roleID, []Grant{{"payment", "pay_verbal"}}, []ScopeGrant{{"request", ScopeOwn}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`DELETE FROM user_roles WHERE user_id=?`, outsider.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO user_roles(user_id,role_id) VALUES(?,?)`, outsider.ID, roleID); err != nil {
		t.Fatal(err)
	}
	if err := s.PayOnVerbalApproval(ctx, outsider, id, true, nil, r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out of scope: err = %v, want ErrNotFound", err)
	}
}

func TestPayOnVerbalApprovalWithTheRequestersVerbalApproval(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requesterVerbal(requester.ID))

	// v is ignored when the requester has already recorded a verbal approval.
	if err := s.PayOnVerbalApproval(ctx, acc, id, true, &VerbalApproval{How: "message", On: localDay(1), Note: "ignored"}, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("PayOnVerbalApproval: %v", err)
	}
	got := readVerbalRow(t, s, id)
	if got.Status != "processing" || got.ProcessingBy.Int64 != acc.ID || !got.ProcessingAt.Valid {
		t.Errorf("reservation = %+v, want processing by %d", got, acc.ID)
	}
	if got.ApprovedAm.Int64 != 18500000 || got.ApprovedBy.Int64 != mgrID || !got.ApprovedAt.Valid {
		t.Errorf("stand-in approval = %+v, want 18500000 by manager %d", got, mgrID)
	}
	if got.PaidOnVerbal != 1 || got.VerbalCheckedBy.Int64 != acc.ID || got.ApprovalRecordedAt.Valid {
		t.Errorf("verbal flags = %+v", got)
	}
	if got.VerbalHow != "phone" || got.VerbalOn != localDay(3) || got.VerbalNote != "approved on call 10:40" || got.VerbalRecordedBy.Int64 != requester.ID {
		t.Errorf("the requester's verbal approval was overwritten: %+v", got)
	}
	req, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !req.ApprovalToRecord() {
		t.Error("ApprovalToRecord() = false after paying on verbal approval")
	}
	entries, err := s.Audit(ctx, "payment_request", id, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Action != "reserve_verbal" || !strings.Contains(entries[0].Summary, "Manager's verbal approval") || !strings.HasPrefix(entries[0].Summary, acc.Name) {
		t.Errorf("audit = %+v, want reserve_verbal naming the actor and approver", entries)
	}
}

func TestPayOnVerbalApprovalRecordsTheAccountantsVerbalApproval(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, nil)
	if err := s.PayOnVerbalApproval(ctx, acc, id, true, &VerbalApproval{How: " in_person ", On: localDay(2), Note: " met at site "}, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("PayOnVerbalApproval: %v", err)
	}
	got := readVerbalRow(t, s, id)
	if got.VerbalHow != "in_person" || got.VerbalOn != localDay(2) || got.VerbalNote != "met at site" ||
		got.VerbalRecordedBy.Int64 != acc.ID || got.VerbalCheckedBy.Int64 != acc.ID || got.PaidOnVerbal != 1 || got.Status != "processing" {
		t.Errorf("row = %+v", got)
	}
}

func TestTwoAccountantsRaceToPayOnVerbalApproval(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	other := seedUser(t, s, "accounts2@example.com", "Accounts Two", "admin")
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requesterVerbal(requester.ID))

	rev := r2VerbalRevision(t, s, id)
	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, actor := range []User{acc, other} {
		wg.Add(1)
		go func(i int, actor User) {
			defer wg.Done()
			<-start
			errs[i] = s.PayOnVerbalApproval(ctx, actor, id, true, nil, rev, true)
		}(i, actor)
	}
	close(start)
	wg.Wait()
	wins := 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrForbidden) || errors.Is(err, ErrRequestRaced):
		default:
			t.Errorf("loser got %v, want a refusal", err)
		}
	}
	if wins != 1 {
		t.Fatalf("wins = %d (%v), want exactly one", wins, errs)
	}
}

// PR-2026-000026: the money left the bank on the day of the verbal approval,
// before anything was approved in the app. The old rule compared paid_on with
// approved_at and refused it.
func TestPaymentDatedTheVerbalDaySucceeds(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requesterVerbal(requester.ID))
	if err := s.PayOnVerbalApproval(ctx, acc, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, acc, id, verbalPayment(localDay(4)), "settled", "", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("payment before the verbal approval: err = %v, want ErrValidation", err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, acc, id, verbalPayment(localDay(3)), "settled", "", nil); err != nil {
		t.Fatalf("payment on the verbal day: %v", err)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Errorf("status = %q, want completed", got)
	}
}

func TestReleasingAVerbalReservationGoesBackToAwaitingApproval(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requesterVerbal(requester.ID))
	if err := s.PayOnVerbalApproval(ctx, acc, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseRequest(ctx, acc, id, "wrong vendor bank", true, false); err != nil {
		t.Fatalf("ReleaseRequest: %v", err)
	}
	got := readVerbalRow(t, s, id)
	if got.Status != "pending" || got.ProcessingBy.Valid || got.ProcessingAt.Valid || got.ApprovedAm.Valid || got.ApprovedBy.Valid ||
		got.ApprovedAt.Valid || got.PaidOnVerbal != 0 || got.VerbalCheckedBy.Valid {
		t.Errorf("after release = %+v, want pending with the stand-in approval cleared", got)
	}
	if got.VerbalHow != "phone" || got.VerbalOn != localDay(3) || got.VerbalRecordedBy.Int64 != requester.ID {
		t.Errorf("the requester's verbal approval was not kept: %+v", got)
	}
	entries, err := s.Audit(ctx, "payment_request", id, 5)
	if err != nil {
		t.Fatal(err)
	}
	// Both rows share a second, so they are found by action, not by order.
	released := false
	for _, e := range entries {
		released = released || (e.Action == "release" && strings.Contains(e.Summary, "back to awaiting approval"))
	}
	if !released {
		t.Errorf("audit = %+v, want a release saying it went back to awaiting approval", entries)
	}
	// It can be paid on the verbal approval again.
	if err := s.PayOnVerbalApproval(ctx, acc, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("paying again after release: %v", err)
	}
}

func TestReleasingAVerbalReservationClearsTheAccountantsVerbalApproval(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, nil)
	if err := s.PayOnVerbalApproval(ctx, acc, id, true, &VerbalApproval{How: "phone", On: localDay(2)}, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseRequest(ctx, acc, id, "entered by mistake", true, false); err != nil {
		t.Fatal(err)
	}
	if got := readVerbalRow(t, s, id); got.Status != "pending" || got.VerbalHow != "" || got.VerbalOn != "" || got.VerbalRecordedBy.Valid {
		t.Errorf("after release = %+v, want the accountant's verbal approval cleared", got)
	}
}

// B4: approved in the app, but the money went out earlier on a verbal approval.
func TestPaidEarlierOnVerbalApproval(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	seed := func(seq int, urgent int) int64 {
		id := seedApprovedRequest(t, s, seq, requester.ID, mgrID, headID, 500000, 500000)
		if _, err := s.DB().Exec(`UPDATE payment_requests SET urgent=?, submitted_at=? WHERE id=?`, urgent,
			time.Now().UTC().AddDate(0, 0, -5).Format("2006-01-02 15:04:05"), id); err != nil {
			t.Fatal(err)
		}
		if err := s.ReserveRequest(ctx, acc, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	pay := func(v *VerbalApproval, authorized bool) PaymentInput {
		in := PaymentInput{PaidOn: localDay(3), Amount: 500000, PaymentMode: "neft", ReferenceNo: "UTR-B4", Verbal: v, VerbalAuthorized: authorized}
		return in
	}
	early := &VerbalApproval{How: "phone", On: localDay(3), Note: "approved on call"}

	urgent := seed(1, 1)
	if _, err := s.RecordPaymentForRequest(ctx, acc, urgent, pay(nil, true), "settled", "", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("early payment without the verbal approval: err = %v, want ErrValidation", err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, acc, urgent, pay(early, false), "settled", "", nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("without the grant: err = %v, want ErrForbidden", err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, acc, urgent, pay(&VerbalApproval{How: "phone", On: localDay(2)}, true), "settled", "", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("payment before the verbal day: err = %v, want ErrValidation", err)
	}
	if got := readVerbalRow(t, s, urgent); got.PaidOnVerbal != 0 || got.VerbalHow != "" {
		t.Fatalf("a refused payment left verbal fields behind: %+v", got)
	}
	if _, err := s.RecordPaymentForRequest(ctx, acc, urgent, pay(early, true), "settled", "", nil); err != nil {
		t.Fatalf("paid earlier on verbal approval: %v", err)
	}
	got := readVerbalRow(t, s, urgent)
	if got.Status != "completed" || got.PaidOnVerbal != 1 || got.VerbalHow != "phone" || got.VerbalOn != localDay(3) || got.VerbalNote != "approved on call" ||
		got.VerbalRecordedBy.Int64 != acc.ID || got.VerbalCheckedBy.Int64 != acc.ID || !got.ApprovalRecordedAt.Valid || got.ApprovalRecordedAt != got.ApprovedAt {
		t.Errorf("row = %+v", got)
	}

	normal := seed(2, 0)
	if _, err := s.RecordPaymentForRequest(ctx, acc, normal, pay(early, true), "settled", "", nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("not urgent: err = %v, want ErrForbidden", err)
	}
}

func TestQueueVerbalTabListsPendingUrgentRequests(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	later := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requestRow{"submitted_at": time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02 15:04:05")})
	earlier := seedUrgentPending(t, s, 2, requester.ID, mgrID, headID, requesterVerbal(requester.ID))
	seedUrgentPending(t, s, 3, requester.ID, mgrID, headID, requestRow{"urgent": 0})
	seedApprovedRequest(t, s, 4, requester.ID, mgrID, headID, 500000, 500000)

	set, err := s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Status: "verbal"})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Available) != 0 {
		t.Errorf("Available = %d rows, want none: a pending request is never taken for processing", len(set.Available))
	}
	if len(set.Unavailable) != 2 || set.Unavailable[0].ID != earlier || set.Unavailable[1].ID != later {
		t.Errorf("Unavailable = %+v, want [%d %d] in submission order", set.Unavailable, earlier, later)
	}
	if set.Counts.Verbal != 2 {
		t.Errorf("Counts.Verbal = %d, want 2", set.Counts.Verbal)
	}
}
