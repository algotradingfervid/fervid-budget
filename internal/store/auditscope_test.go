package store

import (
	"context"
	"testing"
)

// An offset past the last row (a stale or hand-edited /audit URL) is clamped
// inside AuditPage to the last page with rows, so the page costs one count
// and one walk. An offset inside the rows is kept as asked.
func TestAuditscopeAuditPageClampsAnOffsetPastTheEnd(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for range 25 {
		if _, err := s.db.Exec(`INSERT INTO audit_log(actor_name,action,entity_type,summary) VALUES('Seeder','update','budget','row')`); err != nil {
			t.Fatal(err)
		}
	}
	whole, err := s.AuditPage(ctx, AuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	total := whole.Total
	last := (total - 1) / 10 * 10
	for _, c := range []struct{ offset, wantOffset int }{
		{total + 500, last}, {total, last}, {last, last}, {10, 10}, {0, 0}, {-5, 0},
	} {
		page, err := s.AuditPage(ctx, AuditQuery{Limit: 10, Offset: c.offset})
		if err != nil {
			t.Fatal(err)
		}
		wantRows := min(10, total-c.wantOffset)
		if page.Offset != c.wantOffset || len(page.Entries) != wantRows || page.Total != total ||
			page.Truncated != (c.wantOffset+wantRows < total) {
			t.Errorf("offset %d: got offset %d, %d rows, total %d, truncated %v; want offset %d, %d rows, total %d",
				c.offset, page.Offset, len(page.Entries), page.Total, page.Truncated, c.wantOffset, wantRows, total)
		}
	}
	// A filter nothing matches has one, empty, page: an offset past it lands
	// on offset 0 (ruling R5-7), so the screen offers no Previous link.
	page, err := s.AuditPage(ctx, AuditQuery{Action: "no-such-action", Limit: 10, Offset: 40})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 || len(page.Entries) != 0 || page.Offset != 0 || page.Truncated {
		t.Errorf("an empty filter = offset %d, %d rows of %d, truncated %v; want offset 0 and no rows",
			page.Offset, len(page.Entries), page.Total, page.Truncated)
	}
}
