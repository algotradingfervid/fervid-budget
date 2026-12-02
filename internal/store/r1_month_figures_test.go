package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// PERF-06: Grid matches a month as a paid_on range and ListMonthPlans works out
// every month's figures in one grouped query. The figures must be exactly the
// ones the old code produced, which matched the month with substr(paid_on,1,7)
// and ran Grid once per month. oldGridRows and oldMonths below are that old SQL,
// kept verbatim as the reference.

// oldGridRow is one row of the old Grid query: the head, its budget and actual.
type oldGridRow struct {
	HeadID         int64
	Budget, Actual int64
}

// oldGridRows runs the pre-PERF-06 Grid query for month.
func oldGridRows(t *testing.T, s *Store, month string) []oldGridRow {
	t.Helper()
	rows, err := s.DB().Query(`WITH spend(head_id,amount) AS (
			SELECT py.head_id, CASE WHEN py.voided_at IS NULL THEN py.amount ELSE 0 END
			FROM payments py LEFT JOIN payment_requests pr ON pr.id=py.request_id
			WHERE py.head_id IS NOT NULL AND substr(py.paid_on,1,7)=? AND COALESCE(pr.treatment,'') <> 'recoverable'
				AND NOT EXISTS(SELECT 1 FROM payment_splits sx WHERE sx.payment_id=py.id)
			UNION ALL
			SELECT ps.head_id, CASE WHEN py.voided_at IS NULL THEN ps.amount ELSE 0 END
			FROM payment_splits ps JOIN payments py ON py.id=ps.payment_id LEFT JOIN payment_requests pr ON pr.id=py.request_id
			WHERE substr(py.paid_on,1,7)=? AND COALESCE(pr.treatment,'') <> 'recoverable'),
		head_spend AS (SELECT head_id, SUM(amount) AS actual FROM spend GROUP BY head_id)
		SELECT h.id,COALESCE(b.amount,0),COALESCE(hs.actual,0)
		FROM heads h JOIN projects p ON p.id=h.project_id
		LEFT JOIN budgets b ON b.head_id=h.id AND b.month=?
		LEFT JOIN head_spend hs ON hs.head_id=h.id
		WHERE (h.active=1 AND p.active=1) OR b.id IS NOT NULL OR hs.head_id IS NOT NULL
		ORDER BY p.sort_order,p.name,h.sort_order,h.name`, month, month, month)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []oldGridRow
	for rows.Next() {
		var r oldGridRow
		if err := rows.Scan(&r.HeadID, &r.Budget, &r.Actual); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// oldMonths is the pre-PERF-06 list of months on the monthly plans screen.
func oldMonths(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT month FROM budget_months UNION SELECT month FROM budgets
		UNION SELECT substr(paid_on,1,7) FROM payments UNION SELECT month FROM month_locks ORDER BY 1 DESC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// figuresFixture builds a store whose months exercise every rule the grid
// figures follow: voided payments, a recoverable deposit and its recovery, an
// instalment paid over two months, a split statutory payment, a payment with
// no head, payments on both sides of month and year boundaries, retired heads
// and a retired project with only a budget or only a voided payment, and a
// month that has nothing but a lock.
func figuresFixture(t *testing.T) *Store {
	t.Helper()
	s, u, rent, recoverable := recoveryFixture(t) // recoverable deposit paid 2026-01-02
	ctx := context.Background()
	if _, err := s.RecordRecovery(ctx, u, recoverable, recoveryInput("r1-month-recovery", 200000)); err != nil {
		t.Fatal(err)
	}
	cement := seedHead(t, s, "Site", "Cement")
	steel := seedHead(t, s, "Site B", "Steel")
	oldHead := seedHead(t, s, "Retired", "Old head")
	oldProjectHead := seedHead(t, s, "Closed project", "Fuel")
	voidedOnly := seedHead(t, s, "Voided", "Only void")

	for _, b := range []struct {
		head   int64
		month  string
		amount int64
	}{
		{rent, "2025-12", 500000}, {rent, "2026-01", 600000}, {cement, "2026-01", 300000},
		{oldHead, "2026-01", 90000}, {oldProjectHead, "2026-02", 25000}, {steel, "2026-02", 100},
	} {
		if err := draftSetBudget(s, ctx, u, b.head, b.month, b.amount); err != nil {
			t.Fatal(err)
		}
	}
	draftPublishAll(t, s)
	pay := func(head any, paidOn string, amount int64, voided bool, request any) int64 {
		t.Helper()
		res, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,voided_at,voided_by,void_reason)
			VALUES(?,?,?,?,?,?,CASE WHEN ? THEN CURRENT_TIMESTAMP END,CASE WHEN ? THEN ? END,CASE WHEN ? THEN 'test' END)`,
			head, paidOn, amount, "Payee", u.ID, request, voided, voided, u.ID, voided)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	// Month and year boundaries.
	pay(rent, "2025-12-31", 11000, false, nil)
	pay(rent, "2026-01-01", 12000, false, nil)
	pay(rent, "2026-01-31", 13000, false, nil)
	pay(rent, "2026-02-01", 14000, false, nil)
	// Voided payments: on an open head, and the only activity of a head later retired.
	pay(cement, "2026-01-15", 999999, true, nil)
	pay(voidedOnly, "2026-02-10", 55555, true, nil)
	pay(cement, "2026-01-16", 40000, false, nil)
	// An instalment request paid over two months.
	requester, managerID := requestParty(t, s)
	inst := seedApprovedRequest(t, s, 901, requester.ID, managerID, cement, 100000, 100000)
	pay(cement, "2026-01-20", 30000, false, inst)
	pay(cement, "2026-02-03", 70000, false, inst)
	// A second deposit on the recoverable request, and a payment with no head.
	payRecoverable(t, s, u, rent, recoverable, "2026-02-05", 1000)
	pay(nil, "2026-02-06", 77000, false, nil)
	// A split statutory payment: its lines charge Steel and the old head, not Rent.
	split := pay(rent, "2026-02-07", 50000, false, nil)
	voidedSplit := pay(rent, "2026-02-08", 8000, true, nil)
	for _, l := range []struct{ payment, head, amount int64 }{{split, steel, 20000}, {split, oldHead, 30000}, {voidedSplit, steel, 8000}} {
		if _, err := s.DB().Exec(`INSERT INTO payment_splits(payment_id,head_id,amount) VALUES(?,?,?)`, l.payment, l.head, l.amount); err != nil {
			t.Fatal(err)
		}
	}
	// Retire a head and a whole project after their history was written.
	if _, err := s.DB().Exec(`UPDATE heads SET active=0 WHERE id IN (?,?)`, oldHead, voidedOnly); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE projects SET active=0 WHERE id=(SELECT project_id FROM heads WHERE id=?)`, oldProjectHead); err != nil {
		t.Fatal(err)
	}
	if err := s.LockMonth(ctx, u, "2026-01", "closed"); err != nil {
		t.Fatal(err)
	}
	if err := s.LockMonth(ctx, u, "2027-05", "lock only"); err != nil {
		t.Fatal(err)
	}
	// The heads existed before the months were locked, as real time would
	// have it: the setup runs within one second, and a head counts in a
	// locked month only if it went live strictly before the lock (N7).
	if _, err := s.DB().Exec(`UPDATE heads SET created_at=datetime('now','-1 minute')`); err != nil {
		t.Fatal(err)
	}
	return s
}

// requestParty seeds a requester and a manager whose addresses do not clash
// with the recovery fixture's actor.
func requestParty(t *testing.T, s *Store) (requester User, managerID int64) {
	t.Helper()
	requester = seedUser(t, s, "r1-requester@example.com", "R1 Requester", "data_entry")
	return requester, seedUser(t, s, "r1-manager@example.com", "R1 Manager", "admin").ID
}

func TestR1MonthPlansAndGridMatchTheOldPerMonthFigures(t *testing.T) {
	s := figuresFixture(t)
	ctx := context.Background()
	plans, _, _, err := s.ListMonthPlans(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var months []string
	for _, p := range plans {
		months = append(months, p.Month)
	}
	if want := oldMonths(t, s); !reflect.DeepEqual(months, want) {
		t.Fatalf("months %v, want %v", months, want)
	}
	for _, p := range plans {
		old := oldGridRows(t, s, p.Month)
		var budget, actual int64
		for _, r := range old {
			budget += r.Budget
			actual += r.Actual
		}
		if p.Budget != budget || p.Actual != actual || p.Variance != budget-actual || p.HeadCount != len(old) {
			t.Errorf("%s plan budget %d actual %d variance %d heads %d; old figures %d %d %d %d",
				p.Month, p.Budget, p.Actual, p.Variance, p.HeadCount, budget, actual, budget-actual, len(old))
		}
		grid, err := s.Grid(ctx, p.Month, "", "")
		if err != nil {
			t.Fatal(err)
		}
		var got []oldGridRow
		for _, r := range grid.Rows {
			got = append(got, oldGridRow{r.HeadID, r.Budget, r.Actual})
			b, a, err := s.HeadMonthFigures(ctx, r.HeadID, p.Month)
			if err != nil || b != r.Budget || a != r.Actual {
				t.Errorf("%s head %d HeadMonthFigures %d %d %v; grid %d %d", p.Month, r.HeadID, b, a, err, r.Budget, r.Actual)
			}
		}
		if !reflect.DeepEqual(got, old) {
			t.Errorf("%s grid rows\n got %v\nwant %v", p.Month, got, old)
		}
		if grid.Total.Budget != budget || grid.Total.Actual != actual {
			t.Errorf("%s grid total %d %d, want %d %d", p.Month, grid.Total.Budget, grid.Total.Actual, budget, actual)
		}
	}
	// The fixture really reaches the cases: the boundary payments land in
	// their own months, the recoverable and voided payments charge nothing, and
	// the split charges its lines rather than Rent.
	byMonth := map[string]MonthPlan{}
	for _, p := range plans {
		byMonth[p.Month] = p
	}
	for month, want := range map[string]int64{
		"2025-12": 11000,
		"2026-01": 12000 + 13000 + 40000 + 30000,
		"2026-02": 14000 + 70000 + 20000 + 30000,
	} {
		if got := byMonth[month].Actual; got != want {
			t.Errorf("%s actual %d, want %d", month, got, want)
		}
	}
	if p := byMonth["2027-05"]; !p.LockOnly || !p.Locked || p.Actual != 0 || p.Budget != 0 {
		t.Errorf("lock-only month %+v", p)
	}
	if byMonth["2026-01"].LockOnly {
		t.Error("a locked month with a plan is not lock-only")
	}
	// Retired heads appear only in months where they have a budget or a payment
	// (voided included), so the head count differs between months.
	if byMonth["2026-02"].HeadCount == byMonth["2025-12"].HeadCount {
		t.Errorf("head counts did not vary: %d", byMonth["2026-02"].HeadCount)
	}
}

// The filters wrapped round spendRowsSQL reach both branches of its UNION ALL,
// so no branch reads every payment. Grid's month range goes through
// idx_payments_paid_on; HeadMonthFigures may prefer the head index, which
// SQLite chooses there, as long as no branch scans payments or splits.
func TestR1MonthSpendRangeUsesThePaidOnIndex(t *testing.T) {
	s := figuresFixture(t)
	for _, c := range []struct {
		name, query, index string
		args               []any
	}{
		{"grid", `WITH spend AS (` + spendRowsSQL + `) SELECT head_id, SUM(amount) FROM spend WHERE paid_on>=? AND paid_on<? GROUP BY head_id`,
			"idx_payments_paid_on", []any{"2026-01", "2026-02"}},
		{"head", `SELECT SUM(amount) FROM (` + spendRowsSQL + `) WHERE head_id=? AND paid_on>=? AND paid_on<?`,
			"", []any{int64(1), "2026-01", "2026-02"}},
	} {
		name, query, args := c.name, c.query, c.args
		rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "UNION ALL") || strings.Contains(joined, "SCAN py") || strings.Contains(joined, "SCAN ps") ||
			(c.index != "" && strings.Count(joined, c.index) < 2) {
			t.Errorf("%s: a branch reads every payment or skips %q:\n%s", name, c.index, joined)
		}
	}
}

// Report is Grid per month, so its rows over the fixture match the old figures.
func TestR1MonthReportMatchesTheOldFigures(t *testing.T) {
	s := figuresFixture(t)
	rows, err := s.Report(context.Background(), "2025-12", "2026-02", "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		got = append(got, fmt.Sprint(r.Period, r.HeadID, r.Budget, r.Actual))
	}
	var want []string
	for _, month := range []string{"2025-12", "2026-01", "2026-02"} {
		for _, r := range oldGridRows(t, s, month) {
			want = append(want, fmt.Sprint(month, r.HeadID, r.Budget, r.Actual))
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("report\n got %v\nwant %v", got, want)
	}
}

// QUA-06: a month lock that cannot be read is an error on the grid, not an
// open month.
func TestR1MonthGridFailsClosedWhenTheLockCannotBeRead(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Grid(ctx, "2026-01", "", ""); err != nil {
		t.Fatalf("positive control: %v", err)
	}
	if _, err := s.DB().Exec(`ALTER TABLE month_locks RENAME TO month_locks_gone`); err != nil {
		t.Fatal(err)
	}
	if g, err := s.Grid(ctx, "2026-01", "", ""); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("unreadable lock: grid %+v err %v", g.Locked, err)
	}
}
