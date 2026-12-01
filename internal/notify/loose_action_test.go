package notify

import (
	"context"
	"slices"
	"testing"
	"time"
)

// One action tells each person at most once (fix round 2): NotifyAction
// sends its events most specific first, and a person told by an earlier
// event, in the app or by email, is left off the later ones. Others the later
// event is for are still told.
func TestLooseNotifyActionTellsEachPersonOnce(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	id := insertRequest(t, st, "PR-2026-000901", "pending", c.requester, c.manager, time.Now().UTC(), nil)
	req, err := st.Request(ctx, id)
	must(t, err)
	// Both events reach the approver; the withdrawn rule is switched to tell
	// the Accounts group too, which the verbal one also tells.
	switchEmailOn(t, st, c.actor, EventRequestWithdrawn)
	rule, err := st.NotificationSetting(ctx, EventRequestWithdrawn)
	must(t, err)
	rule.IncludeAccounts, rule.EmailEnabled = true, true
	must(t, st.SetNotificationSetting(ctx, c.actor, rule))
	switchEmailOn(t, st, c.actor, EventRequestSubmitted)

	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.NotifyAction(ctx, req, c.requester, EventRequestSubmitted, EventRequestWithdrawn))
	deliver(t, svc)

	if n := inAppCount(t, st, c.manager, EventRequestSubmitted); n != 1 {
		t.Fatalf("the approver got %d of the first notice, want 1", n)
	}
	if n := inAppCount(t, st, c.manager, EventRequestWithdrawn); n != 0 {
		t.Fatalf("the approver was told twice (%d of the second notice)", n)
	}
	if n := inAppCount(t, st, c.payer, EventRequestWithdrawn); n != 1 {
		t.Fatalf("an accountant only the second notice is for got %d, want 1", n)
	}
	var toManager int
	for _, m := range mailer.messages() {
		if slices.Contains(m.To, "kumar@test") || slices.Contains(m.Cc, "kumar@test") {
			toManager++
		}
	}
	if toManager != 1 {
		t.Fatalf("the approver was emailed %d times for one action, want 1", toManager)
	}
}
