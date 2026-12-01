package store

import "testing"

// Decision 24 (V-adm-18): the person who must act next cannot be switched
// off a rule. A save with the switch off keeps it on, and a stored row that
// has it off (written before this rule) is read with it on. Every required
// switch is on in the seeded rules.
func TestAdmRequiredAudienceCannotBeSwitchedOff(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	for event, who := range requiredAudience {
		seeded, err := s.NotificationSetting(ctx, event)
		if err != nil {
			t.Fatalf("%s: %v", event, err)
		}
		if _, err := s.DB().Exec(`UPDATE notification_settings SET include_requester=0, include_manager=0, include_accounts=0 WHERE event=?`, event); err != nil {
			t.Fatal(err)
		}
		stored, err := s.NotificationSetting(ctx, event)
		if err != nil {
			t.Fatal(err)
		}
		on := map[string]bool{AudienceRequester: stored.IncludeRequester, AudienceManager: stored.IncludeManager, AudienceAccounts: stored.IncludeAccounts}
		if !on[who] {
			t.Errorf("%s: a stored row with the %s switch off is read with it off", event, who)
		}
		seededOn := map[string]bool{AudienceRequester: seeded.IncludeRequester, AudienceManager: seeded.IncludeManager, AudienceAccounts: seeded.IncludeAccounts}
		if !seededOn[who] {
			t.Errorf("%s: the seeded rule does not tell the %s", event, who)
		}
	}
	in, err := s.NotificationSetting(ctx, "request_submitted")
	if err != nil {
		t.Fatal(err)
	}
	in.IncludeManager, in.IncludeRequester = false, true
	if err := s.SetNotificationSetting(ctx, admin, in); err != nil {
		t.Fatal(err)
	}
	var mgr, req int
	if err := s.DB().QueryRow(`SELECT include_manager, include_requester FROM notification_settings WHERE event='request_submitted'`).Scan(&mgr, &req); err != nil {
		t.Fatal(err)
	}
	if mgr != 1 || req != 1 {
		t.Fatalf("saved request_submitted with the approver unticked: include_manager=%d include_requester=%d, want 1 and 1", mgr, req)
	}
	// An event with no one required may still be switched off.
	free, err := s.NotificationSetting(ctx, "payment_settled")
	if err != nil {
		t.Fatal(err)
	}
	free.IncludeRequester, free.IncludeManager = false, false
	if err := s.SetNotificationSetting(ctx, admin, free); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.NotificationSetting(ctx, "payment_settled"); got.IncludeRequester || got.IncludeManager {
		t.Fatalf("payment_settled kept a switch the admin turned off: %+v", got)
	}
}
