package store

import (
	"context"
	"strings"
	"unicode/utf8"
)

// search_match.go is how a free-text search compares its text with stored
// text (decision 7): ZWJ (U+200D) and ZWNJ (U+200C) are ignored on both
// sides, as NameKey ignores them, so "കൃഷ്ണ" finds "കൃഷ്‍ണ" and the other way
// round. Stored text keeps its joiners; only the comparison drops them.

// stripJoiners is s without ZWJ and ZWNJ.
func stripJoiners(s string) string {
	if !strings.ContainsAny(s, "‌‍") {
		return s
	}
	return strings.NewReplacer("‌", "", "‍", "").Replace(s)
}

// likeNeedle is one search text as a LIKE pattern, with what a column needs
// to be compared with it.
type likeNeedle struct {
	text    string // the search text, trimmed, joiners removed
	pattern string // "%text%", LIKE-escaped
	blind   bool   // columns are compared with their joiners removed
}

// newLikeNeedle is search text s as a LIKE needle. Its text is "" when s is
// blank or nothing but joiners: then there is nothing to search for.
//
// A joiner only ever sits next to a letter of a script that needs it
// (Indian scripts, Urdu) or inside an emoji, so a search of plain ASCII text
// with no joiner in it compares the columns as they are: their joiners
// cannot fall inside a match. Every other search compares each column with
// its joiners removed (see col).
func newLikeNeedle(s string) likeNeedle {
	s = strings.TrimSpace(s)
	text := strings.TrimSpace(stripJoiners(s))
	n := likeNeedle{text: text, blind: text != s || !isASCII(text)}
	if q := escapeLike(text); q != "" {
		n.pattern = "%" + q + "%"
	}
	return n
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// col is the expression to LIKE against the needle for column expr: expr
// itself, or for a joiner-blind needle expr with its joiners removed. Only a
// row whose value holds a joiner is rewritten; instr reads the value in
// place, so the others cost no allocation (R2-25).
func (n likeNeedle) col(expr string) string {
	if !n.blind {
		return expr
	}
	return `(CASE WHEN instr(` + expr + `,char(8205))>0 OR instr(` + expr + `,char(8204))>0 THEN replace(replace(` + expr + `,char(8205),''),char(8204),'') ELSE ` + expr + ` END)`
}

// like is "col(expr) LIKE ? ESCAPE '\'", taking the pattern as its argument.
func (n likeNeedle) like(expr string) string {
	return n.col(expr) + ` LIKE ? ESCAPE '\'`
}

// requestChargeMatchSQL is a search on the project and head a request
// charges, for the request aliased r: its row's project and head (a split's
// first line) and every split line's, the rule the request list uses. Each
// name is matched once in its own small table. It takes the pattern four
// times.
func requestChargeMatchSQL(r string, n likeNeedle) string {
	return `(` + r + `.project_id IN (SELECT id FROM projects WHERE ` + n.like("name") + `)
 OR ` + r + `.head_id IN (SELECT id FROM heads WHERE ` + n.like("name") + `)
 OR ` + r + `.id IN (SELECT request_id FROM request_splits WHERE project_id IN (SELECT id FROM projects WHERE ` + n.like("name") + `)
	UNION SELECT request_id FROM request_splits WHERE head_id IN (SELECT id FROM heads WHERE ` + n.like("name") + `)))`
}

// withSplitHeadsQ fills SplitHeads on reqs, a page of queue or review rows,
// in one query off idx_request_splits_request: how many heads each split
// request charges, so the row says "Split across N heads" as the ledger does
// (r2e-L03). A request without split lines keeps 0.
func withSplitHeadsQ(ctx context.Context, q querier, reqs []Request) error {
	if len(reqs) == 0 {
		return nil
	}
	at := make(map[int64][]int, len(reqs))
	args := make([]any, 0, len(reqs))
	for i, r := range reqs {
		reqs[i].SplitHeads = 0
		if _, seen := at[r.ID]; !seen {
			args = append(args, r.ID)
		}
		at[r.ID] = append(at[r.ID], i)
	}
	rows, err := q.QueryContext(ctx, `SELECT request_id, COUNT(DISTINCT head_id) FROM request_splits WHERE request_id IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`) GROUP BY request_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		for _, i := range at[id] {
			reqs[i].SplitHeads = n
		}
	}
	return rows.Err()
}
