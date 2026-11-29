package store

import (
	"context"
	"errors"
	"testing"
)

// A system role keeps its exact name, so even the Admin cannot change its case:
// adminRoleSQL matches 'Admin' exactly, and "ADMIN" would strip every
// administrator of their rights. Re-saving the exact name still works.
func TestMailsecSystemRoleNameCaseCannotChange(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin, _ := seedActorAndHead(t, s)
	adminRole := systemRoleID(t, s, "Admin")
	for _, name := range []string{"ADMIN", "admin"} {
		if err := s.UpdateRole(ctx, admin, adminRole, name, ""); !errors.Is(err, ErrForbidden) {
			t.Errorf("rename Admin to %q = %v, want ErrForbidden", name, err)
		}
	}
	if err := s.UpdateRole(ctx, admin, adminRole, "Admin", "Full access, reworded"); err != nil {
		t.Fatalf("re-saving the exact name was refused: %v", err)
	}
	if ok, err := s.IsBuiltInAdmin(ctx, admin.ID); err != nil || !ok {
		t.Fatalf("the Admin lost Admin rights: %v %v", ok, err)
	}
}

// mailsecNonAdmin creates an active user whose only role holds notification
// view and edit, like the delegated "Mail Admin" of ACC-01.
func mailsecNonAdmin(t *testing.T, s *Store, admin User) User {
	t.Helper()
	ctx := t.Context()
	u := seedUser(t, s, "mail-admin@example.com", "Mail Admin", "data_entry")
	roleID, err := s.CreateRole(ctx, admin, "Mail Admin", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRolePermissions(ctx, admin, roleID, []Grant{{"notification", "view"}, {"notification", "edit"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserRoles(ctx, admin, u.ID, []int64{roleID}); err != nil {
		t.Fatal(err)
	}
	return u
}

// ACC-01 (R3-1): only the built-in Admin saves the mail settings. A holder of
// notification:edit who is not an Admin is refused and nothing changes; the
// Admin's save is the positive control.
func TestMailsecOnlyTheAdminSavesMailSettings(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin, _ := seedActorAndHead(t, s)
	ok := MailSettings{SMTPHost: "smtp.test", SMTPFromAddr: "no@reply.test", BaseURL: "https://budget.fervid.test", ManagementRecipients: "boss@test"}
	if err := s.SetMailSettings(ctx, admin, ok); err != nil {
		t.Fatalf("the Admin's save was refused: %v", err)
	}
	notif := mailsecNonAdmin(t, s, admin)
	for name, in := range map[string]MailSettings{
		"base URL":        {SMTPHost: ok.SMTPHost, SMTPFromAddr: ok.SMTPFromAddr, BaseURL: "https://attacker.example", ManagementRecipients: ok.ManagementRecipients},
		"management list": {SMTPHost: ok.SMTPHost, SMTPFromAddr: ok.SMTPFromAddr, BaseURL: ok.BaseURL, ManagementRecipients: "spy@evil.test"},
		"SMTP host":       {SMTPHost: "other.test", SMTPFromAddr: ok.SMTPFromAddr, BaseURL: ok.BaseURL, ManagementRecipients: ok.ManagementRecipients},
		"From address":    {SMTPHost: ok.SMTPHost, SMTPFromAddr: "spoof@evil.test", BaseURL: ok.BaseURL, ManagementRecipients: ok.ManagementRecipients},
	} {
		if err := s.SetMailSettings(ctx, notif, in); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: non-admin SetMailSettings = %v, want ErrForbidden", name, err)
		}
	}
	if got, err := s.GetMailSettings(ctx); err != nil || got != ok {
		t.Fatalf("a refused save changed the settings: %#v %v", got, err)
	}
}

// The Admin check looks the actor up afresh rather than trusting the User
// value: one loaded while an Admin is refused once the Admin role is gone.
func TestMailsecAdminCheckLooksTheActorUpAfresh(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin, _ := seedActorAndHead(t, s)
	former := seedUser(t, s, "former@example.com", "Former Admin", "admin")
	if err := s.SetMailSettings(ctx, former, MailSettings{BaseURL: "https://budget.fervid.test"}); err != nil {
		t.Fatalf("an Admin's save was refused: %v", err)
	}
	notif := mailsecNonAdmin(t, s, admin)
	roles, err := userRoleIDs(ctx, s.DB(), notif.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserRoles(ctx, admin, former.ID, roles); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMailSettings(ctx, former, MailSettings{BaseURL: "https://attacker.example"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a demoted Admin's save = %v, want ErrForbidden", err)
	}
	rule, err := s.NotificationSetting(ctx, "request_submitted")
	if err != nil {
		t.Fatal(err)
	}
	rule.CcRecipients = "former@example.com"
	if err := s.SetNotificationSetting(ctx, former, rule); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a demoted Admin's recipient change = %v, want ErrForbidden", err)
	}
}

// ACC-01 second vector: a non-admin may not add themselves as a fixed To or Cc
// recipient on an event. They may still switch email on and off and edit the
// templates (the positive control), and the Admin may change recipients.
func TestMailsecOnlyTheAdminChangesRuleRecipients(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin, _ := seedActorAndHead(t, s)
	notif := mailsecNonAdmin(t, s, admin)
	was, err := s.NotificationSetting(ctx, "request_submitted")
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*NotificationSetting){
		"To": func(n *NotificationSetting) { n.ToRecipients = "mail-admin@example.com" },
		"Cc": func(n *NotificationSetting) { n.CcRecipients = "mail-admin@example.com" },
	} {
		in := was
		mutate(&in)
		if err := s.SetNotificationSetting(ctx, notif, in); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: non-admin recipient change = %v, want ErrForbidden", name, err)
		}
	}
	if got, _ := s.NotificationSetting(ctx, "request_submitted"); got != was {
		t.Fatalf("a refused save changed the rule: %#v", got)
	}

	allowed := was
	allowed.EmailEnabled = !was.EmailEnabled
	allowed.IncludeAccounts = !was.IncludeAccounts
	allowed.SubjectTemplate = "Edited {{number}}"
	allowed.BodyTemplate = "Edited body {{link}}"
	allowed.ToRecipients, allowed.CcRecipients = " "+was.ToRecipients+" ", was.CcRecipients
	if err := s.SetNotificationSetting(ctx, notif, allowed); err != nil {
		t.Fatalf("a non-admin's switch and template edit was refused: %v", err)
	}
	if got, _ := s.NotificationSetting(ctx, "request_submitted"); got.EmailEnabled != allowed.EmailEnabled || got.SubjectTemplate != allowed.SubjectTemplate {
		t.Fatalf("the allowed edit did not save: %#v", got)
	}

	byAdmin := allowed
	byAdmin.CcRecipients = "boss@example.com"
	if err := s.SetNotificationSetting(ctx, admin, byAdmin); err != nil {
		t.Fatalf("the Admin's recipient change was refused: %v", err)
	}
}

// INT-10: an http:// base URL is refused unless it names this machine, since
// reset links are never sent over plain http elsewhere.
func TestMailsecPlainHTTPBaseURLOnlyForLocalhost(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin, _ := seedActorAndHead(t, s)
	for _, raw := range []string{"http://budget.example.com", "http://10.0.0.5:8080", "http://127.0.0.2"} {
		if err := s.SetMailSettings(ctx, admin, MailSettings{BaseURL: raw}); !errors.Is(err, ErrValidation) {
			t.Errorf("base URL %q: SetMailSettings = %v, want ErrValidation", raw, err)
		}
	}
	for _, raw := range []string{"https://budget.example.com", "http://localhost:8080", "http://127.0.0.1:8080", "http://[::1]:8080"} {
		if err := s.SetMailSettings(ctx, admin, MailSettings{BaseURL: raw}); err != nil {
			t.Errorf("base URL %q refused: %v", raw, err)
		}
	}
}
