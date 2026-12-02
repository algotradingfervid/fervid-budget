package store

// Leak fixes, group verbal (a-L02, a-L03, b-L01, b-L02, a-L06, d-L06 =
// b-L03, a-L08). Each test checks a surface other than the one acted on: the
// Urgent · verbal tab, its count and badge, the Accounts review badge, the
// approver's waiting list and the pay and mark-urgent refusals.

import (
	"errors"
	"strings"
	"testing"
)

// lfVerbalTab reports whether id is in the viewer's Urgent · verbal approval
// tab, and the tab's count, which the queue badge's verbal half counts too.
func lfVerbalTab(t *testing.T, s *Store, viewer User, id int64) (listed bool, count int) {
	t.Helper()
	set, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{ViewerID: viewer.ID, Scope: ScopeAll, Status: "verbal"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range set.Unavailable {
		listed = listed || r.ID == id
	}
	for _, r := range set.Available {
		listed = listed || r.ID == id
	}
	return listed, set.Counts.Verbal
}

// lfVerbalBadge is the viewer's Accounts queue badge with the verbal tab in it.
func lfVerbalBadge(t *testing.T, s *Store, viewer User) int {
	t.Helper()
	n, err := s.AccountsQueueBadge(t.Context(), viewer.ID, ScopeAll, true)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func lfVerbalSetting(t *testing.T, s *Store, key, value string) {
	t.Helper()
	if _, err := s.DB().Exec(`INSERT INTO app_settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
		t.Fatal(err)
	}
}

// lfVerbalPaidAndReversed is an urgent request Accounts took on the
// requester's verbal approval, paid in full and then reversed.
func lfVerbalPaidAndReversed(t *testing.T, s *Store, p verbalParty, seq int) int64 {
	t.Helper()
	id := verbalGiverPaidOut(t, s, p, seq)
	payID, err := s.RecordPaymentForRequest(t.Context(), p.accountant, id, advPay(localDay(0), 500000), "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(t.Context(), reverseReverser(t, s), payID, "wrong account"); err != nil {
		t.Fatal(err)
	}
	return id
}

// b-L01: a reversed pay-out on an unrecorded verbal approval is not an
// ordinary approval. It is back in Urgent · verbal approval with its verbal
// approval, and paying it again needs the check again.
func TestLFVerbalReversalReturnsToTheVerbalTab(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := lfVerbalPaidAndReversed(t, s, p, 1)

	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "pending" || !r.Urgent || r.VerbalOn == "" || r.PaidOnVerbal || r.VerbalCheckedBy != nil || r.ApprovedBy != nil || r.ProcessingBy != nil {
		t.Fatalf("after the reversal: status %s urgent %v verbal %q paid_on_verbal %v checked %v approved_by %v holder %v",
			r.Status, r.Urgent, r.VerbalOn, r.PaidOnVerbal, r.VerbalCheckedBy, r.ApprovedBy, r.ProcessingBy)
	}
	if r.ApprovalToRecord() {
		t.Fatal("the approver is still asked to record an approval nothing is paid on")
	}
	if listed, n := lfVerbalTab(t, s, p.other, id); !listed || n != 1 {
		t.Fatalf("Urgent · verbal tab: listed %v count %d; want it listed once", listed, n)
	}
	if n := lfVerbalBadge(t, s, p.other); n != 1 {
		t.Fatalf("queue badge = %d, want 1 (the verbal tab)", n)
	}
	if !strings.Contains(lastAuditSummary(t, s, id, "reverse"), "checked again") {
		t.Fatalf("reverse history = %q", lastAuditSummary(t, s, id, "reverse"))
	}
	if err := s.PayOnVerbalApproval(ctx, p.other, id, false, nil, r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrValidation) {
		t.Fatalf("paying again without the check = %v, want ErrValidation", err)
	}
	if err := s.PayOnVerbalApproval(ctx, p.other, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("paying again with the check: %v", err)
	}
}

// b-L02 (1): a release after a reversal goes back to awaiting approval: a
// reversed payment does not count.
func TestLFVerbalReleaseAfterReversalGoesBackToPending(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := lfVerbalPaidAndReversed(t, s, p, 1)
	if err := s.PayOnVerbalApproval(ctx, p.other, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	back, err := s.ReleaseRequest(ctx, p.other, id, "not today", true, false)
	if err != nil || !back {
		t.Fatalf("release = %v, %v; want back to awaiting approval", back, err)
	}
	if got := requestStatus(t, s, id); got != "pending" {
		t.Fatalf("status after release = %q, want pending", got)
	}
	if listed, _ := lfVerbalTab(t, s, p.other, id); !listed {
		t.Fatal("the released request is not back in Urgent · verbal approval")
	}
}

// a-L02, b-L02: a dispute sends the request straight back to its approver,
// even with a reversed payment, and nobody may pay it on a verbal approval
// again: not on one Accounts type in, not on one the requester records.
func TestLFVerbalDisputeAfterReversalBarsEveryVerbalPayout(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := lfVerbalPaidAndReversed(t, s, p, 1)
	if err := s.PayOnVerbalApproval(ctx, p.other, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if err := s.DisputeVerbalApproval(ctx, p.manager, id, "I never took that call", true); err != nil {
		t.Fatal(err)
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "pending" || r.ProcessingBy != nil || r.VerbalOn != "" || r.VerbalBarAt == nil || r.VerbalBarNote != "I never took that call" {
		t.Fatalf("after the dispute: status %s holder %v verbal %q bar %v %q", r.Status, r.ProcessingBy, r.VerbalOn, r.VerbalBarAt, r.VerbalBarNote)
	}
	if listed, n := lfVerbalTab(t, s, p.other, id); listed || n != 0 {
		t.Fatalf("Urgent · verbal tab after the dispute: listed %v count %d; want neither", listed, n)
	}
	if n := lfVerbalBadge(t, s, p.other); n != 0 {
		t.Fatalf("queue badge after the dispute = %d, want 0", n)
	}
	if waiting, err := s.RequestsAwaitingApprover(ctx, p.manager.ID); err != nil || waiting.Total != 1 {
		t.Fatalf("the approver's list: %+v, %v; want the request waiting on them", waiting, err)
	}
	// Another accountant types in a fresh verbal approval from the same giver.
	err = s.PayOnVerbalApproval(ctx, p.accountant, id, true, &VerbalApproval{How: "phone", On: localDay(0)}, r2VerbalRevision(t, s, id), true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "disputed a verbal approval on this request") {
		t.Fatalf("a typed-in verbal approval after the dispute = %v, want the dispute refusal", err)
	}
	// The requester records a new one.
	if _, err := s.MarkUrgent(ctx, p.requester, id, "Still urgent", &VerbalApproval{How: "phone", On: localDay(0)}, true); !errors.Is(err, ErrValidation) {
		t.Fatalf("recording a new verbal approval after the dispute = %v, want ErrValidation", err)
	}
	// A return and an edit forget verbal approvals; the bar stays.
	if err := s.ReturnRequest(ctx, p.manager, id, "Attach the quote please"); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Request(ctx, id); r.VerbalBarAt == nil {
		t.Fatal("a return cleared the dispute bar")
	}
}

// b-L02 (2): with money still paid on a disputed verbal approval, Accounts
// review refuses Approve & assign; reversing the payment sends it back to
// the approver without the verbal approval.
func TestLFVerbalDisputedWithAPaymentIsNotApprovedForPayment(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, localDay(0))
	if err := s.DisputeVerbalApproval(ctx, p.manager, id, "Not me", true); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status after a dispute with money paid = %q, want completed (kept)", got)
	}
	// As after a partial reversal that left an earlier installment live.
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='accounts_review', processing_by=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	lfVerbalSetting(t, s, SettingAccountsReview, "1")
	err := s.AccountsApprove(ctx, p.other, id, AccountsDecision{AssigneeID: p.accountant.ID, Revision: r2VerbalRevision(t, s, id)}, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "cannot be approved for payment") {
		t.Fatalf("Approve & assign on a disputed verbal approval = %v, want the refusal", err)
	}
	var payID int64
	if err := s.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, id).Scan(&payID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, reverseReverser(t, s), payID, "approver disputes it"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "pending" || r.VerbalOn != "" || r.PaidOnVerbal || r.VerbalBarAt == nil || r.VerbalPayable() {
		t.Fatalf("after reversing it: status %s verbal %q paid_on_verbal %v bar %v payable %v", r.Status, r.VerbalOn, r.PaidOnVerbal, r.VerbalBarAt, r.VerbalPayable())
	}
	n, err := s.AccountsReviewBadge(ctx, p.other.ID, ScopeAll)
	if err != nil || n != 0 {
		t.Fatalf("Accounts review badge = %d, %v; want 0", n, err)
	}
}

// d-L06 = b-L03: with urgency switched off, an urgent request is an ordinary
// pending request: not in the verbal tab, its count, the queue badge or the
// Accounts Manager's review list, and not payable on a verbal approval. The
// urgent flag is kept, so switching urgency back on restores it.
func TestLFVerbalUrgencyDisabledStopsVerbalPayment(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 500000)
	lfVerbalSetting(t, s, SettingAccountsReview, "1")
	if n, err := s.AccountsReviewBadge(ctx, p.other.ID, ScopeAll); err != nil || n != 1 {
		t.Fatalf("review badge before = %d, %v; want 1", n, err)
	}
	lfVerbalSetting(t, s, SettingAccountsReview, "0")
	lfVerbalSetting(t, s, "urgency_mode", "disabled")

	if listed, n := lfVerbalTab(t, s, p.other, id); listed || n != 0 {
		t.Fatalf("verbal tab with urgency off: listed %v count %d", listed, n)
	}
	if n := lfVerbalBadge(t, s, p.other); n != 0 {
		t.Fatalf("queue badge with urgency off = %d, want 0", n)
	}
	err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "switched off") {
		t.Fatalf("paying with urgency off = %v, want the urgency refusal", err)
	}
	lfVerbalSetting(t, s, SettingAccountsReview, "1")
	if n, err := s.AccountsReviewBadge(ctx, p.other.ID, ScopeAll); err != nil || n != 0 {
		t.Fatalf("review badge with urgency off = %d, %v; want 0", n, err)
	}
	r, err := s.Request(ctx, id)
	if err != nil || !r.Urgent || r.VerbalPayable() {
		t.Fatalf("request with urgency off: urgent %v payable %v, %v; want the flag kept and not payable", r.Urgent, r.VerbalPayable(), err)
	}
	lfVerbalSetting(t, s, "urgency_mode", "reason")
	if listed, n := lfVerbalTab(t, s, p.other, id); !listed || n != 1 {
		t.Fatalf("verbal tab with urgency back on: listed %v count %d", listed, n)
	}
}

// a-L08: a withdrawal forgets the verbal approval with the one helper; the
// history keeps it.
func TestLFVerbalWithdrawForgetsTheVerbalApproval(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 500000)
	if err := s.WithdrawRequest(ctx, p.requester, id); err != nil {
		t.Fatal(err)
	}
	if left := r2VerbalLeftovers(t, s, id); len(left) != 0 {
		t.Fatalf("a withdrawn request kept %v", left)
	}
	var before string
	if err := s.DB().QueryRow(`SELECT before_json FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='withdraw'`, id).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(before, `"VerbalHow":"phone"`) {
		t.Fatalf("the withdrawal's history lost the verbal approval: %s", before)
	}
}

// v66 bars a request whose dispute an earlier release forgot, from its
// history row.
func TestLFVerbalMigrationBarsAForgottenDispute(t *testing.T) {
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 500000)
	if _, err := s.DB().Exec(`INSERT INTO audit_log(actor_id,actor_name,action,entity_type,entity_id,summary,after_json)
		VALUES(?,?,'dispute_verbal','payment_request',?,'disputed','{"VerbalDisputeNote":"never called"}')`, p.manager.ID, p.manager.Name, id); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upVerbalBar(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	r, err := s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if r.VerbalBarAt == nil || r.VerbalBarNote != "never called" || r.VerbalBarByName != p.manager.Name || r.VerbalPayable() {
		t.Fatalf("after v66: bar %v %q by %q payable %v", r.VerbalBarAt, r.VerbalBarNote, r.VerbalBarByName, r.VerbalPayable())
	}
	if listed, _ := lfVerbalTab(t, s, p.other, id); listed {
		t.Fatal("a barred request is still in the verbal tab")
	}
}
