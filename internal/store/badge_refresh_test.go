package store

import "testing"

func TestBadgeInvalidationRefreshesCountsWithoutWaitingForTTL(t *testing.T) {
	s, ctx, actor, headID := newBadgeStore(t)
	perms := NewPermissionSet(AllGrants(), nil)
	first, err := s.BadgeCounts(ctx, actor.ID, perms)
	if err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, "2026-04", 50000); err != nil {
		t.Fatal(err)
	}
	s.InvalidateBadgeCountsFor(actor.ID)
	fresh, err := s.BadgeCounts(ctx, actor.ID, perms)
	if err != nil || fresh["open_months"] != first["open_months"]+1 {
		t.Fatalf("stale badge: before=%v after=%v err=%v", first, fresh, err)
	}
}
