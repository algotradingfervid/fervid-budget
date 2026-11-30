package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// PASSWORD: changing your own password swaps the hash only while the stored
// hash is still the one checked, ends every session (session_version), drops
// outstanding reset links and writes one password_changed audit row that
// carries no hash.
func TestPasswordChangeOwnSwapsHashRevokesAndAudits(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	u := seedUser(t, s, "pw-own@example.invalid", "Pw Own", "data_entry")
	if err := s.CreatePasswordReset(ctx, u.ID, "outstanding", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeOwnPassword(ctx, u, u.PasswordHash, "new-hash"); err != nil {
		t.Fatalf("ChangeOwnPassword: %v", err)
	}
	after, err := s.UserByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.PasswordHash != "new-hash" {
		t.Fatalf("password hash = %q, want new-hash", after.PasswordHash)
	}
	if after.SessionVersion != u.SessionVersion+1 {
		t.Fatalf("session version = %d, want %d", after.SessionVersion, u.SessionVersion+1)
	}
	var resets int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM password_resets WHERE user_id=?`, u.ID).Scan(&resets); err != nil {
		t.Fatal(err)
	}
	if resets != 0 {
		t.Fatalf("%d reset link(s) left after a password change", resets)
	}
	entries, err := s.Audit(ctx, "user", u.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range entries {
		if e.Action == "password_changed" {
			found++
			if e.ActorID == nil || *e.ActorID != u.ID {
				t.Fatalf("password_changed actor = %v, want %d", e.ActorID, u.ID)
			}
			if strings.Contains(e.BeforeJSON+e.AfterJSON+e.Summary, "hash") {
				t.Fatalf("password_changed audit row mentions a hash: %+v", e)
			}
		}
	}
	if found != 1 {
		t.Fatalf("password_changed audit rows = %d, want 1", found)
	}
}

// PASSWORD: a change checked against a hash that is no longer stored (another
// change got there first) is refused and changes nothing.
func TestPasswordChangeOwnRefusesStaleHash(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	u := seedUser(t, s, "pw-stale@example.invalid", "Pw Stale", "data_entry")
	if err := s.ChangeOwnPassword(ctx, u, u.PasswordHash, "first-hash"); err != nil {
		t.Fatal(err)
	}
	err := s.ChangeOwnPassword(ctx, u, u.PasswordHash, "second-hash")
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("change against a stale hash = %v, want ErrValidation", err)
	}
	after, err := s.UserByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.PasswordHash != "first-hash" {
		t.Fatalf("password hash = %q, want first-hash kept", after.PasswordHash)
	}
}
