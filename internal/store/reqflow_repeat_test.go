package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// V-req-07: Back then Submit posts the same request with a new one-time key.
// The second one is refused as a recent repeat, naming the first, until the
// requester confirms a separate request.
func TestReqflowRecentRepeatIsRefusedUntilConfirmed(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	requester, manager, head := seedRequestActors(t, s)
	in := RequestInput{Treatment: "budget", Type: "reimbursement", ShortTitle: "Taxi",
		ProjectID: projectOfHead(t, s, head), HeadID: head, Amount: 348000, Purpose: "Airport taxi",
		ExpenseDate: time.Now().AddDate(0, 0, -1).Format(time.DateOnly), ManagerID: manager.ID, SubmissionKey: "reqflow-key-1-aaaaaaaaaaaaaaaa"}
	first, err := s.CreateRequest(ctx, requester, in)
	if err != nil {
		t.Fatal(err)
	}
	again := in
	again.SubmissionKey = "reqflow-key-2-aaaaaaaaaaaaaaaa"
	again.ShortTitle = " taxi "
	_, err = s.CreateRequest(ctx, requester, again)
	var repeat *RecentRepeatError
	if !errors.As(err, &repeat) || repeat.ID != first || !errors.Is(err, ErrValidation) {
		t.Fatalf("second submit: err = %v, want a RecentRepeatError naming %d", err, first)
	}
	if !strings.Contains(err.Error(), repeat.Number) {
		t.Fatalf("the refusal %q does not name %s", err, repeat.Number)
	}
	// A different amount is a different request.
	other := again
	other.Amount = 348100
	other.SubmissionKey = "reqflow-key-3-aaaaaaaaaaaaaaaa"
	if _, err := s.CreateRequest(ctx, requester, other); err != nil {
		t.Fatalf("a different amount: %v", err)
	}
	// The requester confirms a deliberate second one.
	again.RepeatConfirmed = true
	if _, err := s.CreateRequest(ctx, requester, again); err != nil {
		t.Fatalf("confirmed repeat: %v", err)
	}
	// A withdrawn request does not count, and one older than the window does not.
	if err := s.WithdrawRequest(ctx, requester, first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET created_at=datetime('now','-11 minutes') WHERE id<>?`, first); err != nil {
		t.Fatal(err)
	}
	fresh := in
	fresh.SubmissionKey = "reqflow-key-4-aaaaaaaaaaaaaaaa"
	if _, err := s.CreateRequest(ctx, requester, fresh); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

// The repeat check reads through the requester's created_at index.
func TestReqflowRecentRepeatUsesTheRequesterIndex(t *testing.T) {
	s := newTestStore(t)
	plan := ledgerperfPlan(t, s, recentRepeatSQL, 1, "2026-01-01 00:00:00", "reimbursement", 100, nil, nil, "x")
	if !strings.Contains(plan, "idx_requests_requester") {
		t.Fatalf("plan = %s", plan)
	}
}

// V-req-11: verbal work is counted for exactly one group. With Accounts
// review on, the Accounts Manager's list holds it; with it off, Accounts'
// verbal tab does, and the Accounts Manager's list leaves it out.
func TestReqflowVerbalWorkCountsForOneGroup(t *testing.T) {
	f := newReviewFixture(t)
	ctx := t.Context()
	id := insertRequestRow(t, f.s, requestRow{
		"number": "PR-2026-000901", "status": "pending", "treatment": "budget", "type": "reimbursement",
		"project_id": projectOfHead(t, f.s, f.headID), "head_id": f.headID, "amount": 900000,
		"purpose": "Crane", "vendor_payee": "Sneha", "requester_id": f.requester.ID, "manager_id": f.manager.ID,
		"urgent": 1, "urgency_reason": "Crane down", "verbal_how": "phone", "verbal_on": time.Now().Format(time.DateOnly),
	})
	for _, on := range []bool{true, false} {
		f.enable(t, on)
		review, err := f.s.AccountsReviewBadge(ctx, f.am.ID, ScopeAll)
		if err != nil {
			t.Fatal(err)
		}
		list, err := f.s.AccountsReviewList(ctx, AccountsReviewOptions{ViewerID: f.am.ID, Scope: ScopeAll, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		queue, err := f.s.AccountsQueueBadge(ctx, f.acc1.ID, ScopeAll, MayPayVerbal(reqflowPerms(t, f.s, f.acc1.ID), on))
		if err != nil {
			t.Fatal(err)
		}
		wantReview, wantQueue := 1, 0
		if !on {
			wantReview, wantQueue = 0, 1
		}
		if review != wantReview || list.Total != wantReview || queue != wantQueue {
			t.Fatalf("review on=%v: AM badge %d list %d, Accounts badge %d; want %d, %d, %d (request %d)",
				on, review, list.Total, queue, wantReview, wantReview, wantQueue, id)
		}
	}
}

// V-req-10, decision 13, V-req-17, V-adm-21: v62 seeds three rules after
// v54's and adds the Accounts group to an unedited request_cancelled rule,
// leaving an edited one alone.
func TestReqflowMigrationV62(t *testing.T) {
	s := newTestStore(t)
	// A database v11 seeded before v62: the rule as it was then.
	if _, err := s.DB().Exec(`UPDATE notification_settings SET include_accounts=0, audience='Requester' WHERE event='request_cancelled'`); err != nil {
		t.Fatal(err)
	}
	reqflowApplyV62(t, s)
	var acct int
	var audience string
	if err := s.DB().QueryRow(`SELECT include_accounts, audience FROM notification_settings WHERE event='request_cancelled'`).Scan(&acct, &audience); err != nil {
		t.Fatal(err)
	}
	if acct != 1 || audience != "Requester + Accounts group" {
		t.Fatalf("request_cancelled accounts=%d audience=%q", acct, audience)
	}
	for i, ev := range []string{"request_comment", "approval_moved_away", "approval_reassigned_requester"} {
		var order int
		if err := s.DB().QueryRow(`SELECT sort_order FROM notification_settings WHERE event=?`, ev).Scan(&order); err != nil {
			t.Fatalf("%s: %v", ev, err)
		}
		if order != 35+i {
			t.Fatalf("%s sort_order %d, want %d", ev, order, 35+i)
		}
	}
	// An administrator's own choice survives a re-run.
	if _, err := s.DB().Exec(`UPDATE notification_settings SET include_accounts=0, include_manager=1, audience='Requester' WHERE event='request_cancelled'`); err != nil {
		t.Fatal(err)
	}
	reqflowApplyV62(t, s)
	if err := s.DB().QueryRow(`SELECT include_accounts FROM notification_settings WHERE event='request_cancelled'`).Scan(&acct); err != nil || acct != 0 {
		t.Fatalf("an edited rule was changed: accounts=%d %v", acct, err)
	}
}

func reqflowPerms(t *testing.T, s *Store, uid int64) PermissionSet {
	t.Helper()
	ps, err := s.EffectivePermissions(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func reqflowApplyV62(t *testing.T, s *Store) {
	t.Helper()
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upReqflowNotifications(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
