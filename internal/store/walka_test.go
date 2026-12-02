package store

// Walk fixes F7, F1, F8 and F2 (final walk, 2026-12-02) in the store.

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// walkAStop makes u unable to approve: how "role" swaps their roles for
// Requester, "deactivated" deactivates them.
func walkAStop(t *testing.T, s *Store, u User, how string) {
	t.Helper()
	stmts := []string{`UPDATE users SET active=0 WHERE id=?`}
	if how == "role" {
		stmts = []string{`DELETE FROM user_roles WHERE user_id=?`,
			`INSERT INTO user_roles(user_id, role_id) SELECT ?, id FROM roles WHERE name='Requester'`}
	}
	for _, q := range stmts {
		if _, err := s.DB().Exec(q, u.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// F7: an urgent request whose verbal approval came from an approver who can
// no longer approve is not payable on it, in Go and in SQL alike: not in the
// verbal tab, its count or the queue badge; pay-verbal, the AM's pay-out and
// recording another verbal approval refuse with the one sentence.
func TestWalkAVerbalFromApproverWhoCannotActIsNotPayable(t *testing.T) {
	for _, how := range []string{"role", "deactivated"} {
		t.Run(how, func(t *testing.T) {
			ctx := t.Context()
			s := newTestStore(t)
			p := seedVerbalParty(t, s)
			id := advVerbalReady(t, s, p, 1, 500000)
			other := advVerbalReady(t, s, p, 2, 300000)
			if listed, _ := lfVerbalTab(t, s, p.accountant, id); !listed {
				t.Fatal("control: the request is not in the verbal tab before the change")
			}
			before := lfVerbalBadge(t, s, p.accountant)

			walkAStop(t, s, p.manager, how)

			r, err := s.Request(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if r.VerbalPayable() || !r.Stranded() {
				t.Fatalf("VerbalPayable %v, Stranded %v; want false, true", r.VerbalPayable(), r.Stranded())
			}
			want := MsgVerbalApproverCannotAct(p.manager.Name)
			if r.VerbalPayBlock() != want {
				t.Fatalf("VerbalPayBlock = %q", r.VerbalPayBlock())
			}
			if listed, n := lfVerbalTab(t, s, p.accountant, id); listed || n != 0 {
				t.Fatalf("verbal tab: listed %v, count %d; want neither", listed, n)
			}
			if after := lfVerbalBadge(t, s, p.accountant); after != before-2 {
				t.Fatalf("queue badge %d → %d; want both requests gone", before, after)
			}
			err = s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true)
			if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "can no longer approve requests") {
				t.Fatalf("pay-verbal = %v, want the sentence", err)
			}
			err = s.PayOnVerbalAndAssign(ctx, p.accountant, other, true, nil, AccountsDecision{AssigneeID: p.other.ID, Revision: r2VerbalRevision(t, s, other)}, true)
			if err == nil {
				t.Fatal("the AM pay-out on a stopped approver's verbal approval was accepted")
			}
			_, err = s.MarkUrgent(ctx, p.requester, id, "Still urgent", &VerbalApproval{How: "phone", On: localDay(0)}, true)
			if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "can no longer approve requests") {
				t.Fatalf("recording a verbal approval = %v, want the sentence", err)
			}
			if r, _ := s.Request(ctx, id); r.Status != "pending" || r.ProcessingBy != nil {
				t.Fatalf("after the refusals: status %s holder %v", r.Status, r.ProcessingBy)
			}
		})
	}
}

// F8: "record your approval" and "asked to cancel" are retired once the
// step is done, and request_verbal_approval stays ResolveVerbalNotices' own.
func TestWalkARetiresRecordApprovalAndCancellationAsks(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	retire := func(id int64) {
		t.Helper()
		if err := s.RetireNotices(ctx, id, false, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	const at = "2026-01-01 09:00:00"

	// Recorded in the app.
	id := verbalGiverPaidOut(t, s, p, 1)
	rec := noticesAdd(t, s, p.manager.ID, id, "approval_to_record", at)
	remind := noticesAdd(t, s, p.other.ID, id, "reminder_approval_to_record", at)
	canPay := noticesAdd(t, s, p.accountant.ID, id, "request_verbal_approval", at)
	retire(id)
	if noticesRetired(t, s, rec) || noticesRetired(t, s, remind) {
		t.Fatal("a live record-your-approval notice was retired")
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	retire(id)
	if !noticesRetired(t, s, rec) || !noticesRetired(t, s, remind) {
		t.Fatal("record-your-approval notices still live after recording")
	}
	// "Accounts may pay it now" ends once it is paid (r2a-L10c), but stays
	// unresolved: the lapse follow-up keys on resolved_at.
	if !noticesRetired(t, s, canPay) {
		t.Fatal("request_verbal_approval is still live on a request already paid on it")
	}
	var resolved bool
	if err := s.db.QueryRowContext(ctx, `SELECT resolved_at IS NOT NULL FROM notifications WHERE id=?`, canPay).Scan(&resolved); err != nil {
		t.Fatal(err)
	}
	if resolved {
		t.Fatal("RetireNotices resolved request_verbal_approval, which only ResolveVerbalNotices may")
	}

	// Disputed: back to pending.
	id = verbalGiverPaidOut(t, s, p, 2)
	rec = noticesAdd(t, s, p.manager.ID, id, "approval_to_record", at)
	if err := s.DisputeVerbalApproval(ctx, p.manager, id, "not me", true); err != nil {
		t.Fatal(err)
	}
	retire(id)
	if !noticesRetired(t, s, rec) {
		t.Fatal("record-your-approval still live after the dispute")
	}

	// Asked to cancel, then declined.
	id = seedApprovedRequest(t, s, 3, p.requester.ID, p.manager.ID, p.headID, 100000, 100000)
	ask := noticesAdd(t, s, p.manager.ID, id, "request_cancellation_requested", at)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET pre_cancel_status=status, status='cancellation_requested' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	retire(id)
	if noticesRetired(t, s, ask) {
		t.Fatal("a live cancellation ask was retired")
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status=pre_cancel_status WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	retire(id)
	if !noticesRetired(t, s, ask) {
		t.Fatal("the cancellation ask is still live after the decision")
	}
}

// F1: the dispute notice's outcome follows the request's state.
func TestWalkADisputeOutcome(t *testing.T) {
	if got := DisputeOutcome("pending", "Meena", 0); !strings.Contains(got, "Nothing was paid on it") || !strings.Contains(got, "back with Meena") {
		t.Errorf("pending: %q", got)
	}
	if got := DisputeOutcome("processing", "Meena", 900000); !strings.HasPrefix(got, "₹9,000.00 is paid on it. Check what was paid") {
		t.Errorf("paid: %q", got)
	}
	if got := DisputeOutcome("cancellation_requested", "Meena", 0); strings.Contains(got, "Check what was paid") {
		t.Errorf("frozen, nothing paid: %q", got)
	}
}

// F1: v72 rewrites the dispute notice only while it still reads as v59
// seeded it, and running it again changes nothing.
func TestWalkAV72RewritesOnlyTheSeededDisputeNotice(t *testing.T) {
	s := newTestStore(t)
	read := func() (string, string) {
		t.Helper()
		var subj, body string
		if err := s.DB().QueryRow(`SELECT subject_template, body_template FROM notification_settings WHERE event='verbal_approval_disputed'`).Scan(&subj, &body); err != nil {
			t.Fatal(err)
		}
		return subj, body
	}
	if subj, body := read(); subj != v72DisputeSubject || body != v72DisputeBody {
		t.Fatalf("fresh database: %q / %q", subj, body)
	}
	run := func() {
		t.Helper()
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upDisputeWording(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	set := func(subj, body string) {
		t.Helper()
		if _, err := s.DB().Exec(`UPDATE notification_settings SET subject_template=?, body_template=? WHERE event='verbal_approval_disputed'`, subj, body); err != nil {
			t.Fatal(err)
		}
	}
	set(v72OldDisputeTemplate.Subject, v72OldDisputeTemplate.Body)
	run()
	run()
	if subj, body := read(); subj != v72DisputeSubject || body != v72DisputeBody {
		t.Fatalf("old default not rewritten: %q / %q", subj, body)
	}
	set("Admin's own", "Their words")
	run()
	if subj, body := read(); subj != "Admin's own" || body != "Their words" {
		t.Fatalf("an edited rule was rewritten: %q / %q", subj, body)
	}
}
