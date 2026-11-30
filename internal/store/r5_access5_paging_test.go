package store

import (
	"context"
	"fmt"
	"math"
	"testing"
)

// INP-06 (R5-7): PageOffset is the one rule every paged list uses for the
// offset it shows.
func TestAccess5PageOffset(t *testing.T) {
	for _, c := range []struct{ offset, total, limit, want int }{
		{0, 7, 3, 0},
		{3, 7, 3, 3},           // a page inside the list is kept
		{6, 7, 3, 6},           // the last page itself is kept
		{4, 7, 3, 4},           // an offset off the page grid is kept
		{7, 7, 3, 6},           // one past the end: the last page
		{math.MaxInt, 7, 3, 6}, // far past the end, no overflow
		{9, 6, 3, 3},           // a full last page
		{-5, 7, 3, 0},          // negative is the first page
		{math.MaxInt, 0, 3, 0}, // an empty list starts at 0
		{math.MaxInt, 250, 100, 200},
		{50, 7, 0, 0}, // no page size, no paging
	} {
		if got := PageOffset(c.offset, c.total, c.limit); got != c.want {
			t.Errorf("PageOffset(%d, %d, %d) = %d, want %d", c.offset, c.total, c.limit, got, c.want)
		}
	}
}

// INP-06 (R5-7): the store lists that page in SQL land an offset past the end
// on their last page, which is not their first. The positive control in each
// case is the same list at its last page's own offset.
func TestAccess5StoreListsLandPastTheEndOnTheLastPage(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for i := 0; i < 7; i++ {
		seedUser(t, s, fmt.Sprintf("access5-page-%d@example.com", i), fmt.Sprintf("Access5 User %d", i), "data_entry")
	}
	for _, offset := range []int{6, 7, math.MaxInt} {
		users, total, at, err := s.ListUsersPage(ctx, UserListOptions{Query: "access5 user", Limit: 3, Offset: offset})
		if err != nil || total != 7 || at != 6 || len(users) != 1 || users[0].Name != "Access5 User 6" {
			t.Errorf("users at offset %d: %d rows of %d from %d (%v), %v; want the last page, Access5 User 6 from 6", offset, len(users), total, at, users, err)
		}
	}

	actor := seedUser(t, s, "access5-vendors@example.com", "Access5 Vendor Admin", "admin")
	for i := 0; i < 5; i++ {
		if _, err := s.CreateVendor(ctx, actor, VendorInput{Name: fmt.Sprintf("Access5 Vendor %d", i), VendorType: "company", Status: "active"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, offset := range []int{4, 5, math.MaxInt} {
		vendors, totals, err := s.VendorListPage(ctx, VendorListOptions{Query: "Access5 Vendor", Limit: 2, Offset: offset}, bankBlind())
		if err != nil || totals.Count != 5 || totals.Offset != 4 || len(vendors) != 1 || vendors[0].Name != "Access5 Vendor 4" {
			t.Errorf("vendors at offset %d: %d rows of %d from %d, %v; want the last page, Access5 Vendor 4 from 4", offset, len(vendors), totals.Count, totals.Offset, err)
		}
	}
	// Positive control: an offset inside the list is the page read.
	if vendors, totals, err := s.VendorListPage(ctx, VendorListOptions{Query: "Access5 Vendor", Limit: 2, Offset: 2}, bankBlind()); err != nil ||
		totals.Offset != 2 || len(vendors) != 2 || vendors[0].Name != "Access5 Vendor 2" {
		t.Errorf("vendors at offset 2: %d rows from %d, %v; want Access5 Vendor 2 and 3 from 2", len(vendors), totals.Offset, err)
	}

	// No Limit reads pages of vendorListDefaultLimit, and past the end lands
	// on the last of those pages, not on the first.
	for i := 0; i < vendorListDefaultLimit+1; i++ {
		if _, err := s.DB().Exec(`INSERT INTO vendors(name,status) VALUES(?,'active')`, fmt.Sprintf("Access5 Bulk %04d", i)); err != nil {
			t.Fatal(err)
		}
	}
	for _, offset := range []int{vendorListDefaultLimit, vendorListDefaultLimit + 5, math.MaxInt} {
		vendors, totals, err := s.VendorListPage(ctx, VendorListOptions{Query: "Access5 Bulk", Offset: offset}, bankBlind())
		if err != nil || totals.Count != vendorListDefaultLimit+1 || totals.Offset != vendorListDefaultLimit || len(vendors) != 1 ||
			vendors[0].Name != fmt.Sprintf("Access5 Bulk %04d", vendorListDefaultLimit) {
			t.Errorf("no limit, offset %d: %d rows of %d from %d, %v; want the last vendor alone from %d", offset, len(vendors), totals.Count, totals.Offset, err, vendorListDefaultLimit)
		}
	}
}

// INP-06 (R5-7): the monthly plans list returns the offset it read, the last
// page's for an offset past the end.
func TestAccess5MonthPlansReturnTheOffsetRead(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	u := seedUser(t, s, "access5-months@example.com", "Access5 Months", "admin")
	headID := seedHead(t, s, "Access5 Ops", "Access5 Rent")
	for i := 0; i < MonthPlanPageSize+2; i++ {
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`,
			headID, fmt.Sprintf("%04d-%02d-15", 2020+i/12, i%12+1), 100, "Payee", u.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ offset, at, rows int }{
		{0, 0, MonthPlanPageSize}, // positive control
		{MonthPlanPageSize, MonthPlanPageSize, 2},
		{MonthPlanPageSize + 2, MonthPlanPageSize, 2},
		{math.MaxInt, MonthPlanPageSize, 2},
	} {
		plans, total, at, err := s.ListMonthPlans(ctx, c.offset)
		if err != nil || total != MonthPlanPageSize+2 || at != c.at || len(plans) != c.rows {
			t.Errorf("offset %d: %d plans of %d from %d, %v; want %d from %d", c.offset, len(plans), total, at, err, c.rows, c.at)
		}
	}
}
