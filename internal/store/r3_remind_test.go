package store

import (
	"testing"
	"time"
)

// remindDueIDs lists the ids due for kind at at.
func remindDueIDs(t *testing.T, s *Store, kind ReminderKind, at time.Time, th ReminderThresholds) []int64 {
	t.Helper()
	due, err := s.RemindersDue(t.Context(), kind, at, th)
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, r := range due {
		out = append(out, r.ID)
	}
	return out
}

var remindTh = ReminderThresholds{PendingAfterDays: 3, RepeatEveryDays: 1, StaleAfterDays: 1}

// JOB-01: an edit restarts the wait. The request was submitted ten days ago
// and reminded an hour ago; after the edit nothing is due until the full
// first wait has passed again, and then it is (positive control).
func TestRemindEditRestartsTheWait(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	in := r2DupinvInvoice(mgr, headID, seedTestVendor(t, s, "Kaveri Logistics"), "ED-1", "")
	id, err := s.CreateRequest(ctx, req, in)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := s.DB().Exec(`UPDATE payment_requests SET submitted_at=?, reminder_last_sent=? WHERE id=?`, now.AddDate(0, 0, -10), now.Add(-time.Hour), id); err != nil {
		t.Fatal(err)
	}
	in.Purpose = "freight, corrected"
	if err := s.UpdateRequest(ctx, req, id, in); err != nil {
		t.Fatal(err)
	}
	if got := remindDueIDs(t, s, ReminderPending, now.Add(time.Hour), remindTh); len(got) != 0 {
		t.Fatalf("due an hour after the edit = %v, want none", got)
	}
	if got := remindDueIDs(t, s, ReminderPending, now.AddDate(0, 0, 2), remindTh); len(got) != 0 {
		t.Fatalf("due two days after the edit = %v, want none", got)
	}
	if got := remindDueIDs(t, s, ReminderPending, now.AddDate(0, 0, 3).Add(time.Minute), remindTh); len(got) != 1 {
		t.Fatalf("due three days after the edit = %v, want [%d]", got, id)
	}
}

// JOB-01: a reassignment restarts the new approver's wait, for a pending
// request and for an approval still to be recorded.
func TestRemindReassignRestartsTheWait(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	admin := p.other
	now := time.Now().UTC()
	pending := insertRequestRow(t, s, requestRow{"number": "PR-2026-000801", "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, p.headID), "head_id": p.headID, "amount": int64(100000), "purpose": "Rent",
		"requester_id": p.requester.ID, "manager_id": p.manager.ID})
	verbal := plantVerbalPaid(t, s, p, 802, "2026-11-18")
	if _, err := s.DB().Exec(`UPDATE payment_requests SET submitted_at=?, approved_at=?, processing_at=?`,
		now.AddDate(0, 0, -10), now.AddDate(0, 0, -10), now.AddDate(0, 0, -10)); err != nil {
		t.Fatal(err)
	}
	// Positive control: both are due before the handover.
	if got := remindDueIDs(t, s, ReminderPending, now, remindTh); len(got) != 1 || got[0] != pending {
		t.Fatalf("pending due before the handover = %v, want [%d]", got, pending)
	}
	if got := remindDueIDs(t, s, ReminderApprovalToRecord, now, remindTh); len(got) != 1 || got[0] != verbal {
		t.Fatalf("approval to record due before the handover = %v, want [%d]", got, verbal)
	}
	// Only once the giver has left may the approval to record move (decision 7).
	verbalGiverSetActive(t, s, p.manager.ID, false)
	newMgr := seedUser(t, s, "nisha@example.com", "Nisha Approver", "admin")
	for _, id := range []int64{pending, verbal} {
		if err := s.ReassignRequest(ctx, admin, id, newMgr.ID, "Manav is on leave this week", true); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []ReminderKind{ReminderPending, ReminderApprovalToRecord} {
		if got := remindDueIDs(t, s, kind, now.Add(time.Hour), remindTh); len(got) != 0 {
			t.Fatalf("kind %d due an hour after the handover = %v, want none", kind, got)
		}
		if got := remindDueIDs(t, s, kind, now.AddDate(0, 0, 3).Add(time.Minute), remindTh); len(got) != 1 {
			t.Fatalf("kind %d due three days after the handover = %v, want one", kind, got)
		}
	}
}

// JOB-01: a send-back from Accounts review puts the request back with its
// approver, and their wait starts from the send-back.
func TestRemindSendBackRestartsTheWait(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, nil)
	now := time.Now().UTC()
	if _, err := f.s.DB().Exec(`UPDATE payment_requests SET submitted_at=? WHERE id=?`, now.AddDate(0, 0, -10), id); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AccountsSendBack(t.Context(), f.am, id, "Invoice is for Block D, not C", f.revision(t, id), 0, true); err != nil {
		t.Fatal(err)
	}
	if got := remindDueIDs(t, f.s, ReminderPending, now.Add(time.Hour), remindTh); len(got) != 0 {
		t.Fatalf("due an hour after the send-back = %v, want none", got)
	}
	if got := remindDueIDs(t, f.s, ReminderPending, now.AddDate(0, 0, 3).Add(time.Minute), remindTh); len(got) != 1 {
		t.Fatalf("due three days after the send-back = %v, want [%d]", got, id)
	}
}

// JOB-09: the hourly pass that lands a hair before the 24-hour mark still
// sends the daily repeat; one an hour earlier does not.
func TestRemindRepeatToleratesTickJitter(t *testing.T) {
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	t0 := time.Date(2026, 11, 28, 9, 0, 0, 500_000, time.UTC)
	id := insertRequestRow(t, s, requestRow{"number": "PR-2026-000811", "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, p.headID), "head_id": p.headID, "amount": int64(100000), "purpose": "Rent",
		"requester_id": p.requester.ID, "manager_id": p.manager.ID})
	if _, err := s.DB().Exec(`UPDATE payment_requests SET submitted_at=?, reminder_last_sent=? WHERE id=?`, t0.AddDate(0, 0, -5), t0, id); err != nil {
		t.Fatal(err)
	}
	if got := remindDueIDs(t, s, ReminderPending, t0.Add(23*time.Hour), remindTh); len(got) != 0 {
		t.Fatalf("due 23 h after the last reminder = %v, want none", got)
	}
	if got := remindDueIDs(t, s, ReminderPending, t0.Add(24*time.Hour-200*time.Microsecond), remindTh); len(got) != 1 {
		t.Fatalf("due on the next day's tick, 0.2 ms short of 24 h = %v, want [%d]", got, id)
	}
}

// JOB-06: the queue's stale count, the assignee picker's and the reminder
// follow reminder_stale_days.
func TestRemindStaleFollowsTheSetting(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	now := time.Now().UTC()
	id := insertRequestRow(t, s, requestRow{"number": "PR-2026-000821", "status": "processing", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, p.headID), "head_id": p.headID, "amount": int64(100000), "purpose": "Rent",
		"requester_id": p.requester.ID, "manager_id": p.manager.ID, "approved_amount": int64(100000), "approved_by": p.manager.ID,
		"processing_by": p.accountant.ID})
	reservedAgo := func(d time.Duration) {
		t.Helper()
		if _, err := s.DB().Exec(`UPDATE payment_requests SET processing_at=?, approved_at=? WHERE id=?`, now.Add(-d).Format("2006-01-02 15:04:05"), now.Add(-d), id); err != nil {
			t.Fatal(err)
		}
	}
	counts := func() (queue, picker, reminders int) {
		t.Helper()
		th, err := s.ReminderThresholds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		set, err := s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeAll, ViewerID: p.accountant.ID, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		cands, err := s.AssigneeCandidates(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cands {
			picker += c.Stale
		}
		return set.Counts.StaleReservations, picker, len(remindDueIDs(t, s, ReminderStaleReservation, now, th))
	}
	// Default (one day): 26 hours is stale everywhere.
	reservedAgo(26 * time.Hour)
	if q, pk, r := counts(); q != 1 || pk != 1 || r != 1 {
		t.Fatalf("default, 26 h: queue=%d picker=%d reminders=%d, want 1 1 1", q, pk, r)
	}
	if err := s.SetAppSetting(ctx, p.other, "reminder_stale_days", "3"); err != nil {
		t.Fatal(err)
	}
	reservedAgo(48 * time.Hour)
	if q, pk, r := counts(); q != 0 || pk != 0 || r != 0 {
		t.Fatalf("3 days, reserved 2 days ago: queue=%d picker=%d reminders=%d, want 0 0 0", q, pk, r)
	}
	reservedAgo(72*time.Hour + time.Minute)
	if q, pk, r := counts(); q != 1 || pk != 1 || r != 1 {
		t.Fatalf("3 days, reserved 3 days ago: queue=%d picker=%d reminders=%d, want 1 1 1", q, pk, r)
	}
	th, err := s.ReminderThresholds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	at := now.Add(-72*time.Hour - time.Minute)
	if !th.ReservationStale(&at, now) || th.ReservationStale(&now, now) || th.ReservationStale(nil, now) {
		t.Fatal("ReservationStale disagrees with the queue")
	}
}

// JOB-07: a request paid on a verbal approval is reminded with its own
// kind, not the pending-approval one.
func TestRemindApprovalToRecordIsItsOwnKind(t *testing.T) {
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 831, "2026-11-18")
	now := time.Now().UTC()
	if _, err := s.DB().Exec(`UPDATE payment_requests SET submitted_at=?, approved_at=?`, now.AddDate(0, 0, -6), now.AddDate(0, 0, -5)); err != nil {
		t.Fatal(err)
	}
	if got := remindDueIDs(t, s, ReminderPending, now, remindTh); len(got) != 0 {
		t.Fatalf("pending-approval reminders = %v, want none", got)
	}
	if got := remindDueIDs(t, s, ReminderApprovalToRecord, now, remindTh); len(got) != 1 || got[0] != id {
		t.Fatalf("approval-to-record reminders = %v, want [%d]", got, id)
	}
}

// JOB-07: v40 adds the record-approval reminder rule with the pending
// reminder's delivery settings, and leaves an admin's edit alone on a re-run.
func TestRemindMigrationSeedsTheRecordRule(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	rule, err := s.NotificationSetting(ctx, "reminder_approval_to_record")
	if err != nil {
		t.Fatal(err)
	}
	if !rule.IncludeManager || rule.EmailEnabled {
		t.Fatalf("fresh rule = %+v, want the approver, in-app only", rule)
	}
	if _, err := s.DB().Exec(`DELETE FROM notification_settings WHERE event='reminder_approval_to_record';
		UPDATE notification_settings SET email_enabled=1, cc_recipients='ops@example.com' WHERE event='reminder_pending';
		PRAGMA user_version = 39`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}
	rule, err = s.NotificationSetting(ctx, "reminder_approval_to_record")
	if err != nil {
		t.Fatal(err)
	}
	if !rule.EmailEnabled || rule.CcRecipients != "ops@example.com" || !rule.IncludeManager {
		t.Fatalf("migrated rule = %+v, want the pending reminder's email and Cc", rule)
	}
	if _, err := s.DB().Exec(`UPDATE notification_settings SET subject_template='Mine' WHERE event='reminder_approval_to_record'; PRAGMA user_version = 39`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}
	if rule, err = s.NotificationSetting(ctx, "reminder_approval_to_record"); err != nil || rule.SubjectTemplate != "Mine" {
		t.Fatalf("re-run: %+v, %v; want the admin's subject kept", rule, err)
	}
}

// JOB-01, review finding 1: v40 back-fills the wait start of a pending
// request edited before the upgrade, so it is not due straight after it. A
// request never edited is still due (control).
func TestRemindMigrationBackfillsTheWaitStart(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Kaveri Logistics")
	edited, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "BF-1", ""))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "BF-2", ""))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	// The state an older build left: an edit an hour ago cleared the stamp
	// and wrote its audit row, and there was no wait-start column to set.
	if _, err := s.DB().Exec(`UPDATE payment_requests SET submitted_at=?, reminder_last_sent=NULL, reminder_wait_from=NULL WHERE id IN (?,?)`,
		now.AddDate(0, 0, -10).Format("2006-01-02 15:04:05"), edited, plain); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO audit_log(actor_name,action,entity_type,entity_id,summary,created_at) VALUES('Rhea','update','payment_request',?,'edited',?)`,
		edited, now.Add(-time.Hour).Format("2006-01-02 15:04:05")); err != nil {
		t.Fatal(err)
	}
	for run := 0; run < 2; run++ { // a re-run changes nothing
		if _, err := s.DB().Exec(`PRAGMA user_version = 39`); err != nil {
			t.Fatal(err)
		}
		if err := migrate(s.DB()); err != nil {
			t.Fatal(err)
		}
		if got := remindDueIDs(t, s, ReminderPending, now, remindTh); len(got) != 1 || got[0] != plain {
			t.Fatalf("run %d: due after the upgrade = %v, want only the unedited %d", run, got, plain)
		}
	}
}
