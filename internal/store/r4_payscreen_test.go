package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Round 4, task PAYSCREEN.

// INP-04 (ruling R4-4): the partial-settlement reason is held to
// MaxReasonRunes like every other reason, with CRLF counted once. A refusal
// records nothing.
func TestPayscreenPartialReasonIsHeldToMaxReasonRunes(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	acc, requester, mgr, head := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, mgr, head, 500000, 500000)
	if err := s.ReserveRequest(ctx, acc, id); err != nil {
		t.Fatal(err)
	}
	in := PaymentInput{PaidOn: "2026-06-15", Amount: 200000, PaymentMode: "neft", ReferenceNo: "UTR-PAYSCREEN-1"}
	long := strings.Repeat("x", MaxReasonRunes+1)
	for _, settlement := range []string{"partial", "settled"} {
		_, err := historicalSettlement(ctx, s, acc, id, in, settlement, long, nil)
		if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), fmt.Sprintf("within %d characters", MaxReasonRunes)) {
			t.Fatalf("%s with a %d-character reason: err = %v, want the length refusal", settlement, MaxReasonRunes+1, err)
		}
	}
	var n int
	if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM payments WHERE request_id=?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("a refused reason recorded %d payments", n)
	}

	// Positive control: a reason of exactly MaxReasonRunes, its line breaks
	// posted as CRLF, is accepted (the textarea counts each break once).
	lines := strings.Repeat("y", 998) + "\r\n" + strings.Repeat("z", MaxReasonRunes-999)
	if _, err := historicalSettlement(ctx, s, acc, id, in, "partial", lines, nil); err != nil {
		t.Fatalf("a reason of exactly %d characters was refused: %v", MaxReasonRunes, err)
	}
	if got := requestStatus(t, s, id); got != "partial_review" {
		t.Fatalf("status = %s, want partial_review", got)
	}
}

// QUA-05 review: the reader's own reservations come right after the takeable
// requests and ahead of those others hold, however old the others are, so
// the capped picker never pushes the reader's own work off the page.
func TestPayscreenPickerListsTheReadersReservationsBeforeOthers(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	acc, requester, mgr, head := seedRequestParty(t, s)
	other := seedUser(t, s, "acct2@example.com", "Other Accountant", "admin")
	reserve := func(seq int, holder int64, approvedAt string) int64 {
		t.Helper()
		id := seedApprovedRequest(t, s, seq, requester.ID, mgr, head, 100000, 100000)
		if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP, approved_at=? WHERE id=?`, holder, approvedAt, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for i := 1; i <= 3; i++ {
		reserve(i, other.ID, "2026-10-01 09:00:00")
	}
	mine := reserve(4, acc.ID, "2026-11-25 09:00:00")
	free := seedApprovedRequest(t, s, 5, requester.ID, mgr, head, 100000, 100000)
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET approved_at='2026-11-28 09:00:00' WHERE id=?`, free); err != nil {
		t.Fatal(err)
	}
	set, err := s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Limit: 2, NoCounts: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Available) != 1 || set.Available[0].ID != free || len(set.Unavailable) != 1 || set.Unavailable[0].ID != mine {
		t.Fatalf("page of 2: available %+v, unavailable %+v; want the free request, then the reader's own reservation", set.Available, set.Unavailable)
	}
	// Control: for the other accountant, their own reservations come second.
	set, err = s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeAll, ViewerID: other.ID, Limit: 4, NoCounts: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Unavailable) != 3 || set.Unavailable[2].ID == mine {
		t.Fatalf("for the other reader: unavailable %+v, want their three reservations before acc's", set.Unavailable)
	}
}

// USR-10: v48 seeds the balance-payable rule after every earlier rule, email
// off, to the requester and the Accounts group (not the approver, who
// decided); a re-run keeps an administrator's edit.
func TestPayscreenMigrationSeedsTheBalancePayableRule(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	got, err := s.NotificationSetting(ctx, "payment_balance_payable")
	if err != nil {
		t.Fatal(err)
	}
	if !got.IncludeRequester || got.IncludeManager || !got.IncludeAccounts || got.EmailEnabled {
		t.Fatalf("rule = requester %v, approver %v, accounts %v, email %v; want requester and Accounts, email off",
			got.IncludeRequester, got.IncludeManager, got.IncludeAccounts, got.EmailEnabled)
	}
	var order, before, shared int
	if err := s.DB().QueryRow(`SELECT sort_order,
		  (SELECT COUNT(*) FROM notification_settings WHERE sort_order < n.sort_order),
		  (SELECT COUNT(*) FROM notification_settings WHERE sort_order = n.sort_order)
		FROM notification_settings n WHERE event='payment_balance_payable'`).Scan(&order, &before, &shared); err != nil {
		t.Fatal(err)
	}
	if order != 33 || before != 32 || shared != 1 {
		t.Fatalf("sort_order = %d (%d rules before it, %d share it), want 33, after the 32 earlier rules", order, before, shared)
	}
	for _, tok := range seededTokenPattern.FindAllStringSubmatch(got.SubjectTemplate+got.BodyTemplate, -1) {
		if !notifyTokenVocabulary[tok[1]] {
			t.Fatalf("seeded template uses unknown token {{%s}}", tok[1])
		}
	}

	if _, err := s.DB().Exec(`UPDATE notification_settings SET subject_template='Payable: {{number}}' WHERE event='payment_balance_payable'`); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upBalancePayableNotification(tx); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got, err := s.NotificationSetting(ctx, "payment_balance_payable"); err != nil || got.SubjectTemplate != "Payable: {{number}}" {
		t.Fatalf("after a re-run: subject %q, %v; want the administrator's edit kept", got.SubjectTemplate, err)
	}
}

// QUA-05 (ruling R4-9): the payment picker's pool lists takeable requests
// first, ahead of older ones someone else is paying, so a capped page never
// hides a request the reader could take behind ones they can't.
func TestPayscreenPickerListsTakeableRequestsFirst(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	acc, requester, mgr, head := seedRequestParty(t, s)
	other := seedUser(t, s, "acct2@example.com", "Other Accountant", "admin")
	for i := 1; i <= 5; i++ {
		id := seedApprovedRequest(t, s, i, requester.ID, mgr, head, 100000, 100000)
		if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP, approved_at='2026-11-01 09:00:00' WHERE id=?`, other.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	free := seedApprovedRequest(t, s, 6, requester.ID, mgr, head, 100000, 100000)
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET approved_at='2026-11-20 09:00:00' WHERE id=?`, free); err != nil {
		t.Fatal(err)
	}
	// One the reader raised: unclaimed, but not theirs to pay (R3-5), so it
	// sorts with the taken ones however old it is.
	own := seedApprovedRequest(t, s, 7, acc.ID, mgr, head, 100000, 100000)
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET approved_at='2026-10-01 09:00:00' WHERE id=?`, own); err != nil {
		t.Fatal(err)
	}
	set, err := s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Limit: 3, NoCounts: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Available) == 0 || set.Available[0].ID != free {
		t.Fatalf("first page of 3: available = %+v, want the free request first", set.Available)
	}
	if set.Total != 7 || !set.Truncated {
		t.Fatalf("total = %d, truncated = %v; want 7 and true", set.Total, set.Truncated)
	}
	// Control: after the takeable rows the order is unchanged, oldest
	// approval first: the reader's own request, then the first taken one.
	if len(set.Available) != 2 || set.Available[1].ID != own || len(set.Unavailable) != 1 {
		t.Fatalf("rest of the page: available %+v, unavailable %+v", set.Available, set.Unavailable)
	}
	// Another reader may take the request acc raised: it comes first for
	// them, ahead of the newer free one.
	set, err = s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeAll, ViewerID: other.ID, Limit: 2, NoCounts: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Available) != 2 || set.Available[0].ID != own || set.Available[1].ID != free {
		t.Fatalf("for another reader: available %+v, want the raised request then the free one", set.Available)
	}
}
