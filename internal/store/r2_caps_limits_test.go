package store

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"fervidbudget/internal/money"
)

// R2-1 (INP-01): the lifetime running-total cap must never block normal use.

// r2CapsBulkPayments loads n payments of money.MaxAmount with the limit
// triggers off, as the load-test seed does, then puts the limits back.
func r2CapsBulkPayments(t *testing.T, s *Store, n int) (User, int64) {
	t.Helper()
	u, head := seedActorAndHead(t, s)
	dropLimitTriggers(t, s)
	execSQL(t, s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
		INSERT INTO payments(head_id,paid_on,amount,entered_by) SELECT ?, '2026-02-01', ?, ? FROM n`, n, head, money.MaxAmount, u.ID)
	if err := installFinancialLimits(s.DB()); err != nil {
		t.Fatal(err)
	}
	return u, head
}

// The old cap (9e14 paise) was full after 9,000 entries of ₹100 crore. The
// table now takes far more, and the running total stays exact past float64's
// exact-integer range (2^53), where a recount through TOTAL() would round.
func TestR2CapsTableTotalCapLeavesRoomPastTheOldCap(t *testing.T) {
	s := newTestStore(t)
	u, head := r2CapsBulkPayments(t, s, 95_000) // 9.5e15 paise, above 2^53
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,entered_by) VALUES(?, '2026-02-02', 1, ?)`, head, u.ID); err != nil {
		t.Fatalf("one paisa past the old cap refused: %v", err)
	}
	var kept int64
	if err := s.DB().QueryRow(`SELECT total FROM financial_totals WHERE tbl='payments'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if want := 95_000*money.MaxAmount + 1; kept != want {
		t.Fatalf("running total %d, want exactly %d", kept, want)
	}
	if err := installFinancialLimits(s.DB()); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT total FROM financial_totals WHERE tbl='payments'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if want := 95_000*money.MaxAmount + 1; kept != want {
		t.Fatalf("recounted total %d, want exactly %d", kept, want)
	}
}

// The cap is derived from the schema: every amount column is either a capped
// table's amount or listed in boundedAmountColumns, and amountColumnCount
// counts them all. All of them at their full bound still add up inside int64,
// checked with SQLite's own integer SUM, which fails on overflow rather than
// rounding.
func TestR2CapsTableTotalCapCannotOverflowEveryAmountColumn(t *testing.T) {
	s := newTestStore(t)
	rows, err := s.DB().Query(`SELECT m.name||'.'||c.name FROM sqlite_master m JOIN pragma_table_info(m.name) c
		WHERE m.type='table' AND m.name<>'financial_totals' AND (c.name LIKE '%amount%' OR c.name LIKE '%total%')`)
	if err != nil {
		t.Fatal(err)
	}
	inSchema := map[string]bool{}
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			t.Fatal(err)
		}
		inSchema[col] = true
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	accounted := map[string]bool{}
	for _, table := range financialTables {
		accounted[table+".amount"] = true
	}
	for col := range boundedAmountColumns {
		accounted[col] = true
	}
	for col := range inSchema {
		if !accounted[col] {
			t.Errorf("amount column %s is neither capped nor in boundedAmountColumns", col)
		}
	}
	for col := range accounted {
		if !inSchema[col] {
			t.Errorf("%s is listed but not in the schema", col)
		}
	}
	if amountColumnCount != len(accounted) {
		t.Fatalf("amountColumnCount %d, but the schema has %d amount columns", amountColumnCount, len(accounted))
	}
	if maxTableTotal != math.MaxInt64/int64(len(accounted)) {
		t.Fatalf("maxTableTotal %d is not the largest safe value %d", maxTableTotal, int64(math.MaxInt64/int64(len(accounted))))
	}
	var sum int64
	if err := s.DB().QueryRow(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?) SELECT SUM(?) FROM n`,
		len(accounted), maxTableTotal).Scan(&sum); err != nil {
		t.Fatalf("every amount column at its bound overflows: %v", err)
	}
	if sum != maxTableTotal*int64(len(accounted)) {
		t.Fatalf("sum %d", sum)
	}
	// The check bites: one more full table would overflow.
	if err := s.DB().QueryRow(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?) SELECT SUM(?) FROM n`,
		len(accounted)+1, maxTableTotal).Scan(&sum); err == nil {
		t.Fatalf("one more full table still fits (%d), so the cap is not the largest safe value", sum)
	}
}

// When the cap is reached anyway, the refusal says what to do, and a row over
// money.MaxAmount says what the largest amount is.
func TestR2CapsFinancialLimitMessagesSayWhatToDo(t *testing.T) {
	s := newTestStore(t)
	u, head := seedActorAndHead(t, s)
	insert := `INSERT INTO payments(head_id,paid_on,amount,entered_by) VALUES(?, '2026-02-02', ?, ?)`
	_, err := s.DB().Exec(insert, head, money.MaxAmount+1, u.ID)
	err = classify(err)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), money.FormatPaise(money.MaxAmount)) {
		t.Fatalf("row over the maximum: %v", err)
	}
	// Positive control: an amount at the maximum is accepted.
	if _, err := s.DB().Exec(insert, head, money.MaxAmount, u.ID); err != nil {
		t.Fatalf("amount at the maximum refused: %v", err)
	}
	execSQL(t, s, `UPDATE financial_totals SET total=? WHERE tbl='payments'`, maxTableTotal)
	_, err = s.DB().Exec(insert, head, 1, u.ID)
	err = classify(err)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "administrator") || strings.Contains(err.Error(), "financial limit exceeded") {
		t.Fatalf("table total over the cap: %v", err)
	}
}

// R2-1: request creation is throttled to 30 per user per rolling 10 minutes,
// refused with a sentence. Re-raising counts as creating. Other users and
// requests older than the window are not affected.
func TestR2CapsRequestCreationThrottle(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	in := w.reimbursement(w.def.ID)
	rejected := w.rejected(t, in)
	for i := 1; i < requestCreateLimit; i++ {
		if _, err := w.s.CreateRequest(ctx, w.requester, in); err != nil {
			t.Fatalf("request %d of %d refused: %v", i+1, requestCreateLimit, err)
		}
	}
	_, err := w.s.CreateRequest(ctx, w.requester, in)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), fmt.Sprintf("%d requests in the last 10 minutes", requestCreateLimit)) {
		t.Fatalf("request %d: want the throttle sentence, got %v", requestCreateLimit+1, err)
	}
	if _, _, err := w.s.ReraiseRequest(ctx, w.requester, rejected, 0, ""); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "10 minutes") {
		t.Fatalf("re-raise past the throttle: %v", err)
	}
	// Positive controls: someone else may still raise a request, and once the
	// oldest requests leave the window the requester may raise again.
	other := in
	other.ManagerID = w.def.ID
	if _, err := w.s.CreateRequest(ctx, w.other, other); err != nil {
		t.Fatalf("another user throttled: %v", err)
	}
	execSQL(t, w.s, `UPDATE payment_requests SET created_at=datetime('now','-11 minutes') WHERE requester_id=?`, w.requester.ID)
	if _, err := w.s.CreateRequest(ctx, w.requester, in); err != nil {
		t.Fatalf("throttle did not reopen after the window: %v", err)
	}
	if _, _, err := w.s.ReraiseRequest(ctx, w.requester, rejected, 0, ""); err != nil {
		t.Fatalf("re-raise after the window: %v", err)
	}
}

// The throttle reads the requester's recent rows off an index, not every
// request they ever raised.
func TestR2CapsThrottleUsesAnIndex(t *testing.T) {
	s := newTestStore(t)
	plan := r2CapsQueryPlan(t, s, requestCreateRateSQL, 1, "2000-01-01 00:00:00")
	if !strings.Contains(plan, "idx_requests_requester_created") {
		t.Fatalf("throttle count plan: %s", plan)
	}
}

// SetRequestCreateLimit moves the throttle, as the test suites' servers do.
func TestR2CapsRequestCreateLimitCanBeRaised(t *testing.T) {
	w := newRoutingWorld(t)
	w.s.SetRequestCreateLimit(2)
	in := w.reimbursement(w.def.ID)
	for range 2 {
		if _, err := w.s.CreateRequest(t.Context(), w.requester, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.s.CreateRequest(t.Context(), w.requester, in); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "2 requests in the last 10 minutes") {
		t.Fatalf("third request under a limit of 2: %v", err)
	}
	w.s.SetRequestCreateLimit(3)
	if _, err := w.s.CreateRequest(t.Context(), w.requester, in); err != nil {
		t.Fatalf("raised limit not applied: %v", err)
	}
}

// r2CapsQueryPlan returns the EXPLAIN QUERY PLAN details of query, joined.
func r2CapsQueryPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var parts []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, detail)
	}
	return strings.Join(parts, "; ")
}
