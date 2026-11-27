package store

import "testing"

// CR-02: a request knows when its requester's account is deactivated, so a
// list can mark the name. The flag is "inactive", not "active", so a Request
// built in code without the database never claims its requester is gone.
func TestRequestRequesterInactiveFollowsDeactivation(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	requester, manager, headID := seedRequestActors(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, manager.ID, headID, 10000, 10000)

	if (Request{}).RequesterInactive {
		t.Fatal("the zero Request claims an inactive requester")
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.RequesterInactive {
		t.Fatal("an active requester reads as inactive")
	}

	if _, err := s.DB().ExecContext(ctx, `UPDATE users SET active=0 WHERE id=?`, requester.ID); err != nil {
		t.Fatal(err)
	}
	if r, err = s.Request(ctx, id); err != nil {
		t.Fatal(err)
	}
	if !r.RequesterInactive {
		t.Error("Request does not mark a deactivated requester inactive")
	}
	list, err := s.ListRequests(ctx, RequestListOptions{Scope: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].RequesterInactive {
		t.Errorf("ListRequests does not mark a deactivated requester inactive: %+v", list)
	}
}
