package store

import (
	"context"
	"fervidbudget/internal/money"
	"fmt"
	"strings"
	"testing"
)

// PERF-07 / QUA-06 / R1-14: the money cap stays in the database, keeps a
// running total per table instead of re-adding the table on every row, and
// takes its row limit from money.MaxAmount.

// installOldFinancialLimits puts back the pre-R1-14 triggers, verbatim, so a
// test can compare what they refuse with what the new ones refuse.
func installOldFinancialLimits(t *testing.T, s *Store) {
	t.Helper()
	for _, table := range financialTables {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err := s.DB().Exec(fmt.Sprintf(`DROP TRIGGER IF EXISTS security_limit_%s_%s`, table, op)); err != nil {
				t.Fatal(err)
			}
		}
		for _, op := range []string{"INSERT", "UPDATE"} {
			statement := fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS security_limit_%s_%s AFTER %s ON %s BEGIN SELECT CASE WHEN NEW.amount<0 OR NEW.amount>100000000000 OR (SELECT TOTAL(amount) FROM %s)>900000000000000 THEN RAISE(ABORT,'financial limit exceeded') END; END`, table, op, op, table, table)
			if _, err := s.DB().Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// dropLimitTriggers removes every limit trigger, as the load-test seed does
// before a bulk load.
func dropLimitTriggers(t *testing.T, s *Store) {
	t.Helper()
	for _, table := range financialTables {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err := s.DB().Exec(fmt.Sprintf(`DROP TRIGGER IF EXISTS security_limit_%s_%s`, table, op)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// requireTotalsMatchTables fails unless every running total equals its table's sum.
func requireTotalsMatchTables(t *testing.T, s *Store) {
	t.Helper()
	for _, table := range financialTables {
		var kept, actual float64
		if err := s.DB().QueryRow(fmt.Sprintf(`SELECT (SELECT total FROM financial_totals WHERE tbl=?), TOTAL(amount) FROM %s`, table), table).Scan(&kept, &actual); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if kept != actual {
			t.Errorf("%s running total %.0f, table sums to %.0f", table, kept, actual)
		}
	}
}

// r1OldTableCapShortfall is how far R2-1 moved the table cap up from the old
// triggers' 9e14 paise.
const r1OldTableCapShortfall = maxTableTotal - 900_000_000_000_000

func TestR1MonthLimitTriggersRefuseExactlyWhatTheOldOnesRefused(t *testing.T) {
	stores := map[string]*Store{"old": newTestStore(t), "new": newTestStore(t)}
	installOldFinancialLimits(t, stores["old"])
	max := money.MaxAmount
	var log []string
	for _, name := range []string{"old", "new"} {
		s := stores[name]
		u, head := seedActorAndHead(t, s)
		var outcomes []string
		run := func(label, query string, args ...any) {
			_, err := s.DB().Exec(query, args...)
			outcomes = append(outcomes, fmt.Sprintf("%s=%v", label, err == nil))
		}
		insert := `INSERT INTO payments(head_id,paid_on,amount,entered_by) VALUES(?, '2026-01-05', ?, ?)`
		run("small", insert, head, 100, u.ID)
		run("negative", insert, head, -1, u.ID)
		run("at max", insert, head, max, u.ID)
		run("over max", insert, head, max+1, u.ID)
		run("overflow", `UPDATE payments SET amount=9223372036854775807 WHERE id=(SELECT MIN(id) FROM payments)`)
		run("text", `UPDATE payments SET amount='abc' WHERE id=(SELECT MIN(id) FROM payments)`)
		// Bulk load to one MaxAmount short of the table cap, with the triggers
		// off, as the load-test seed does; then put the limits back.
		dropLimitTriggers(t, s)
		run("bulk", `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<8998)
			INSERT INTO payments(head_id,paid_on,amount,entered_by) SELECT ?, '2026-02-01', ?, ? FROM n`, head, max, u.ID)
		if name == "old" {
			installOldFinancialLimits(t, s)
		} else if err := installFinancialLimits(s.DB()); err != nil {
			t.Fatal(err)
		} else {
			// R2-1 raised the table cap far past the old 9e14. Start the
			// running total the same distance below the new cap as the
			// bulk load is below the old one, so both refuse at the same row.
			execSQL(t, s, `UPDATE financial_totals SET total=total+? WHERE tbl='payments'`, r1OldTableCapShortfall)
		}
		run("over table cap", insert, head, max, u.ID)
		run("under table cap", insert, head, 1000, u.ID)
		run("multi-row over cap", `UPDATE payments SET amount=? WHERE id IN (SELECT id FROM payments WHERE amount<=1000)`, max)
		run("intermediate over cap", `UPDATE payments SET amount=CASE WHEN amount=100 THEN ? ELSE 0 END WHERE id IN (SELECT id FROM payments WHERE amount<=1000)`, max)
		run("non-amount column", `UPDATE payments SET remarks='checked' WHERE id<=10`)
		run("delete", `DELETE FROM payments WHERE id=(SELECT MAX(id) FROM payments WHERE amount=?)`, max)
		run("insert after delete", insert, head, max, u.ID)
		run("over cap again", insert, head, max, u.ID)
		var rows int
		var sum float64
		if err := s.DB().QueryRow(`SELECT COUNT(*), TOTAL(amount) FROM payments`).Scan(&rows, &sum); err != nil {
			t.Fatal(err)
		}
		outcomes = append(outcomes, fmt.Sprintf("rows=%d sum=%.0f", rows, sum))
		log = append(log, strings.Join(outcomes, " "))
	}
	if log[0] != log[1] {
		t.Fatalf("old and new limits differ\n old %s\n new %s", log[0], log[1])
	}
	execSQL(t, stores["new"], `UPDATE financial_totals SET total=total-? WHERE tbl='payments'`, r1OldTableCapShortfall)
	for _, want := range []string{"small=true", "negative=false", "at max=true", "over max=false", "overflow=false", "text=false",
		"over table cap=false", "under table cap=true", "multi-row over cap=false", "intermediate over cap=false",
		"non-amount column=true", "delete=true", "insert after delete=true", "over cap again=false"} {
		if !strings.Contains(log[1], want) {
			t.Errorf("want %s in %s", want, log[1])
		}
	}
	requireTotalsMatchTables(t, stores["new"])
}

// Every financial table refuses a row outside 0..money.MaxAmount at the
// database, and accepts one at exactly money.MaxAmount.
func TestR1MonthLimitTriggersUseMaxAmountOnEveryTable(t *testing.T) {
	s := figuresFixture(t)
	if _, err := s.DB().Exec(`INSERT INTO budget_lines(budget_id,description,amount,sort_order) SELECT MIN(id),'Line',100,0 FROM budgets`); err != nil {
		t.Fatal(err)
	}
	for _, table := range financialTables {
		// Recovery history is append-only, so it is tested by insert; every
		// other table by updating an existing row.
		write := fmt.Sprintf(`UPDATE %s SET amount=? WHERE rowid=(SELECT MIN(rowid) FROM %s)`, table, table)
		if table == "recovery_events" {
			write = `INSERT INTO recovery_events(request_id,kind,amount,occurred_on,reference,note,actor_id,actor_name,token)
				SELECT request_id,kind,?,occurred_on,reference,note,actor_id,actor_name,'r1-'||random() FROM recovery_events LIMIT 1`
		}
		res, err := s.DB().Exec(write, money.MaxAmount)
		if err != nil {
			t.Fatalf("%s at money.MaxAmount: %v", table, err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("%s has no row to test", table)
		}
		if _, err := s.DB().Exec(write, money.MaxAmount+1); err == nil || !strings.Contains(err.Error(), "financial limit exceeded") {
			t.Errorf("%s accepted money.MaxAmount+1: %v", table, err)
		}
		// Some tables also refuse a negative amount with a CHECK of their own.
		if _, err := s.DB().Exec(write, -1); err == nil {
			t.Errorf("%s accepted -1", table)
		}
	}
	requireTotalsMatchTables(t, s)
}

// The running totals follow every write the app makes (inserts, updates,
// deletes, voids), and a re-open recounts rows written with the triggers off.
func TestR1MonthRunningTotalsFollowWritesAndRecountOnOpen(t *testing.T) {
	s := figuresFixture(t)
	ctx := context.Background()
	requireTotalsMatchTables(t, s)
	u, err := s.UserByID(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s, ctx, u, 1, "2026-03", 123456); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`DELETE FROM budgets WHERE month='2026-03'`); err != nil {
		t.Fatal(err)
	}
	requireTotalsMatchTables(t, s)
	dropLimitTriggers(t, s)
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,entered_by) VALUES(1,'2026-03-01',5000,1)`); err != nil {
		t.Fatal(err)
	}
	if err := installFinancialLimits(s.DB()); err != nil {
		t.Fatal(err)
	}
	requireTotalsMatchTables(t, s)
}

// INSERT OR REPLACE over-counts the running total (the replaced row's delete
// fires no trigger), which only makes the cap stricter, and the next Open
// recounts it. Pins the behaviour installFinancialLimits documents.
func TestR1MonthReplaceOverCountsUntilTheNextOpen(t *testing.T) {
	s := figuresFixture(t)
	var id, amount int64
	if err := s.DB().QueryRow(`SELECT id, amount FROM budgets ORDER BY id LIMIT 1`).Scan(&id, &amount); err != nil {
		t.Fatal(err)
	}
	var before float64
	if err := s.DB().QueryRow(`SELECT total FROM financial_totals WHERE tbl='budgets'`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT OR REPLACE INTO budgets(id,head_id,month,amount) SELECT id,head_id,month,amount FROM budgets WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	var after float64
	if err := s.DB().QueryRow(`SELECT total FROM financial_totals WHERE tbl='budgets'`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before+float64(amount) {
		t.Fatalf("running total after REPLACE %.0f, want the over-count %.0f", after, before+float64(amount))
	}
	if err := installFinancialLimits(s.DB()); err != nil {
		t.Fatal(err)
	}
	requireTotalsMatchTables(t, s)
}

// Migration v25 replaces the whole-table triggers on an existing database,
// counts the totals from the rows already there and changes no row.
func TestR1MonthMigrationV25RebuildsTriggersAndCountsExistingTotals(t *testing.T) {
	s := figuresFixture(t)
	// Put the database back to its v22 shape: old triggers, no running totals.
	installOldFinancialLimits(t, s)
	if _, err := s.DB().Exec(`DROP TABLE financial_totals`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`PRAGMA user_version = 22`); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		var out []string
		for _, table := range financialTables {
			var n int
			var sum float64
			if err := s.DB().QueryRow(fmt.Sprintf(`SELECT COUNT(*), TOTAL(amount) FROM %s`, table)).Scan(&n, &sum); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s:%d:%.0f", table, n, sum))
		}
		return strings.Join(out, " ")
	}
	before := snapshot()
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := s.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != migrations[len(migrations)-1].Version {
		t.Fatalf("user_version %d %v, want the latest migration", version, err)
	}
	if after := snapshot(); after != before {
		t.Fatalf("migration changed rows\n before %s\n after  %s", before, after)
	}
	requireTotalsMatchTables(t, s)
	var wholeTable int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name LIKE 'security_limit_%' AND sql LIKE '%TOTAL(amount)%'`).Scan(&wholeTable); err != nil {
		t.Fatal(err)
	}
	if wholeTable != 0 {
		t.Fatalf("%d triggers still re-total a whole table", wholeTable)
	}
	var triggers int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name LIKE 'security_limit_%'`).Scan(&triggers); err != nil {
		t.Fatal(err)
	}
	if triggers != 3*len(financialTables) {
		t.Fatalf("%d limit triggers, want %d", triggers, 3*len(financialTables))
	}
	// Migrating again is a no-op.
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}
	requireTotalsMatchTables(t, s)
}
