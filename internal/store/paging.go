package store

// PageOffset is the offset a paged list shows for a requested offset, given
// the list's total (its own SQL count over the whole filter) and its page
// size. A negative offset is 0. An offset at or past the end, from a stale or
// hand-edited link, is the start of the last page, so the list never shows an
// empty page with only a Previous link (INP-06, ruling R5-7). An empty list
// starts at 0. A limit of 0 or less means no paging, so the offset is 0.
func PageOffset(offset, total, limit int) int {
	if offset <= 0 || limit <= 0 || total <= 0 {
		return 0
	}
	if offset >= total {
		return (total - 1) / limit * limit
	}
	return offset
}
