package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// verbalParty is the cast of a request paid on a verbal approval.
type verbalParty struct {
	requester, manager, accountant, other User
	headID                                int64
}

func seedVerbalParty(t *testing.T, s *Store) verbalParty {
	t.Helper()
	requester, manager, headID := seedRequestActors(t, s)
	return verbalParty{
		requester:  requester,
		manager:    manager,
		accountant: seedUser(t, s, "acc@example.com", "Priya Accounts", "admin"),
		other:      seedUser(t, s, "other@example.com", "Omar Other", "admin"),
		headID:     headID,
	}
}

// plantVerbalPaid writes the state Pay on verbal approval leaves behind
// (W1-B builds that path): an urgent request taken to processing with the
// stand-in approval and paid_on_verbal=1. A non-empty paidOn also records a
// payment on that day and completes the request.
func plantVerbalPaid(t *testing.T, s *Store, p verbalParty, seq int, paidOn string) int64 {
	t.Helper()
	status := "processing"
	if paidOn != "" {
		status = "completed"
	}
	id := insertRequestRow(t, s, requestRow{
		"number": fmt.Sprintf("PR-2026-%06d", seq), "status": status, "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, p.headID), "head_id": p.headID, "amount": int64(18500000),
		"purpose": "Generator repair", "vendor_payee": "Shakti Power Systems",
		"requester_id": p.requester.ID, "manager_id": p.manager.ID, "urgent": 1, "urgency_reason": "Site stopped",
		"approved_amount": int64(18500000), "approved_by": p.manager.ID, "approved_at": sqlNow,
		"processing_by": p.accountant.ID, "processing_at": sqlNow, "submitted_at": sqlNow,
		"verbal_how": "phone", "verbal_on": "2026-11-18", "verbal_note": "Approved on call",
		"verbal_recorded_by": p.requester.ID, "verbal_checked_by": p.accountant.ID, "paid_on_verbal": 1,
	})
	if paidOn != "" {
		if _, err := s.DB().ExecContext(t.Context(), `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'settled')`,
			p.headID, paidOn, int64(18500000), "Shakti Power Systems", p.accountant.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func lastAudit(t *testing.T, s *Store, id int64) (action, summary string) {
	t.Helper()
	if err := s.DB().QueryRowContext(t.Context(), `SELECT action,summary FROM audit_log WHERE entity_type='payment_request' AND entity_id=? ORDER BY id DESC LIMIT 1`, id).Scan(&action, &summary); err != nil {
		t.Fatalf("audit row: %v", err)
	}
	return action, summary
}

func TestRecordApprovalRefusals(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, "2026-11-18")

	// Somebody other than the request's approver.
	for _, actor := range []User{p.other, p.accountant, p.requester} {
		if err := s.RecordApproval(ctx, actor, id, "", r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrForbidden) {
			t.Fatalf("RecordApproval as %s = %v, want ErrForbidden", actor.Name, err)
		}
	}

	// The requester can never record their own approval, even if a row
	// names them as its approver.
	self := plantVerbalPaid(t, s, p, 2, "")
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET manager_id=? WHERE id=?`, p.requester.ID, self); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordApproval(ctx, p.requester, self, "", r2VerbalRevision(t, s, self), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("RecordApproval by requester-approver = %v, want ErrForbidden", err)
	}

	// Nothing to record: an ordinary approved request.
	plain := seedApprovedRequest(t, s, 3, p.requester.ID, p.manager.ID, p.headID, 1000, 1000)
	if err := s.RecordApproval(ctx, p.manager, plain, "", r2VerbalRevision(t, s, plain), true); !errors.Is(err, ErrValidation) ||
		!strings.Contains(err.Error(), "no verbal approval waiting to be recorded") {
		t.Fatalf("RecordApproval on an ordinary request = %v, want the nothing-to-record refusal", err)
	}

	// A cancelled request.
	cancelled := plantVerbalPaid(t, s, p, 4, "")
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='cancelled' WHERE id=?`, cancelled); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordApproval(ctx, p.manager, cancelled, "", r2VerbalRevision(t, s, cancelled), true); !errors.Is(err, ErrValidation) {
		t.Fatalf("RecordApproval on a cancelled request = %v, want ErrValidation", err)
	}

	// Already recorded: the second attempt is refused.
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("first RecordApproval: %v", err)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrValidation) {
		t.Fatalf("second RecordApproval = %v, want ErrValidation", err)
	}

	if err := s.RecordApproval(ctx, p.manager, 99999, "", r2VerbalRevision(t, s, 99999), true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RecordApproval on a missing request = %v, want ErrNotFound", err)
	}
}

func TestRecordApprovalStampsTheApprovalAndAudits(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	paidOn := time.Now().In(time.Local).AddDate(0, 0, -3).Format(time.DateOnly)
	id := plantVerbalPaid(t, s, p, 1, paidOn)
	// Someone else stood in as approver; recording replaces them.
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET approved_by=? WHERE id=?`, p.accountant.ID, id); err != nil {
		t.Fatal(err)
	}

	if err := s.RecordApproval(ctx, p.manager, id, " Confirmed. ", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("RecordApproval: %v", err)
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.ApprovalRecordedAt == nil || r.ApprovalToRecord() {
		t.Fatalf("approval_recorded_at = %v, want set", r.ApprovalRecordedAt)
	}
	if r.ApprovedBy == nil || *r.ApprovedBy != p.manager.ID {
		t.Fatalf("approved_by = %v, want the approver %d", r.ApprovedBy, p.manager.ID)
	}
	if r.Status != "completed" || !r.PaidOnVerbal {
		t.Fatalf("status %q paid_on_verbal %v changed; want completed and still flagged", r.Status, r.PaidOnVerbal)
	}
	action, summary := lastAudit(t, s, id)
	want := "Manav Manager recorded their approval for ₹1,85,000.00. Recorded 3 days after payment; verbal approval given 18 Nov 2026. Note: “Confirmed.”"
	if action != "record_approval" || summary != want {
		t.Fatalf("audit = %q %q\nwant record_approval %q", action, summary, want)
	}

	// Before any payment the summary says so.
	early := plantVerbalPaid(t, s, p, 2, "")
	if err := s.RecordApproval(ctx, p.manager, early, "", r2VerbalRevision(t, s, early), true); err != nil {
		t.Fatalf("RecordApproval before payment: %v", err)
	}
	if _, summary := lastAudit(t, s, early); summary != "Manav Manager recorded their approval for ₹1,85,000.00. Recorded before payment; verbal approval given 18 Nov 2026." {
		t.Fatalf("summary before payment = %q", summary)
	}
}

// The gap counts local calendar days: just after midnight IST on 21 Nov the
// day is already the 21st, although UTC still reads the 20th.
func TestApprovalGapDays(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	cases := []struct {
		name   string
		now    time.Time
		loc    *time.Location
		paidOn string
		want   int
	}{
		{"same day", time.Date(2026, 11, 18, 12, 0, 0, 0, ist), ist, "2026-11-18", 0},
		{"three days", time.Date(2026, 11, 21, 10, 0, 0, 0, ist), ist, "2026-11-18", 3},
		{"just after IST midnight", time.Date(2026, 11, 20, 18, 45, 0, 0, time.UTC), ist, "2026-11-18", 3},
		{"same instant read in UTC", time.Date(2026, 11, 20, 18, 45, 0, 0, time.UTC), time.UTC, "2026-11-18", 2},
		{"just before IST midnight", time.Date(2026, 11, 20, 18, 15, 0, 0, time.UTC), ist, "2026-11-18", 2},
		{"across a month", time.Date(2026, 12, 2, 9, 0, 0, 0, ist), ist, "2026-11-29", 3},
		{"payment dated after today", time.Date(2026, 11, 18, 9, 0, 0, 0, ist), ist, "2026-11-19", 0},
	}
	for _, c := range cases {
		got, err := approvalGapDays(c.now, c.loc, c.paidOn)
		if err != nil || got != c.want {
			t.Errorf("%s: approvalGapDays = %d, %v; want %d", c.name, got, err, c.want)
		}
	}
	if _, err := approvalGapDays(time.Now(), ist, "18 Nov"); err == nil {
		t.Error("approvalGapDays accepted a malformed day")
	}
}

func TestApprovalToRecordIsInNeedsMeUntilRecorded(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, "2026-11-18")
	plantVerbalPaid(t, s, p, 2, "") // a second one, for the approvals list count
	needsMe := RequestListOptions{Scope: ScopeAll, ViewerID: p.manager.ID, Bucket: "needs-me"}
	toApprove := RequestListOptions{Scope: ScopeAll, ViewerID: p.manager.ID, RoutedToViewer: true,
		Statuses: []string{"pending"}, OrApprovalToRecord: true}

	has := func(opts RequestListOptions) bool {
		t.Helper()
		list, err := s.ListRequests(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range list {
			if r.ID == id {
				return true
			}
		}
		return false
	}
	if !has(needsMe) {
		t.Fatal("needs-me does not list the approval to record")
	}
	if !has(toApprove) {
		t.Fatal("the approvals list does not list the approval to record")
	}
	if n, _ := s.CountRequests(ctx, toApprove); n != 2 {
		t.Fatalf("approvals count = %d, want 2", n)
	}
	// Nobody else owes it.
	if list, _ := s.ListRequests(ctx, RequestListOptions{Scope: ScopeAll, ViewerID: p.other.ID, Bucket: "needs-me"}); len(list) != 0 {
		t.Fatalf("needs-me for another approver = %d rows, want 0", len(list))
	}
	// Without the flag the approvals list is unchanged.
	if has(RequestListOptions{Scope: ScopeAll, ViewerID: p.manager.ID, RoutedToViewer: true, Statuses: []string{"pending"}}) {
		t.Fatal("a pending-only list lists a completed request")
	}

	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if has(needsMe) || has(toApprove) {
		t.Fatal("the recorded approval is still listed as waiting on the approver")
	}
}

func TestPendingReminderCoversApprovalToRecord(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, "2026-11-18")
	held := plantVerbalPaid(t, s, p, 2, "")
	plain := plantVerbalPaid(t, s, p, 3, "")
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	// Submitted long ago but taken for payment four days ago: the wait is
	// measured from then (the stand-in approval's approved_at).
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET submitted_at=?, processing_at=?, approved_at=?`,
		now.AddDate(0, 0, -20), now.AddDate(0, 0, -4), now.AddDate(0, 0, -4)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET on_hold=1, hold_reason='x' WHERE id=?`, held); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET paid_on_verbal=0 WHERE id=?`, plain); err != nil {
		t.Fatal(err)
	}
	ids := func(th ReminderThresholds, at time.Time) []int64 {
		t.Helper()
		due, err := s.RequestsApprovalToRecordReminder(ctx, at, th)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, r := range due {
			out = append(out, r.ID)
		}
		return out
	}
	th := ReminderThresholds{PendingAfterDays: 3, RepeatEveryDays: 2, StaleAfterDays: 1}
	if got := ids(th, now); len(got) != 1 || got[0] != id {
		t.Fatalf("due = %v, want only %d (not the held one, not the ordinary processing one)", got, id)
	}
	// Measured from when Accounts took it, not submitted_at.
	if got := ids(ReminderThresholds{PendingAfterDays: 5, RepeatEveryDays: 2, StaleAfterDays: 1}, now); len(got) != 0 {
		t.Fatalf("due with a 5-day wait = %v, want none", got)
	}
	// The repeat cadence applies.
	if err := s.MarkReminderSent(ctx, id, now, ReminderAudit{Label: "Record-approval reminder"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(th, now.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("due an hour after a reminder = %v, want none", got)
	}
	if got := ids(th, now.AddDate(0, 0, 2)); len(got) != 1 {
		t.Fatalf("due after the repeat wait = %v, want %d", got, id)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if got := ids(th, now.AddDate(0, 0, 4)); len(got) != 0 {
		t.Fatalf("due after recording = %v, want none", got)
	}
}

// Decision 7: an approval to record stays with the person who gave the
// verbal approval while they are active; once they have left an
// administrator may hand it on, and the new approver records it in their place.
func TestReassignAnApprovalToRecordOnlyOnceTheGiverHasLeft(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, "2026-11-18")
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if ReassignableRequest(r) {
		t.Fatal("ReassignableRequest = true for an approval to record whose giver is active")
	}
	if err := s.ReassignRequest(ctx, p.accountant, id, p.other.ID, "Manav is away", true); !errors.Is(err, ErrValidation) ||
		!strings.Contains(err.Error(), "Manav Manager gave the verbal approval this request was paid on, so only Manav Manager can record it") {
		t.Fatalf("reassigning while the giver is active = %v, want the giver-only refusal", err)
	}
	verbalGiverSetActive(t, s, p.manager.ID, false)
	if r, _ = s.Request(ctx, id); !ReassignableRequest(r) {
		t.Fatal("ReassignableRequest = false once the giver has left")
	}
	plain := seedApprovedRequest(t, s, 2, p.requester.ID, p.manager.ID, p.headID, 1000, 1000)
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='processing' WHERE id=?`, plain); err != nil {
		t.Fatal(err)
	}
	if pr, _ := s.Request(ctx, plain); ReassignableRequest(pr) {
		t.Fatal("ReassignableRequest = true for an ordinary processing request")
	}
	if err := s.ReassignRequest(ctx, p.accountant, plain, p.other.ID, "away", true); !errors.Is(err, ErrValidation) {
		t.Fatalf("reassigning an ordinary processing request = %v, want ErrValidation", err)
	}

	if err := s.ReassignRequest(ctx, p.accountant, id, p.other.ID, "Manav has left", true); err != nil {
		t.Fatalf("ReassignRequest: %v", err)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("the old approver recording = %v, want ErrForbidden", err)
	}
	if err := s.RecordApproval(ctx, p.other, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("the new approver recording: %v", err)
	}
	after, _ := s.Request(ctx, id)
	if after.ApprovedBy == nil || *after.ApprovedBy != p.other.ID {
		t.Fatalf("approved_by = %v, want the new approver", after.ApprovedBy)
	}
	// Once recorded it is no longer reassignable.
	if ReassignableRequest(after) {
		t.Fatal("ReassignableRequest = true after recording")
	}
}

func TestApprovalToRecordNotificationIsAMention(t *testing.T) {
	if got := notificationKind("approval_to_record"); got != "mention" {
		t.Fatalf("approval_to_record kind = %q, want mention", got)
	}
}

func TestFirstPaidOnIgnoresVoidedPayments(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	paid := plantVerbalPaid(t, s, p, 1, "2026-11-20")
	unpaid := plantVerbalPaid(t, s, p, 2, "")
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO payments(head_id,paid_on,amount,entered_by,request_id,settlement,voided_at,voided_by,void_reason) VALUES(?,?,?,?,?,'settled',CURRENT_TIMESTAMP,?,'typo')`,
		p.headID, "2026-11-10", 100, p.accountant.ID, paid, p.accountant.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.FirstPaidOn(ctx, []int64{paid, unpaid})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[paid] != "2026-11-20" {
		t.Fatalf("FirstPaidOn = %v, want only %d → 2026-11-20", got, paid)
	}
}
