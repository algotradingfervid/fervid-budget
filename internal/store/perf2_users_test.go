package store

import (
	"context"
	"fmt"
	"testing"
)

// PERF-08: the users screen pages in SQL. ListUsersPage gives one page in
// name order and counts the whole filter, search included.
func TestPerf2ListUsersPagePagesAndCountsTheWholeFilter(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for i := 0; i < 7; i++ {
		seedUser(t, s, fmt.Sprintf("perf2-page-%d@example.com", i), fmt.Sprintf("Page User %d", i), "data_entry")
	}
	seedUser(t, s, "other@example.com", "Someone Else", "data_entry")
	seedUser(t, s, "percent@example.com", "Fifty%Off", "data_entry")
	var all int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM users`).Scan(&all); err != nil {
		t.Fatal(err)
	}

	page, total, _, err := s.ListUsersPage(ctx, UserListOptions{Limit: 3})
	if err != nil || total != all || len(page) != 3 {
		t.Fatalf("unfiltered: %d rows of %d, %v; want 3 of %d", len(page), total, err, all)
	}
	for _, c := range []struct {
		opt   UserListOptions
		total int
		first string
		rows  int
	}{
		{UserListOptions{Query: "PAGE USER", Limit: 3}, 7, "Page User 0", 3},             // name, any case
		{UserListOptions{Query: "perf2-page", Limit: 3, Offset: 6}, 7, "Page User 6", 1}, // email, last page
		{UserListOptions{Query: "page user", Limit: 3, Offset: 9}, 7, "Page User 6", 1},  // past the end: the last page (R5-7)
		{UserListOptions{Query: "%"}, 1, "Fifty%Off", 1},                                 // a literal %
		{UserListOptions{Query: "nobody"}, 0, "", 0},
	} {
		page, total, _, err := s.ListUsersPage(ctx, c.opt)
		if err != nil || total != c.total || len(page) != c.rows || (c.rows > 0 && page[0].Name != c.first) {
			t.Errorf("%+v: %d rows of %d (%v), %v; want %d of %d starting %q", c.opt, len(page), total, page, err, c.rows, c.total, c.first)
		}
	}
}
