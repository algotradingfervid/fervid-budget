package store

import (
	"context"
	"testing"
)

// HeadMonthFigures agrees with the variance grid for every head: plain,
// voided and split payments count the same way in both.
func TestHeadMonthFiguresMatchTheGrid(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if _, err := s.Seed(ctx, SeedOptions{AdminEmail: "admin@fervid.local", AdminPassword: "TestAdmin12345", Month: "2026-11"}); err != nil {
		t.Fatal(err)
	}
	admin, err := s.UserByEmail(ctx, "admin@fervid.local")
	if err != nil {
		t.Fatal(err)
	}
	var a, b int64
	if err := s.DB().QueryRow(`SELECT MIN(id), MAX(id) FROM heads`).Scan(&a, &b); err != nil {
		t.Fatal(err)
	}
	pay := func(head any, amount int64, voided bool) int64 {
		t.Helper()
		q := `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`
		if voided {
			q = `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,voided_at,voided_by,void_reason) VALUES(?,?,?,?,?,CURRENT_TIMESTAMP,1,'typo')`
		}
		res, err := s.DB().Exec(q, head, "2026-11-05", amount, "Payee", admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	pay(a, 500000, false)
	pay(a, 900000, true)
	split := pay(a, 300000, false)
	for _, line := range [][2]int64{{a, 100000}, {b, 200000}} {
		if _, err := s.DB().Exec(`INSERT INTO payment_splits(payment_id,head_id,amount) VALUES(?,?,?)`, split, line[0], line[1]); err != nil {
			t.Fatal(err)
		}
	}
	grid, err := s.Grid(ctx, "2026-11", "", "")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, row := range grid.Rows {
		budget, actual, err := s.HeadMonthFigures(ctx, row.HeadID, "2026-11")
		if err != nil {
			t.Fatal(err)
		}
		if budget != row.Budget || actual != row.Actual {
			t.Errorf("head %d: HeadMonthFigures = %d/%d, grid = %d/%d", row.HeadID, budget, actual, row.Budget, row.Actual)
		}
		if row.HeadID == a && actual != 600000 {
			t.Errorf("head %d actual = %d, want 600000 (500000 plain + 100000 split line)", a, actual)
		}
		if row.Budget > 0 {
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no head had a budget, so the budget side was never compared")
	}
}
