package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// reviewFixture is the cast of an Accounts review: a requester, the approving
// manager, an Accounts Manager, two Accounts colleagues, a clerk who cannot
// record payments and a deactivated accountant.
type reviewFixture struct {
	s                       *Store
	admin                   User
	requester, manager, am  User
	acc1, acc2, clerk, gone User
	headID                  int64
	seq                     int
}

func roleIDNamed(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	var id int64
	if err := s.DB().QueryRow(`SELECT id FROM roles WHERE name=?`, name).Scan(&id); err != nil {
		t.Fatalf("role %q: %v", name, err)
	}
	return id
}

func withRole(t *testing.T, s *Store, admin User, email, name, role string) User {
	t.Helper()
	u := seedUser(t, s, email, name, "data_entry")
	if err := s.SetUserRoles(t.Context(), admin, u.ID, []int64{roleIDNamed(t, s, role)}); err != nil {
		t.Fatalf("SetUserRoles %s: %v", role, err)
	}
	return u
}

func newReviewFixture(t *testing.T) *reviewFixture {
	t.Helper()
	s := newTestStore(t)
	f := &reviewFixture{s: s}
	f.admin = seedUser(t, s, "admin@example.com", "Asha Admin", "admin")
	f.requester = seedUser(t, s, "sneha@example.com", "Sneha Pillai", "data_entry")
	f.manager = seedUser(t, s, "kumar@example.com", "R. Kumar", "admin")
	f.am = withRole(t, s, f.admin, "priya@example.com", "Priya Nair", "Accounts Manager")
	f.acc1 = withRole(t, s, f.admin, "lakshmi@example.com", "Lakshmi Iyer", "Accounts")
	f.acc2 = withRole(t, s, f.admin, "arun@example.com", "Arun Shah", "Accounts")
	clerkRole, err := s.CreateRole(t.Context(), f.admin, "Clerk", "raises requests only")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO role_permissions(role_id,resource,action) VALUES(?,'request','create')`, clerkRole); err != nil {
		t.Fatal(err)
	}
	f.clerk = withRole(t, s, f.admin, "clerk@example.com", "Cleo Clerk", "Clerk")
	f.gone = withRole(t, s, f.admin, "gone@example.com", "Gita Gone", "Accounts")
	if _, err := s.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, f.gone.ID); err != nil {
		t.Fatal(err)
	}
	f.headID = seedHead(t, s, "Ridge Metro Phase II", "Electrical works")
	return f
}

func (f *reviewFixture) enable(t *testing.T, on bool) {
	t.Helper()
	v := "0"
	if on {
		v = "1"
	}
	if err := f.s.SetAppSetting(t.Context(), f.admin, SettingAccountsReview, v); err != nil {
		t.Fatal(err)
	}
}

// inReview plants a request approved for ₹1,00,000 and waiting in Accounts
// review. extra columns override the defaults.
func (f *reviewFixture) inReview(t *testing.T, extra requestRow) int64 {
	t.Helper()
	f.seq++
	row := requestRow{
		"number": fmt.Sprintf("PR-2026-%06d", 140+f.seq), "status": "accounts_review", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, f.s, f.headID), "head_id": f.headID, "amount": int64(10000000),
		"purpose": "Panel wiring, Block C", "short_title": "Panel wiring, Block C", "vendor_payee": "Sundaram Electricals",
		"requester_id": f.requester.ID, "manager_id": f.manager.ID,
		"approved_amount": int64(10000000), "approved_by": f.manager.ID, "approved_at": sqlNow, "submitted_at": sqlNow,
	}
	for k, v := range extra {
		row[k] = v
	}
	return insertRequestRow(t, f.s, row)
}

func (f *reviewFixture) revision(t *testing.T, id int64) string {
	t.Helper()
	req, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := f.s.RequestEditRevision(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

func lastAuditSummary(t *testing.T, s *Store, id int64, action string) string {
	t.Helper()
	var summary string
	if err := s.DB().QueryRow(`SELECT summary FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action=? ORDER BY id DESC LIMIT 1`, id, action).Scan(&summary); err != nil {
		t.Fatalf("audit %s on %d: %v", action, id, err)
	}
	return summary
}

var reviewTDS2000 = []Deduction{{Kind: "tds", Section: "194C", Rate: "2", Amount: 200000}}

func TestApproveGoesToAccountsReviewWhenEnabled(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := auditRequest(t, f.s, f.requester, f.manager, f.headID, 10000000)
	if err := f.s.ApproveRequest(t.Context(), f.manager, id, 10000000, ""); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, f.s, id); got != "accounts_review" {
		t.Fatalf("status = %q, want accounts_review", got)
	}
	if s := lastAuditSummary(t, f.s, id, "approve"); !strings.HasPrefix(s, "R. Kumar approved") || !strings.Contains(s, "Accounts review") {
		t.Fatalf("approve summary = %q", s)
	}
}

func TestApproveStaysApprovedWhenDisabled(t *testing.T) {
	f := newReviewFixture(t)
	id := auditRequest(t, f.s, f.requester, f.manager, f.headID, 10000000)
	if err := f.s.ApproveRequest(t.Context(), f.manager, id, 10000000, ""); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, f.s, id); got != "approved" {
		t.Fatalf("status = %q, want approved", got)
	}
}

func TestAccountsApproveAssignsWithDeductions(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, nil)
	err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{
		AssigneeID: f.acc1.ID, Deductions: reviewTDS2000, Note: "Pay before Friday", Revision: f.revision(t, id)}, true)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "processing" || req.ProcessingBy == nil || *req.ProcessingBy != f.acc1.ID {
		t.Fatalf("status %q holder %v, want processing by %d", req.Status, req.ProcessingBy, f.acc1.ID)
	}
	if req.AssignedBy == nil || *req.AssignedBy != f.am.ID || req.AssignNote != "Pay before Friday" {
		t.Fatalf("assigned_by %v note %q", req.AssignedBy, req.AssignNote)
	}
	if req.AccountsReviewedBy == nil || *req.AccountsReviewedBy != f.am.ID || req.AccountsReviewedAt == "" {
		t.Fatalf("reviewed by %v at %q", req.AccountsReviewedBy, req.AccountsReviewedAt)
	}
	ds, err := f.s.RequestDeductions(t.Context(), id)
	if err != nil || len(ds) != 1 || ds[0].Amount != 200000 || ds[0].Section != "194C" {
		t.Fatalf("deductions = %+v, %v", ds, err)
	}
	want := "Priya Nair approved it for payment with TDS ₹2,000.00 (194C) and assigned it to Lakshmi Iyer"
	if s := lastAuditSummary(t, f.s, id, "accounts_approve"); s != want {
		t.Fatalf("summary = %q, want %q", s, want)
	}

	// Assigning to oneself, with no deductions.
	self := f.inReview(t, nil)
	if err := f.s.AccountsApprove(t.Context(), f.am, self, AccountsDecision{AssigneeID: f.am.ID, Revision: f.revision(t, self)}, true); err != nil {
		t.Fatal(err)
	}
	if s := lastAuditSummary(t, f.s, self, "accounts_approve"); s != "Priya Nair approved it for payment and assigned it to themselves" {
		t.Fatalf("self summary = %q", s)
	}
}

func TestAccountsApproveRefusals(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	pending := f.inReview(t, requestRow{"status": "pending", "approved_amount": nil, "approved_by": nil, "approved_at": nil})
	ownRaised := f.inReview(t, requestRow{"requester_id": f.am.ID})
	ownApproved := f.inReview(t, requestRow{"manager_id": f.am.ID, "approved_by": f.am.ID})
	ok := f.inReview(t, nil)

	cases := []struct {
		name       string
		id         int64
		d          AccountsDecision
		authorized bool
		want       error
		msg        string
	}{
		{"wrong status", pending, AccountsDecision{AssigneeID: f.acc1.ID}, true, ErrValidation, ""},
		{"actor is the requester", ownRaised, AccountsDecision{AssigneeID: f.acc1.ID}, true, ErrForbidden, "You raised or approved this request"},
		{"actor is the approver", ownApproved, AccountsDecision{AssigneeID: f.acc1.ID}, true, ErrForbidden, "another Accounts Manager or an admin"},
		{"no assignee", ok, AccountsDecision{}, true, ErrValidation, "Choose who will pay it."},
		{"inactive assignee", ok, AccountsDecision{AssigneeID: f.gone.ID}, true, ErrValidation, ""},
		{"assignee cannot record payments", ok, AccountsDecision{AssigneeID: f.clerk.ID}, true, ErrValidation, ""},
		{"deductions equal gross", ok, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: []Deduction{{Kind: "tds", Amount: 10000000}}}, true, ErrValidation, "Net to transfer must be more than ₹0"},
		{"negative deduction", ok, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: []Deduction{{Kind: "tds", Amount: -100}}}, true, ErrValidation, "A deduction can't be negative."},
		{"not authorized", ok, AccountsDecision{AssigneeID: f.acc1.ID}, false, ErrForbidden, ""},
		{"stale revision", ok, AccountsDecision{AssigneeID: f.acc1.ID, Revision: "old"}, true, ErrValidation, ""},
	}
	for _, c := range cases {
		if c.d.Revision == "" {
			c.d.Revision = f.revision(t, c.id)
		}
		err := f.s.AccountsApprove(t.Context(), f.am, c.id, c.d, c.authorized)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
			continue
		}
		if c.msg != "" && !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: err = %q, want it to say %q", c.name, err, c.msg)
		}
	}
	for _, id := range []int64{ownRaised, ownApproved, ok} {
		if got := requestStatus(t, f.s, id); got != "accounts_review" {
			t.Errorf("request %d moved to %q after a refusal", id, got)
		}
	}
	// A statutory request the Accounts Manager raised is theirs to review:
	// management approved it.
	statutory := f.inReview(t, requestRow{"requester_id": f.am.ID, "type": "statutory", "treatment": "budget"})
	if err := f.s.AccountsApprove(t.Context(), f.am, statutory, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, statutory)}, true); err != nil {
		t.Fatalf("own statutory request: %v", err)
	}
}

func TestAccountsApproveRace(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	am2 := withRole(t, f.s, f.admin, "meera@example.com", "Meera Das", "Accounts Manager")
	id := f.inReview(t, nil)
	rev := f.revision(t, id)
	ctx := context.Background()
	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, actor := range []User{f.am, am2} {
		wg.Add(1)
		go func(i int, actor User) {
			defer wg.Done()
			<-start
			errs[i] = f.s.AccountsApprove(ctx, actor, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: reviewTDS2000, Revision: rev}, true)
		}(i, actor)
	}
	close(start)
	wg.Wait()
	wins, losses := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrValidation) && strings.Contains(err.Error(), "Already decided by") && strings.Contains(err.Error(), "Nothing was saved."):
			losses++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 || losses != 1 {
		t.Fatalf("wins %d losses %d (%v)", wins, losses, errs)
	}
	ds, err := f.s.RequestDeductions(ctx, id)
	if err != nil || len(ds) != 1 {
		t.Fatalf("deductions after the race = %+v, %v", ds, err)
	}
	// The database is still writable.
	done := make(chan error, 1)
	go func() { done <- f.s.SetAppSetting(ctx, f.admin, SettingAccountsReview, "1") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("write after the race blocked")
	}
}

func TestAccountsSendBackReturnsToApprover(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, nil)
	// A draft deduction from an earlier look at it.
	if _, err := f.s.DB().Exec(`INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order) VALUES(?,'tds','194C','2',200000,'',0)`, id); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AccountsSendBack(t.Context(), f.am, id, "too short", f.revision(t, id), 0, true); !errors.Is(err, ErrValidation) {
		t.Fatalf("short comment: %v", err)
	}
	if err := f.s.AccountsSendBack(t.Context(), f.am, id, "Invoice is for Block D, not C", f.revision(t, id), 0, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unauthorized: %v", err)
	}
	if err := f.s.AccountsSendBack(t.Context(), f.am, id, "Invoice is for Block D, not C", f.revision(t, id), 0, true); err != nil {
		t.Fatal(err)
	}
	req, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "pending" || req.ManagerID != f.manager.ID || req.ApprovedAmount != nil || req.ApprovedAt != nil {
		t.Fatalf("after send back: %+v", req)
	}
	// Ruling R3: a send back drops the draft; the next review starts again
	// from the vendor suggestion.
	if ds, _ := f.s.RequestDeductions(t.Context(), id); len(ds) != 0 {
		t.Fatalf("send back kept the draft deductions: %+v", ds)
	}
	if s := lastAuditSummary(t, f.s, id, "accounts_return"); s != "Priya Nair sent it back to R. Kumar: Invoice is for Block D, not C" {
		t.Fatalf("summary = %q", s)
	}
}

func TestReleaseOfAssignedReturnsToReview(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, nil)
	if err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: reviewTDS2000, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ReleaseRequest(t.Context(), f.acc1, id, "bank amount must differ", true, false); err != nil {
		t.Fatal(err)
	}
	req, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "accounts_review" || req.ProcessingBy != nil || req.AssignedBy != nil {
		t.Fatalf("after release: status %q holder %v assigned_by %v", req.Status, req.ProcessingBy, req.AssignedBy)
	}
	if ds, _ := f.s.RequestDeductions(t.Context(), id); len(ds) != 1 {
		t.Fatalf("deductions lost on release: %+v", ds)
	}
	if s := lastAuditSummary(t, f.s, id, "release"); s != "Lakshmi Iyer released it back to Accounts review: bank amount must differ" {
		t.Fatalf("summary = %q", s)
	}
	// A self-reserved in-flight request still goes back to approved.
	old := seedApprovedRequest(t, f.s, 900, f.requester.ID, f.manager.ID, f.headID, 500000, 500000)
	if err := f.s.ReserveRequest(t.Context(), f.acc1, old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ReleaseRequest(t.Context(), f.acc1, old, "not mine", true, false); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, f.s, old); got != "approved" {
		t.Fatalf("in-flight release = %q, want approved", got)
	}
}

func TestContinuePartialReturnsToReviewWhenEnabled(t *testing.T) {
	for _, on := range []bool{true, false} {
		f := newReviewFixture(t)
		f.enable(t, on)
		id := f.inReview(t, requestRow{"status": "partial_review", "processing_by": f.acc1.ID, "assigned_by": f.am.ID})
		if _, err := f.s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id,settlement,partial_reason)
			VALUES(?,date('now'),4000000,'Sundaram','neft','UTR1',?,?,'partial','half now')`, f.headID, f.acc1.ID, id); err != nil {
			t.Fatal(err)
		}
		if err := f.s.ContinuePartial(t.Context(), f.manager, id, "pay the rest next week"); err != nil {
			t.Fatal(err)
		}
		want := "approved"
		if on {
			want = "accounts_review"
		}
		req, _ := f.s.Request(t.Context(), id)
		if req.Status != want || req.ProcessingBy != nil || req.AssignedBy != nil {
			t.Fatalf("enabled=%v: status %q holder %v assigned_by %v, want %s", on, req.Status, req.ProcessingBy, req.AssignedBy, want)
		}
	}
}

func TestCancellationDeclineReturnsToReview(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, nil)
	if err := f.s.RequestCancellation(t.Context(), f.requester, id, "vendor cancelled the order"); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, f.s, id); got != "cancellation_requested" {
		t.Fatalf("status = %q", got)
	}
	if err := f.s.DecideCancellation(t.Context(), f.manager, id, false, "still owed"); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, f.s, id); got != "accounts_review" {
		t.Fatalf("after decline = %q, want accounts_review", got)
	}
	// An approved request still returns to approved.
	old := seedApprovedRequest(t, f.s, 901, f.requester.ID, f.manager.ID, f.headID, 500000, 500000)
	if err := f.s.RequestCancellation(t.Context(), f.requester, old, "no longer needed"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DecideCancellation(t.Context(), f.manager, old, false, "still owed"); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, f.s, old); got != "approved" {
		t.Fatalf("approved request after decline = %q", got)
	}
}

func TestReviewRowsStillActionableWhenSwitchOff(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	a := f.inReview(t, nil)
	b := f.inReview(t, nil)
	f.enable(t, false)
	if err := f.s.AccountsApprove(t.Context(), f.am, a, AccountsDecision{AssigneeID: f.acc2.ID, Revision: f.revision(t, a)}, true); err != nil {
		t.Fatalf("approve with the switch off: %v", err)
	}
	if err := f.s.AccountsSendBack(t.Context(), f.am, b, "Wrong head, please re-check", f.revision(t, b), 0, true); err != nil {
		t.Fatalf("send back with the switch off: %v", err)
	}
	page, err := f.s.AccountsReviewList(t.Context(), AccountsReviewOptions{Scope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Requests) != 0 {
		t.Fatalf("queue after acting = %d rows", len(page.Requests))
	}
}

func TestVerbalPayNeedsAccountsReviewWhenEnabled(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := seedUrgentPending(t, f.s, 950, f.requester.ID, f.manager.ID, f.headID, requesterVerbal(f.requester.ID))
	// A plain accountant holds pay_verbal but not accounts_review:approve.
	if err := f.s.PayOnVerbalApproval(t.Context(), f.acc1, id, true, nil, r2VerbalRevision(t, f.s, id), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("plain Accounts with the switch on: %v, want ErrForbidden", err)
	}
	// The Accounts Manager pays it and assigns it with a deduction.
	err := f.s.PayOnVerbalAndAssign(t.Context(), f.am, id, true, nil,
		AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id), Deductions: []Deduction{{Kind: "tds", Section: "194C", Amount: 370000}}}, true)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := f.s.Request(t.Context(), id)
	if req.Status != "processing" || !req.PaidOnVerbal || req.ProcessingBy == nil || *req.ProcessingBy != f.acc1.ID || req.AssignedBy == nil {
		t.Fatalf("after verbal assign: %+v", req)
	}
	if ds, _ := f.s.RequestDeductions(t.Context(), id); len(ds) != 1 {
		t.Fatalf("verbal deductions = %+v", ds)
	}
	if s := lastAuditSummary(t, f.s, id, "reserve_verbal"); !strings.HasPrefix(s, "Priya Nair approved the verbal pay-out with TDS") || !strings.HasSuffix(s, "and assigned it to Lakshmi Iyer") {
		t.Fatalf("summary = %q", s)
	}
	// With the switch off, plain Accounts may pay on a verbal approval as before.
	f.enable(t, false)
	other := seedUrgentPending(t, f.s, 951, f.requester.ID, f.manager.ID, f.headID, requesterVerbal(f.requester.ID))
	if err := f.s.PayOnVerbalApproval(t.Context(), f.acc1, other, true, nil, r2VerbalRevision(t, f.s, other), true); err != nil {
		t.Fatalf("switch off: %v", err)
	}
}

func TestAccountsReviewQueueOrder(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	oldest := f.inReview(t, requestRow{"approved_at": "2026-11-01 09:00:00"})
	newer := f.inReview(t, requestRow{"approved_at": "2026-11-03 09:00:00"})
	urgent := f.inReview(t, requestRow{"approved_at": "2026-11-04 09:00:00", "urgent": 1, "urgency_reason": "site stopped"})
	verbal := seedUrgentPending(t, f.s, 960, f.requester.ID, f.manager.ID, f.headID, requesterVerbal(f.requester.ID))
	// A pending urgent request with no verbal approval is the approver's, not Accounts'.
	seedUrgentPending(t, f.s, 961, f.requester.ID, f.manager.ID, f.headID, nil)
	f.inReview(t, requestRow{"status": "approved"})
	page, err := f.s.AccountsReviewList(t.Context(), AccountsReviewOptions{Scope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, r := range page.Requests {
		got = append(got, r.ID)
	}
	want := []int64{verbal, urgent, oldest, newer}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if q, _ := f.s.AccountsReviewList(t.Context(), AccountsReviewOptions{Scope: ScopeAll, Query: "000960"}); len(q.Requests) != 1 || q.Requests[0].ID != verbal {
		t.Fatalf("search = %+v", q.Requests)
	}
}

func TestAssigneeCandidatesLoad(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	for i := 0; i < 2; i++ {
		f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc2.ID, "processing_at": sqlNow})
	}
	f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc2.ID, "processing_at": "2020-01-01 00:00:00"})
	f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow})
	cands, err := f.s.AssigneeCandidates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]AssigneeLoad{}
	var order []string
	for _, c := range cands {
		byID[c.User.ID] = c
		order = append(order, c.User.Name)
	}
	if _, ok := byID[f.gone.ID]; ok {
		t.Error("a deactivated user is offered")
	}
	if _, ok := byID[f.clerk.ID]; ok {
		t.Error("a user without payment:process is offered")
	}
	if byID[f.acc2.ID].Open != 3 || byID[f.acc2.ID].Stale != 1 || byID[f.acc1.ID].Open != 1 {
		t.Fatalf("loads = %+v", byID)
	}
	// Fewest open first, then by name.
	for i := 1; i < len(cands); i++ {
		a, b := cands[i-1], cands[i]
		if a.Open > b.Open || (a.Open == b.Open && a.User.Name > b.User.Name) {
			t.Fatalf("order = %v", order)
		}
	}
}
