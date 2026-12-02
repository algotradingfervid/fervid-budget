package store

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func newBadgeStore(t *testing.T) (*Store, context.Context, User, int64) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "badges.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	actor := seedUser(t, s, "badges@example.test", "Badge Actor", "admin")
	return s, t.Context(), actor, seedHead(t, s, "Badge Project", "Badge Head")
}

func badgeKeys(counts map[string]int) []string {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestBadgeCountsRunOnlyThePermittedSubSelects(t *testing.T) {
	s, ctx, actor, headID := newBadgeStore(t)
	if err := draftSetBudget(s, ctx, actor, headID, "2026-04", 50000); err != nil {
		t.Fatal(err)
	}
	draftPublishAll(t, s) // a reader without budget:edit counts no Draft

	for _, testCase := range []struct {
		name     string
		perms    PermissionSet
		wantKeys []string
		want     map[string]int
	}{
		{
			name:  "every canonical grant runs every sub-select",
			perms: NewPermissionSet(AllGrants(), nil),
			// accounts_review is counted fresh in internal/app/nav.go (USR-11);
			// receipts_missing (ruling R2-13) and my_payments, which no nav item
			// showed, were removed.
			wantKeys: []string{"open_months"},
			want:     map[string]int{"open_months": 1},
		},
		{
			name:     "payment view alone counts nothing",
			perms:    NewPermissionSet([]Grant{{Resource: "payment", Action: "view"}}, nil),
			wantKeys: []string{},
		},
		{
			name:     "month view only counts open months",
			perms:    NewPermissionSet([]Grant{{Resource: "month", Action: "view"}}, nil),
			wantKeys: []string{"open_months"},
			want:     map[string]int{"open_months": 1},
		},
		{
			name:     "no grants queries nothing",
			perms:    NewPermissionSet(nil, nil),
			wantKeys: []string{},
		},
		{
			name:     "nil permission set queries nothing",
			perms:    nil,
			wantKeys: []string{},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			counts, err := s.BadgeCounts(ctx, actor.ID, testCase.perms)
			if err != nil {
				t.Fatal(err)
			}
			if got := badgeKeys(counts); strings.Join(got, "|") != strings.Join(testCase.wantKeys, "|") {
				t.Fatalf("badge keys = %v, want %v", got, testCase.wantKeys)
			}
			for key, want := range testCase.want {
				if counts[key] != want {
					t.Fatalf("counts[%q] = %d, want %d", key, counts[key], want)
				}
			}
		})
	}
}

func TestBadgeCountsAreMemoisedPerUserForTheCacheWindow(t *testing.T) {
	s, ctx, actor, headID := newBadgeStore(t)
	perms := NewPermissionSet(AllGrants(), nil)
	openMonth := func(month string) {
		t.Helper()
		if err := draftSetBudget(s, ctx, actor, headID, month, 50000); err != nil {
			t.Fatal(err)
		}
	}
	openMonth("2026-04")
	openMonth("2026-05")
	first, err := s.BadgeCounts(ctx, actor.ID, perms)
	if err != nil {
		t.Fatal(err)
	}
	if first["open_months"] != 2 {
		t.Fatalf("first call open_months = %d, want 2", first["open_months"])
	}

	// A third month opens. Inside the memo window the counts must not be
	// re-queried, which is only observable as the stale value coming back.
	openMonth("2026-06")
	cached, err := s.BadgeCounts(ctx, actor.ID, perms)
	if err != nil {
		t.Fatal(err)
	}
	if cached["open_months"] != 2 {
		t.Fatalf("cached call open_months = %d, want the memoised 2", cached["open_months"])
	}

	// Mutating the returned map must not corrupt the memo.
	cached["open_months"] = 99
	again, err := s.BadgeCounts(ctx, actor.ID, perms)
	if err != nil {
		t.Fatal(err)
	}
	if again["open_months"] != 2 {
		t.Fatalf("memo was corrupted by a caller: open_months = %d, want 2", again["open_months"])
	}

	// A different user does not read another user's memo: they count afresh.
	otherID, err := s.CreateUser(ctx, "other@example.test", "Other", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.BadgeCounts(ctx, otherID, perms)
	if err != nil {
		t.Fatal(err)
	}
	if other["open_months"] != 3 {
		t.Fatalf("other user open_months = %d, want a fresh 3", other["open_months"])
	}

	restore := badgeCacheTTL
	badgeCacheTTL = 0
	t.Cleanup(func() { badgeCacheTTL = restore })
	fresh, err := s.BadgeCounts(ctx, actor.ID, perms)
	if err != nil {
		t.Fatal(err)
	}
	if fresh["open_months"] != 3 {
		t.Fatalf("expired memo open_months = %d, want 3", fresh["open_months"])
	}
	if badgeCacheTTL != 0 || restore != 15*time.Second {
		t.Fatalf("badge memo window = %s, want 15s", restore)
	}
}

func TestBadgeSpecsUseTheCanonicalVocabulary(t *testing.T) {
	for _, spec := range badgeSpecs {
		if !ValidGrant(spec.Resource, spec.Action) {
			t.Fatalf("badge %q gates on %s:%s, which is not in the canonical vocabulary", spec.Key, spec.Resource, spec.Action)
		}
	}
}

func TestBadgeCountsAreSafeUnderConcurrentReaders(t *testing.T) {
	s, ctx, actor, headID := newBadgeStore(t)
	perms := NewPermissionSet(AllGrants(), nil)
	if err := draftSetBudget(s, ctx, actor, headID, "2026-04", 50000); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			counts, err := s.BadgeCounts(ctx, actor.ID, perms)
			if err != nil {
				errs <- err
				return
			}
			if counts["open_months"] != 1 {
				errs <- fmt.Errorf("concurrent open_months = %d, want 1", counts["open_months"])
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
