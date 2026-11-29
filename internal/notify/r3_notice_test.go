package notify

import (
	"context"
	"testing"
	"time"
)

// NotifyExcept leaves the person whose action it reports off both channels:
// no in-app row, and not on the email, while the others are still told.
func TestNoticeR3NotifyExceptLeavesTheActorOffBothChannels(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "ne-req@test", "Rhea", "data_entry")
	mgr := mustUser(t, st, "ne-mgr@test", "Manav", "admin")
	reqID := insertRequest(t, st, "PR-2026-003001", "completed_partial", requester, mgr, time.Now().UTC(), nil)
	cfg, err := st.NotificationSetting(ctx, EventBalanceClosed)
	must(t, err)
	cfg.EmailEnabled = true
	must(t, st.SetNotificationSetting(ctx, actor, cfg))
	req, err := st.Request(ctx, reqID)
	must(t, err)

	svc := NewService(st, &fakeMailer{})
	must(t, svc.NotifyExcept(ctx, EventBalanceClosed, req, mgr))

	rows := func(uid int64) (n int) {
		must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=?`, uid, EventBalanceClosed).Scan(&n))
		return n
	}
	if rows(requester) != 1 || rows(mgr) != 0 {
		t.Fatalf("in-app rows: requester %d, approver (the closer) %d; want 1 and 0", rows(requester), rows(mgr))
	}
	var to, cc string
	must(t, st.DB().QueryRow(`SELECT to_list, cc_list FROM mail_outbox WHERE event=?`, EventBalanceClosed).Scan(&to, &cc))
	if to != "ne-req@test" || cc != "" {
		t.Fatalf("email to %q cc %q; want only the requester", to, cc)
	}
}
