package store

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRoleAuditContainsNamedBeforeAfterGrantsAndScopes(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor := newRoleActor(t, s)
	id, err := s.CreateRole(ctx, actor, "Audit UX", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateRolePermissions(ctx, actor, id, []Grant{{"request", "view"}}, []ScopeGrant{{"request", "own"}}); err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateRolePermissions(ctx, actor, id, []Grant{{"request", "view"}, {"request", "create"}}, []ScopeGrant{{"request", "all"}}); err != nil {
		t.Fatal(err)
	}
	entries, err := s.Audit(ctx, "role", id, 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		if strings.Contains(entry.BeforeJSON, `"request":"own"`) && strings.Contains(entry.AfterJSON, `request:create`) && strings.Contains(entry.AfterJSON, `"request":"all"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing named diff: %+v", entries)
	}
}
func TestPasswordResetExpiresSingleUseAndClearsFailures(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	u := newRoleActor(t, s)
	now := time.Now()
	if _, err := s.DB().Exec(`UPDATE users SET attempt_count=5 WHERE id=?`, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CreatePasswordReset(ctx, u.ID, "expired", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumePasswordReset(ctx, "expired", "new-hash", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired token: %v", err)
	}
	if err := s.CreatePasswordReset(ctx, u.ID, "new-token", now); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- s.ConsumePasswordReset(ctx, "new-token", "new-hash", now) }()
	}
	wg.Wait()
	close(results)
	successes, used := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrNotFound) {
			used++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || used != 1 {
		t.Fatalf("consumption successes=%d used=%d", successes, used)
	}
	got, err := s.UserByID(ctx, u.ID)
	if err != nil || got.PasswordHash != "new-hash" {
		t.Fatalf("password: %+v %v", got, err)
	}
	var attempts int
	if err := s.DB().QueryRow(`SELECT attempt_count FROM users WHERE id=?`, u.ID).Scan(&attempts); err != nil || attempts != 0 {
		t.Fatalf("reset did not clear the failed sign-ins: %d %v", attempts, err)
	}
}
func TestPasswordResetThrottleLimitsAndRecovers(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	for i := 1; i <= 6; i++ {
		ok, err := s.AllowPasswordReset(t.Context(), []string{"email-hash", "ip-hash"}, now)
		if err != nil || ok != (i <= 5) {
			t.Fatalf("attempt%d: %v %v", i, ok, err)
		}
	}
	ok, err := s.AllowPasswordReset(t.Context(), []string{"email-hash", "ip-hash"}, now.Add(time.Hour+time.Second))
	if err != nil || !ok {
		t.Fatalf("after window: %v %v", ok, err)
	}
}

func TestVendorAuditRecordsContactChangesWithoutFalseBankChanges(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor := newRoleActor(t, s)
	input := validVendorInput()
	input.ContactPerson = "Old contact"
	input.Bank = &VendorBank{AccountNumber: "770077007700", UPIID: "secret@upi", IFSC: "SBIN0001234"}
	id, err := s.CreateVendor(ctx, actor, input)
	if err != nil {
		t.Fatal(err)
	}
	input.ContactPerson = "New contact"
	// Same bank values after the ordinary write normalization are not a bank edit.
	input.Bank.AccountNumber = " 770077007700 "
	input.Bank.IFSC = "sbin0001234"
	perms := NewPermissionSet([]Grant{{"vendor", "edit"}, {"vendor_bank", "edit"}, {"vendor_bank", "view"}}, nil)
	if err = s.UpdateVendor(ctx, actor, id, input, perms); err != nil {
		t.Fatal(err)
	}
	var before, after string
	if err = s.DB().QueryRow(`SELECT before_json,after_json FROM audit_log WHERE entity_type='vendor' AND entity_id=? ORDER BY id DESC LIMIT 1`, id).Scan(&before, &after); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"contact_person":"Old contact"`, `"audit_version":2`} {
		if !strings.Contains(before, want) {
			t.Fatal("before missing", want)
		}
	}
	for _, want := range []string{`"contact_person":"New contact"`, `"bank_changed":false`} {
		if !strings.Contains(after, want) {
			t.Fatal("after missing", want)
		}
	}
	for _, secret := range []string{"770077007700", "secret@upi", "SBIN0001234"} {
		if strings.Contains(before+after, secret) {
			t.Fatal("bank audit leaked", secret)
		}
	}
	input.Bank.UPIID = "changed@upi"
	if err = s.UpdateVendor(ctx, actor, id, input, perms); err != nil {
		t.Fatal(err)
	}
	if err = s.DB().QueryRow(`SELECT after_json FROM audit_log WHERE entity_type='vendor' AND entity_id=? ORDER BY id DESC LIMIT 1`, id).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(after, `"bank_changed":true`) || strings.Contains(after, "changed@upi") {
		t.Fatal("bank change privacy/accuracy", after)
	}
}

// An administrator setting a password, or deactivating and reactivating the
// user, cancels any password-reset link still outstanding for them.
func TestAdminChangeRevokesOutstandingReset(t *testing.T) {
	for _, mode := range []string{"legacy password", "profile password", "deactivate then reactivate"} {
		t.Run(mode, func(t *testing.T) {
			s := newTestStore(t)
			ctx := t.Context()
			actor := newRoleActor(t, s)
			id, err := s.CreateUser(ctx, "reset-target@example.invalid", "Reset Target", "oldhash", "data_entry", true)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			if err = s.CreatePasswordReset(ctx, id, "outstanding", now); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "legacy password":
				err = s.UpdateUser(ctx, id, "Reset Target", "data_entry", true, "admin-newhash")
			case "profile password":
				err = s.SaveUser(ctx, actor, UserSaveInput{ID: id, Name: "Reset Target", Role: "data_entry", Active: true, PasswordHash: "admin-newhash"})
			default:
				err = s.SaveUser(ctx, actor, UserSaveInput{ID: id, Name: "Reset Target", Role: "data_entry", Active: false})
				if err == nil {
					err = s.SaveUser(ctx, actor, UserSaveInput{ID: id, Name: "Reset Target", Role: "data_entry", Active: true})
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = s.ConsumePasswordReset(ctx, "outstanding", "attacker-chosen", now); !errors.Is(err, ErrNotFound) {
				t.Fatalf("stale reset must not override administrator action; got %v", err)
			}
		})
	}
}
