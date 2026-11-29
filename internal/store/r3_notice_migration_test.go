package store

import (
	"context"
	"testing"
)

// v37 (R3 ACCOUNTS-Q3) seeds the balance-closed rule after every earlier
// rule, email off, to the requester and the approver; a re-run keeps an
// administrator's edit.
func TestNoticeR3MigrationV37SeedsTheBalanceClosedRule(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	got, err := s.NotificationSetting(ctx, "payment_balance_closed")
	if err != nil {
		t.Fatal(err)
	}
	if !got.IncludeRequester || !got.IncludeManager || got.IncludeAccounts || got.EmailEnabled {
		t.Fatalf("rule = requester %v, approver %v, accounts %v, email %v; want requester and approver, email off",
			got.IncludeRequester, got.IncludeManager, got.IncludeAccounts, got.EmailEnabled)
	}
	var order, before, shared int
	if err := s.DB().QueryRow(`SELECT sort_order,
		  (SELECT COUNT(*) FROM notification_settings WHERE sort_order < n.sort_order),
		  (SELECT COUNT(*) FROM notification_settings WHERE sort_order = n.sort_order)
		FROM notification_settings n WHERE event='payment_balance_closed'`).Scan(&order, &before, &shared); err != nil {
		t.Fatal(err)
	}
	if order != 31 || before != 30 || shared != 1 {
		t.Fatalf("sort_order = %d (%d rules before it, %d share it), want 31, after the 30 earlier rules and its own", order, before, shared)
	}

	if _, err := s.DB().Exec(`UPDATE notification_settings SET subject_template='Closed: {{number}}' WHERE event='payment_balance_closed'`); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upBalanceClosedNotification(tx); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got, err := s.NotificationSetting(ctx, "payment_balance_closed"); err != nil || got.SubjectTemplate != "Closed: {{number}}" {
		t.Fatalf("after a re-run: subject %q, %v; want the administrator's edit kept", got.SubjectTemplate, err)
	}
}
