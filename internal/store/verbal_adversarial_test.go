package store

// Adversarial tests for CR-01 (paid on verbal approval): a real v20 database
// migrated to v21, write races between the new actions and the old ones, every
// new action against every status, scope and identity, server-local days, the
// money after the whole flow, and the audit trail it leaves.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------- helpers

// advRowSnapshot is every column of one payment_requests row, printed, so a
// refusal can be shown to have changed nothing at all.
func advRowSnapshot(t *testing.T, s *Store, id int64) string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT * FROM payment_requests WHERE id=?`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatalf("request %d missing", id)
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i, c := range cols {
		fmt.Fprintf(&b, "%s=%v;", c, vals[i])
	}
	return b.String()
}

// advAuditCount is the number of audit rows on a request.
func advAuditCount(t *testing.T, s *Store, id int64) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='payment_request' AND entity_id=?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// advActions lists a request's audit actions oldest first.
func advActions(t *testing.T, s *Store, id int64) []string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT action FROM audit_log WHERE entity_type='payment_request' AND entity_id=? ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

// advRace runs fns at the same instant and returns their errors in order.
func advRace(fns ...func() error) []error {
	start := make(chan struct{})
	errs := make([]error, len(fns))
	var wg sync.WaitGroup
	for i, fn := range fns {
		wg.Add(1)
		go func(i int, fn func() error) {
			defer wg.Done()
			<-start
			errs[i] = fn()
		}(i, fn)
	}
	close(start)
	wg.Wait()
	return errs
}

// advRefusal reports whether err is one of the store's ordinary refusals.
func advRefusal(err error) bool {
	return errors.Is(err, ErrForbidden) || errors.Is(err, ErrValidation) || errors.Is(err, ErrRequestRaced)
}

// advAssertWritable proves the database is not wedged after a race: a write
// transaction must begin and commit within a few seconds.
func advAssertWritable(t *testing.T, s *Store) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		t.Fatalf("database wedged after the race: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET updated_at=updated_at WHERE id=0`); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit after the race: %v", err)
	}
}

// advIntegrity runs PRAGMA foreign_key_check and integrity_check.
func advIntegrity(t *testing.T, s *Store) {
	t.Helper()
	rows, err := s.DB().Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		var table string
		var rowid, parent, fkid any
		_ = rows.Scan(&table, &rowid, &parent, &fkid)
		rows.Close()
		t.Fatalf("foreign_key_check: %s row %v -> %v", table, rowid, parent)
	}
	rows.Close()
	var ok string
	if err := s.DB().QueryRow(`PRAGMA integrity_check`).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	if ok != "ok" {
		t.Fatalf("integrity_check = %q", ok)
	}
}

// advVerbalReady plants a pending urgent request, submitted five days ago,
// with the requester's verbal approval from three days ago, and the head on
// payments so the budget grid sees them.
func advVerbalReady(t *testing.T, s *Store, p verbalParty, seq int, amount int64) int64 {
	t.Helper()
	extra := requesterVerbal(p.requester.ID)
	extra["amount"] = amount
	return seedUrgentPending(t, s, seq, p.requester.ID, p.manager.ID, p.headID, extra)
}

func advPay(paidOn string, amount int64) PaymentInput {
	return PaymentInput{PaidOn: paidOn, Amount: amount, PaymentMode: "neft", ReferenceNo: "UTR-ADV-" + paidOn}
}

// ---------------------------------------------------------------- 1. migration

// A database built by the v1..v20 migrations, holding requests in several
// statuses, payments and an administrator's role edits, upgraded to v21: the
// new columns arrive with their defaults on every old row, pay_verbal goes
// only to the system Accounts and Admin roles, every other grant survives, the
// two rules are seeded once, the database is consistent, nothing historical
// becomes "approval to record", and running v21 again changes nothing.
func TestAdvMigrationUpgradesARealV20Database(t *testing.T) {
	ctx := context.Background()
	saved := migrations
	if saved[19].Version != 20 || saved[20].Version != 21 {
		t.Fatalf("migration list changed shape: v%d, v%d", saved[19].Version, saved[20].Version)
	}
	migrations = saved[:20]
	t.Cleanup(func() { migrations = saved })
	s := newTestStore(t)

	var version int
	if err := s.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 20 {
		t.Fatalf("user_version = %d, %v; want 20", version, err)
	}
	if has, err := columnExistsDB(s, "payment_requests", "verbal_how"); err != nil || has {
		t.Fatalf("v20 database already has verbal_how (%v)", err)
	}
	// systemRoleDefaults is today's list, so v1 seeded pay_verbal; an installed
	// v20 database never had it.
	if _, err := s.DB().Exec(`DELETE FROM role_permissions WHERE resource='payment' AND action='pay_verbal'`); err != nil {
		t.Fatal(err)
	}

	// Realistic data, written with SQL only: the store's request reader already
	// expects the v21 columns.
	requester := seedUser(t, s, "req@example.com", "Rhea Requester", "data_entry")
	manager := seedUser(t, s, "mgr@example.com", "Manav Manager", "admin")
	acc := seedUser(t, s, "acc@example.com", "Priya Accounts", "data_entry")
	headID := seedHead(t, s, "Operations", "Rent")
	base := func(seq int, status string, extra requestRow) int64 {
		row := requestRow{
			"number": fmt.Sprintf("PR-2026-%06d", seq), "status": status, "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(500000),
			"purpose": "Office rent", "vendor_payee": "Acme Landlord", "urgent": seq % 2,
			"requester_id": requester.ID, "manager_id": manager.ID, "submitted_at": "2026-10-01 10:00:00",
		}
		for k, v := range extra {
			row[k] = v
		}
		return insertRequestRow(t, s, row)
	}
	approvedCols := requestRow{"approved_amount": int64(500000), "approved_by": manager.ID, "approved_at": "2026-10-02 10:00:00"}
	with := func(a, b requestRow) requestRow {
		out := requestRow{}
		for k, v := range a {
			out[k] = v
		}
		for k, v := range b {
			out[k] = v
		}
		return out
	}
	ids := []int64{
		base(1, "pending", nil),
		base(2, "returned", requestRow{"decision_reason": "attach the invoice"}),
		base(3, "approved", approvedCols),
		base(4, "processing", with(approvedCols, requestRow{"processing_by": acc.ID, "processing_at": "2026-10-03 10:00:00"})),
		base(5, "completed", with(approvedCols, requestRow{"processing_by": acc.ID, "processing_at": "2026-10-03 10:00:00"})),
		base(6, "cancelled", requestRow{"cancel_reason": "duplicate"}),
		base(7, "partial_review", with(approvedCols, requestRow{"processing_by": acc.ID})),
		base(8, "rejected", requestRow{"decision_reason": "not budgeted"}),
	}
	for _, p := range []struct {
		req        int64
		amount     int64
		settlement string
	}{{ids[4], 500000, "settled"}, {ids[6], 300000, "partial"}} {
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,?)`,
			headID, "2026-10-05", p.amount, "Acme Landlord", acc.ID, p.req, p.settlement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`, headID, "2026-10-06", 12345, "Historic", acc.ID); err != nil {
		t.Fatal(err)
	}

	// The administrator's edits: Accounts lost payment:void and gained
	// vendor:view, and a custom role whose name contains "Accounts" exists.
	accounts := systemRoleID(t, s, "Accounts")
	admin := systemRoleID(t, s, "Admin")
	if _, err := s.DB().Exec(`DELETE FROM role_permissions WHERE role_id=? AND resource='payment' AND action='void'`, accounts); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT OR IGNORE INTO role_permissions(role_id,resource,action) VALUES(?,'vendor','view')`, accounts); err != nil {
		t.Fatal(err)
	}
	res, err := s.DB().Exec(`INSERT INTO roles(name,description,is_system) VALUES('Accounts Lead','custom',0)`)
	if err != nil {
		t.Fatal(err)
	}
	lead, _ := res.LastInsertId()
	if _, err := s.DB().Exec(`INSERT INTO role_permissions(role_id,resource,action) VALUES(?,'payment','process')`, lead); err != nil {
		t.Fatal(err)
	}

	grantsDump := func() string {
		rows, err := s.DB().Query(`SELECT role_id,resource,action FROM role_permissions WHERE NOT (resource='payment' AND action='pay_verbal') ORDER BY 1,2,3`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var r int64
			var res, act string
			if err := rows.Scan(&r, &res, &act); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "%d:%s:%s\n", r, res, act)
		}
		return b.String()
	}
	notifDump := func() string {
		rows, err := s.DB().Query(`SELECT event,label,audience,email_enabled,include_requester,include_manager,include_accounts,subject_template,body_template,sort_order FROM notification_settings ORDER BY event`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		var b strings.Builder
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&b, vals...)
		}
		return b.String()
	}
	// An administrator's change to an existing rule must survive too.
	if _, err := s.DB().Exec(`UPDATE notification_settings SET email_enabled=1 WHERE event='request_urgent'`); err != nil {
		t.Fatal(err)
	}
	grantsBefore, notifBefore := grantsDump(), notifDump()
	var notifCountBefore int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM notification_settings`).Scan(&notifCountBefore); err != nil {
		t.Fatal(err)
	}
	snapBefore := map[int64]string{}
	for _, id := range ids {
		snapBefore[id] = advRowSnapshot(t, s, id)
	}

	// Stop at v21: this test is about the v20 -> v21 step, and v22 adds
	// grants and rules of its own (see migrations_v22_test.go).
	migrations = saved[:21]
	if err := migrate(s.DB()); err != nil {
		t.Fatalf("v20 -> v21: %v", err)
	}
	if err := s.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 21 {
		t.Fatalf("user_version = %d, %v; want 21", version, err)
	}

	// Every old row: the new columns hold their defaults, every old column is
	// as it was (the old snapshot is a prefix of the new one).
	for _, id := range ids {
		v := readVerbalRow(t, s, id)
		if v.VerbalHow != "" || v.VerbalOn != "" || v.VerbalNote != "" || v.VerbalRecordedBy.Valid || v.VerbalCheckedBy.Valid ||
			v.PaidOnVerbal != 0 || v.ApprovalRecordedAt.Valid {
			t.Errorf("request %d after v21 = %+v, want the defaults", id, v)
		}
		if after := advRowSnapshot(t, s, id); !strings.HasPrefix(after, snapBefore[id]) {
			t.Errorf("request %d old columns changed:\n before %s\n after  %s", id, snapBefore[id], after)
		}
	}

	// Grants: pay_verbal on exactly the system Accounts and Admin roles.
	rows, err := s.DB().Query(`SELECT role_id FROM role_permissions WHERE resource='payment' AND action='pay_verbal' ORDER BY role_id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for rows.Next() {
		var r int64
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	rows.Close()
	want := []int64{accounts, admin}
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("pay_verbal roles = %v, want %v (Accounts, Admin; not Accounts Lead %d)", got, want, lead)
	}
	if g := grantsDump(); g != grantsBefore {
		t.Fatalf("v21 changed other grants:\nbefore:\n%s\nafter:\n%s", grantsBefore, g)
	}

	// Notification rules: exactly two more, the old ones untouched.
	var notifCount int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM notification_settings`).Scan(&notifCount); err != nil {
		t.Fatal(err)
	}
	if notifCount != notifCountBefore+2 {
		t.Fatalf("notification rules = %d, want %d", notifCount, notifCountBefore+2)
	}
	notifAfter := notifDump()
	for _, line := range strings.Split(strings.TrimSpace(notifBefore), "\n") {
		if !strings.Contains(notifAfter, line) {
			t.Fatalf("v21 changed an existing notification rule: %q", line)
		}
	}
	advIntegrity(t, s)

	// Re-running v21 on the upgraded database is a no-op.
	grantsAfter := grantsDump()
	var payVerbalRows int
	if _, err := s.DB().Exec(`PRAGMA user_version = 20`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatalf("re-running v21: %v", err)
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatalf("migrate at v21: %v", err)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM role_permissions WHERE resource='payment' AND action='pay_verbal'`).Scan(&payVerbalRows); err != nil {
		t.Fatal(err)
	}
	if payVerbalRows != 2 || grantsDump() != grantsAfter || notifDump() != notifAfter {
		t.Fatalf("re-running v21 changed something: pay_verbal rows %d", payVerbalRows)
	}
	for _, id := range ids {
		if v := readVerbalRow(t, s, id); v.PaidOnVerbal != 0 || v.VerbalHow != "" {
			t.Errorf("re-run touched request %d: %+v", id, v)
		}
	}
	advIntegrity(t, s)

	// The store's readers expect the latest schema, so finish the upgrade
	// (v22 onwards) and read the historical rows through them.
	migrations = saved
	if err := migrate(s.DB()); err != nil {
		t.Fatalf("v21 -> latest: %v", err)
	}
	for _, id := range ids {
		r, err := s.Request(ctx, id)
		if err != nil {
			t.Fatalf("Request(%d) after the upgrade: %v", id, err)
		}
		if r.ApprovalToRecord() || r.PaidOnVerbal {
			t.Errorf("historical request %d became approval-to-record", id)
		}
	}
	// No historical request joins the approval-to-record reminder.
	due, err := s.RequestsPendingReminder(ctx, time.Now().AddDate(1, 0, 0), ReminderThresholds{PendingAfterDays: 1, RepeatEveryDays: 1, StaleAfterDays: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range due {
		if r.Status != "pending" {
			t.Errorf("reminder picked up historical %s request %s", r.Status, r.Number)
		}
	}
	advIntegrity(t, s)
}

// columnExistsDB is columnExists outside a migration transaction.
func columnExistsDB(s *Store, table, col string) (bool, error) {
	tx, err := s.DB().Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	return columnExists(tx, table, col)
}

// ---------------------------------------------------------------- 2. concurrency

// Paying on a verbal approval and the approver approving in the app, at the
// same moment: exactly one wins, and the row is wholly one or the other.
func TestAdvRacePayOnVerbalAgainstApprove(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	for i := 1; i <= 8; i++ {
		id := advVerbalReady(t, s, p, i, 500000)
		rev := r2VerbalRevision(t, s, id)
		errs := advRace(
			func() error { return s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, rev, true) },
			func() error { return s.ApproveRequest(ctx, p.manager, id, 500000, "") },
		)
		wins := 0
		for _, err := range errs {
			if err == nil {
				wins++
			} else if !advRefusal(err) {
				t.Fatalf("round %d: loser got %v, want a refusal", i, err)
			}
		}
		if wins != 1 {
			t.Fatalf("round %d: wins = %d (%v), want exactly one", i, wins, errs)
		}
		v := readVerbalRow(t, s, id)
		switch {
		case errs[0] == nil:
			if v.Status != "processing" || v.PaidOnVerbal != 1 || v.ProcessingBy.Int64 != p.accountant.ID || v.ApprovedBy.Int64 != p.manager.ID {
				t.Fatalf("round %d: pay won but row = %+v", i, v)
			}
		default:
			if v.Status != "approved" || v.PaidOnVerbal != 0 || v.ProcessingBy.Valid || v.VerbalCheckedBy.Valid {
				t.Fatalf("round %d: approve won but row = %+v", i, v)
			}
		}
		if n := advAuditCount(t, s, id); n != 1 {
			t.Fatalf("round %d: %d audit rows, want 1 (the winner's)", i, n)
		}
	}
	advAssertWritable(t, s)
}

// Paying on a verbal approval while the requester withdraws.
func TestAdvRacePayOnVerbalAgainstWithdraw(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	for i := 1; i <= 8; i++ {
		id := advVerbalReady(t, s, p, i, 500000)
		rev := r2VerbalRevision(t, s, id)
		errs := advRace(
			func() error { return s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, rev, true) },
			func() error { return s.WithdrawRequest(ctx, p.requester, id) },
		)
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("round %d: errs = %v, want exactly one winner", i, errs)
		}
		for _, err := range errs {
			if err != nil && !advRefusal(err) {
				t.Fatalf("round %d: loser got %v", i, err)
			}
		}
		v := readVerbalRow(t, s, id)
		if errs[0] == nil && (v.Status != "processing" || v.PaidOnVerbal != 1) {
			t.Fatalf("round %d: pay won but row = %+v", i, v)
		}
		if errs[1] == nil && (v.Status != "withdrawn" || v.PaidOnVerbal != 0 || v.ApprovedAm.Valid || v.ProcessingBy.Valid) {
			t.Fatalf("round %d: withdraw won but row = %+v", i, v)
		}
	}
	advAssertWritable(t, s)
}

// MarkUrgent against WithdrawRequest. These are not mutually exclusive: if
// the mark lands first the withdraw still succeeds from pending. So the
// withdraw always wins; the mark either landed before it (its audit row, and
// the withdraw forgot the verbal approval it recorded through the one forget
// helper, a-L08, as its own audit snapshot shows) or was refused (nothing
// written). Either way the withdrawn row holds no verbal approval.
func TestAdvRaceMarkUrgentAgainstWithdraw(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	for i := 1; i <= 8; i++ {
		id := seedUrgentPending(t, s, i, p.requester.ID, p.manager.ID, p.headID, requestRow{"urgent": 0, "urgency_reason": ""})
		errs := advRace(
			func() error {
				_, err := s.MarkUrgent(ctx, p.requester, id, "Generator down", &VerbalApproval{How: "phone", On: localDay(1)}, true)
				return err
			},
			func() error { return s.WithdrawRequest(ctx, p.requester, id) },
		)
		if errs[1] != nil {
			t.Fatalf("round %d: withdraw failed: %v", i, errs[1])
		}
		v := readVerbalRow(t, s, id)
		if v.Status != "withdrawn" {
			t.Fatalf("round %d: status = %s, want withdrawn", i, v.Status)
		}
		actions := advActions(t, s, id)
		if v.VerbalHow != "" || v.VerbalOn != "" || v.VerbalRecordedBy.Valid || v.PaidOnVerbal != 0 {
			t.Fatalf("round %d: withdrawn row keeps a verbal approval: %+v", i, v)
		}
		if errs[0] == nil {
			var before, after string
			if err := s.DB().QueryRow(`SELECT COALESCE(before_json,''), COALESCE(after_json,'') FROM audit_log
				WHERE entity_type='payment_request' AND entity_id=? AND action='withdraw'`, id).Scan(&before, &after); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(actions) != "[mark_urgent withdraw]" || !strings.Contains(before, `"VerbalHow":"phone"`) || !strings.Contains(after, `"VerbalHow":""`) {
				t.Fatalf("round %d: mark landed first but audit = %v, withdraw before %s after %s", i, actions, before, after)
			}
		} else {
			if !advRefusal(errs[0]) || v.VerbalHow != "" || fmt.Sprint(actions) != "[withdraw]" {
				t.Fatalf("round %d: mark refused (%v) but row = %+v, audit = %v", i, errs[0], v, actions)
			}
		}
	}
	advAssertWritable(t, s)
}

// The approver records the same approval twice at once (a double click on two
// devices): one row is written, the other is told it is already recorded.
func TestAdvRaceTwoRecordApprovals(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	for i := 1; i <= 8; i++ {
		id := plantVerbalPaid(t, s, p, i, localDay(1))
		rev := r2VerbalRevision(t, s, id)
		errs := advRace(
			func() error { return s.RecordApproval(ctx, p.manager, id, "", rev, true) },
			func() error { return s.RecordApproval(ctx, p.manager, id, "", rev, true) },
		)
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("round %d: errs = %v, want exactly one success", i, errs)
		}
		for _, err := range errs {
			if err != nil && !errors.Is(err, ErrValidation) {
				t.Fatalf("round %d: loser got %v, want ErrValidation", i, err)
			}
		}
		if got := advActions(t, s, id); fmt.Sprint(got) != "[record_approval]" {
			t.Fatalf("round %d: audit = %v, want one record_approval", i, got)
		}
	}
	advAssertWritable(t, s)
}

// The accountant releases a verbal reservation while the payment is being
// recorded on it: exactly one wins and the row and ledger agree with it.
func TestAdvRaceReleaseAgainstRecordPayment(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	for i := 1; i <= 8; i++ {
		id := advVerbalReady(t, s, p, i, 500000)
		if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
			t.Fatal(err)
		}
		errs := advRace(
			func() error { _, err := s.ReleaseRequest(ctx, p.accountant, id, "wrong bank", true, false); return err },
			func() error {
				_, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(localDay(1), 500000), "settled", "", nil)
				return err
			},
		)
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("round %d: errs = %v, want exactly one winner", i, errs)
		}
		for _, err := range errs {
			if err != nil && !advRefusal(err) {
				t.Fatalf("round %d: loser got %v", i, err)
			}
		}
		var payments int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM payments WHERE request_id=?`, id).Scan(&payments); err != nil {
			t.Fatal(err)
		}
		v := readVerbalRow(t, s, id)
		if errs[0] == nil && (v.Status != "pending" || v.PaidOnVerbal != 0 || v.ApprovedAm.Valid || payments != 0) {
			t.Fatalf("round %d: release won but row = %+v, payments = %d", i, v, payments)
		}
		if errs[1] == nil && (v.Status != "completed" || v.PaidOnVerbal != 1 || payments != 1) {
			t.Fatalf("round %d: payment won but row = %+v, payments = %d", i, v, payments)
		}
	}
	advAssertWritable(t, s)
}

// ---------------------------------------------------------------- 3. every status

// advStatusRow plants a request in status (urgent, submitted five days ago)
// with the columns that status carries. verbal plants the state a payment on
// a verbal approval leaves: paid_on_verbal=1, approval not yet recorded.
func advStatusRow(t *testing.T, s *Store, p verbalParty, seq int, status string, onHold, verbal bool) int64 {
	t.Helper()
	row := requestRow{"status": status}
	if status != "pending" && status != "returned" && status != "withdrawn" && status != "rejected" {
		row["approved_amount"] = int64(18500000)
		row["approved_by"] = p.manager.ID
		row["approved_at"] = sqlNow
	}
	switch status {
	case "processing", "partial_review", "completed", "completed_partial":
		row["processing_by"] = p.accountant.ID
		row["processing_at"] = sqlNow
	case "returned", "rejected":
		row["decision_reason"] = "see note"
	case "cancelled", "cancellation_requested":
		row["cancel_reason"] = "no longer needed"
	}
	if onHold {
		row["on_hold"] = 1
		row["hold_reason"] = "waiting for the bill"
	}
	if verbal {
		for k, v := range requesterVerbal(p.requester.ID) {
			row[k] = v
		}
		row["paid_on_verbal"] = 1
		row["verbal_checked_by"] = p.accountant.ID
	}
	id := seedUrgentPending(t, s, seq, p.requester.ID, p.manager.ID, p.headID, row)
	if verbal && status != "processing" && status != "cancelled" {
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'partial')`,
			p.headID, localDay(2), int64(10000000), "Shakti Power Systems", p.accountant.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// Every new action against every status a request can be in: allowed only
// where the spec allows it, and a refusal leaves the row and the audit log
// exactly as they were.
func TestAdvEveryActionOnEveryStatus(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	type state struct {
		name   string
		status string
		onHold bool
	}
	states := []state{
		{"pending", "pending", false}, {"returned", "returned", false}, {"approved", "approved", false},
		{"on hold", "approved", true}, {"processing", "processing", false}, {"partial_review", "partial_review", false},
		{"completed", "completed", false}, {"completed_partial", "completed_partial", false}, {"cancelled", "cancelled", false},
		{"rejected", "rejected", false}, {"withdrawn", "withdrawn", false}, {"cancellation_requested", "cancellation_requested", false},
	}
	seq := 0
	next := func() int { seq++; return seq }
	check := func(label string, id int64, allowed bool, err error, snap string, audits int) {
		t.Helper()
		if allowed {
			if err != nil {
				t.Errorf("%s: refused (%v), want allowed", label, err)
			}
			if advAuditCount(t, s, id) != audits+1 {
				t.Errorf("%s: audit rows %d, want %d", label, advAuditCount(t, s, id), audits+1)
			}
			return
		}
		if err == nil {
			t.Errorf("%s: allowed, want refused", label)
			return
		}
		if !advRefusal(err) {
			t.Errorf("%s: err = %v, want a refusal", label, err)
		}
		if got := advRowSnapshot(t, s, id); got != snap {
			t.Errorf("%s: refusal changed the row:\n before %s\n after  %s", label, snap, got)
		}
		if advAuditCount(t, s, id) != audits {
			t.Errorf("%s: refusal wrote an audit row", label)
		}
	}
	for _, st := range states {
		// MarkUrgent, by the requester, with a valid verbal approval.
		id := advStatusRow(t, s, p, next(), st.status, st.onHold, false)
		snap, audits := advRowSnapshot(t, s, id), advAuditCount(t, s, id)
		_, err := s.MarkUrgent(ctx, p.requester, id, "Site stopped", &VerbalApproval{How: "phone", On: localDay(1)}, true)
		check("MarkUrgent on "+st.name, id, st.name == "pending", err, snap, audits)

		// PayOnVerbalApproval, by Accounts holding the grant.
		id = advStatusRow(t, s, p, next(), st.status, st.onHold, false)
		snap, audits = advRowSnapshot(t, s, id), advAuditCount(t, s, id)
		err = s.PayOnVerbalApproval(ctx, p.accountant, id, true, &VerbalApproval{How: "phone", On: localDay(1)}, r2VerbalRevision(t, s, id), true)
		check("PayOnVerbalApproval on "+st.name, id, st.name == "pending", err, snap, audits)

		// RecordApproval with nothing to record: refused everywhere.
		id = advStatusRow(t, s, p, next(), st.status, st.onHold, false)
		snap, audits = advRowSnapshot(t, s, id), advAuditCount(t, s, id)
		err = s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true)
		check("RecordApproval (nothing to record) on "+st.name, id, false, err, snap, audits)
	}
	// RecordApproval with an approval to record, in every status a request
	// paid on a verbal approval can reach, and cancelled as a defence.
	for _, st := range []state{
		{"processing", "processing", false}, {"approved", "approved", false}, {"on hold", "approved", true},
		{"partial_review", "partial_review", false}, {"completed", "completed", false},
		{"completed_partial", "completed_partial", false}, {"cancelled", "cancelled", false},
	} {
		id := advStatusRow(t, s, p, next(), st.status, st.onHold, true)
		snap, audits := advRowSnapshot(t, s, id), advAuditCount(t, s, id)
		err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true)
		check("RecordApproval (to record) on "+st.name, id, st.name != "cancelled", err, snap, audits)
		// A second attempt is refused and changes nothing.
		snap, audits = advRowSnapshot(t, s, id), advAuditCount(t, s, id)
		err = s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true)
		check("RecordApproval again on "+st.name, id, false, err, snap, audits)
	}
	// A pending urgent request is the only one MarkUrgent and Pay accept, and
	// once paid on the verbal approval the requester can no longer change it.
	id := advVerbalReady(t, s, p, next(), 500000)
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	snap, audits := advRowSnapshot(t, s, id), advAuditCount(t, s, id)
	_, err := s.MarkUrgent(ctx, p.requester, id, "changed my mind", &VerbalApproval{How: "message", On: localDay(0)}, true)
	check("MarkUrgent after paying on verbal", id, false, err, snap, audits)
	err = s.PayOnVerbalApproval(ctx, p.other, id, true, nil, r2VerbalRevision(t, s, id), true)
	check("PayOnVerbalApproval twice", id, false, err, snap, audits)
}

// ---------------------------------------------------------------- 4. scope and identity

// An accountant whose request scope is "own" can neither see the request in
// the verbal tab, nor pay it, nor record a payment on it.
func TestAdvOutOfScopeAccountantSeesAndPaysNothing(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 500000)
	outsider := seedUser(t, s, "outsider@example.com", "Outsider", "data_entry")
	roleID, err := s.CreateRole(ctx, p.accountant, "Own-scoped accounts", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRolePermissions(ctx, p.accountant, roleID, []Grant{{"payment", "pay_verbal"}, {"payment", "create"}, {"payment", "process"}},
		[]ScopeGrant{{"request", ScopeOwn}, {"payment", ScopeOwn}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`DELETE FROM user_roles WHERE user_id=?`, outsider.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO user_roles(user_id,role_id) VALUES(?,?)`, outsider.ID, roleID); err != nil {
		t.Fatal(err)
	}
	set, err := s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeOwn, ViewerID: outsider.ID, Status: "verbal"})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Available)+len(set.Unavailable) != 0 || set.Counts.Verbal != 0 {
		t.Fatalf("out-of-scope verbal tab = %d+%d rows, count %d; want nothing", len(set.Available), len(set.Unavailable), set.Counts.Verbal)
	}
	snap := advRowSnapshot(t, s, id)
	if err := s.PayOnVerbalApproval(ctx, outsider, id, true, nil, r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pay out of scope: %v, want ErrNotFound", err)
	}
	if advRowSnapshot(t, s, id) != snap || advAuditCount(t, s, id) != 0 {
		t.Fatal("an out-of-scope refusal changed the request")
	}
	// Even holding the reservation (planted), recording a payment is refused.
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, outsider.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, outsider, id, advPay(localDay(1), 500000), "settled", "", nil); err == nil {
		t.Fatal("an out-of-scope accountant recorded a payment on a verbal reservation")
	}
}

// A request whose approver is also its requester: nobody may pay it on a
// verbal approval as the requester, and the requester may not record the
// approval of their own request even though they are its approver.
func TestAdvRequesterCannotPayOrRecordTheirOwnRequest(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	// The accountant raised it; the accountant cannot pay it.
	own := seedUrgentPending(t, s, 1, p.accountant.ID, p.manager.ID, p.headID, requesterVerbal(p.accountant.ID))
	if err := s.PayOnVerbalApproval(ctx, p.accountant, own, true, nil, r2VerbalRevision(t, s, own), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("pay own request: %v, want ErrForbidden", err)
	}
	// Requester == approver (a legacy row): recording is refused.
	self := insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000002", "status": "completed", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, p.headID), "head_id": p.headID, "amount": int64(10000),
		"purpose": "x", "vendor_payee": "y", "requester_id": p.manager.ID, "manager_id": p.manager.ID, "urgent": 1,
		"approved_amount": int64(10000), "approved_by": p.manager.ID, "approved_at": sqlNow, "submitted_at": sqlNow,
		"processing_by": p.accountant.ID, "processing_at": sqlNow, "paid_on_verbal": 1, "verbal_how": "phone", "verbal_on": localDay(0),
		"verbal_recorded_by": p.manager.ID, "verbal_checked_by": p.accountant.ID,
	})
	snap := advRowSnapshot(t, s, self)
	if err := s.RecordApproval(ctx, p.manager, self, "", r2VerbalRevision(t, s, self), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("record own request: %v, want ErrForbidden", err)
	}
	if advRowSnapshot(t, s, self) != snap {
		t.Fatal("refused RecordApproval changed the row")
	}
	// Somebody who is neither requester nor approver is refused too.
	paid := plantVerbalPaid(t, s, p, 3, localDay(1))
	if err := s.RecordApproval(ctx, p.other, paid, "", r2VerbalRevision(t, s, paid), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("record by a stranger: %v, want ErrForbidden", err)
	}
	if err := s.RecordApproval(ctx, p.accountant, paid, "", r2VerbalRevision(t, s, paid), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("record by the accountant who paid: %v, want ErrForbidden", err)
	}
}

// The approver is deactivated with an approval still to record. The
// deactivation warning must list it (otherwise the administrator is never told
// to move it), an administrator reassigns it, the new approver records it and
// the old one cannot.
func TestAdvDeactivatedApproverThenReassign(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, localDay(1))
	unpaid := plantVerbalPaid(t, s, p, 2, "")

	waiting, err := s.RequestsAwaitingApprover(ctx, p.manager.ID)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[int64]bool{}
	for _, w := range waiting.Rows {
		listed[w.ID] = true
	}
	if !listed[id] || !listed[unpaid] {
		t.Fatalf("deactivation warning lists %v; want both approvals to record (%d, %d)", waiting, id, unpaid)
	}

	if _, err := s.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, p.manager.ID); err != nil {
		t.Fatal(err)
	}
	admin := p.accountant // admin-legacy
	if err := s.ReassignRequest(ctx, admin, id, p.manager.ID, "back soon", true); err == nil {
		t.Fatal("reassigned to a deactivated approver")
	}
	if err := s.ReassignRequest(ctx, admin, id, p.other.ID, "Manav has left", true); err != nil {
		t.Fatalf("reassign approval to record: %v", err)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("old approver recorded after reassignment: %v", err)
	}
	if err := s.RecordApproval(ctx, p.other, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("new approver records: %v", err)
	}
	v := readVerbalRow(t, s, id)
	if v.ApprovedBy.Int64 != p.other.ID || !v.ApprovalRecordedAt.Valid || v.VerbalRecordedBy.Int64 != p.requester.ID {
		t.Fatalf("after recording = %+v", v)
	}
	// Once recorded it is no longer reassignable.
	if err := s.ReassignRequest(ctx, admin, id, p.manager.ID, "again", true); err == nil {
		t.Fatal("a completed request with its approval recorded was reassigned")
	}
	if waiting, err := s.RequestsAwaitingApprover(ctx, p.other.ID); err != nil || waiting.Total != 0 {
		t.Fatalf("after recording the new approver still has %v waiting (%v)", waiting, err)
	}
}

// The approver tries to hand on an approval to record between Accounts paying
// and the approval being recorded: refused while they are active (decision
// 7), so they record it themselves.
func TestAdvApproverChangesBetweenPayAndRecord(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 500000)
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if v := readVerbalRow(t, s, id); v.ApprovedBy.Int64 != p.manager.ID {
		t.Fatalf("stand-in approved_by = %v, want the approver %d", v.ApprovedBy, p.manager.ID)
	}
	// The approver may not hand it on while they are active (decision 7):
	// only the person who gave the verbal approval records it.
	if err := s.ReassignRequest(ctx, p.manager, id, p.other.ID, "I am travelling", false); !errors.Is(err, ErrValidation) {
		t.Fatalf("approver hands on an approval to record = %v, want ErrValidation", err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(localDay(1), 500000), "settled", "", nil); err != nil {
		t.Fatalf("payment: %v", err)
	}
	if err := s.RecordApproval(ctx, p.other, id, "", r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another approver: %v, want ErrForbidden", err)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.ManagerID != p.manager.ID || r.ApprovedBy == nil || *r.ApprovedBy != p.manager.ID || r.ApprovalToRecord() || r.Status != "completed" {
		t.Fatalf("after recording: manager %d approved_by %v status %s", r.ManagerID, r.ApprovedBy, r.Status)
	}
}

// ---------------------------------------------------------------- 5. local days

// setLocal sets time.Local for the test.
func setLocal(t *testing.T, loc *time.Location) {
	t.Helper()
	saved := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = saved })
}

var advIST = time.FixedZone("IST", 5*3600+1800)

// The verbal day's lower bound is the local day the request was submitted. A
// request submitted one minute after local midnight (still the previous day in
// UTC) refuses a verbal approval dated the previous local day; one submitted
// one minute before local midnight accepts it.
func TestAdvVerbalDayBoundsAtLocalMidnight(t *testing.T) {
	for _, loc := range []*time.Location{advIST, time.UTC} {
		t.Run(loc.String(), func(t *testing.T) {
			setLocal(t, loc)
			ctx := context.Background()
			s := newTestStore(t)
			p := seedVerbalParty(t, s)
			now := time.Now()
			today := now.Format("2006-01-02")
			yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
			dayBefore := now.AddDate(0, 0, -2).Format("2006-01-02")
			tomorrow := now.AddDate(0, 0, 1).Format("2006-01-02")
			y, m, d := now.Date()
			midnight := time.Date(y, m, d, 0, 0, 0, 0, loc)
			utc := func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") }
			justBefore, justAfter := utc(midnight.Add(-time.Minute)), utc(midnight.Add(time.Minute))
			seq := 0
			plant := func(submitted string) int64 {
				seq++
				return seedUrgentPending(t, s, seq, p.requester.ID, p.manager.ID, p.headID, requestRow{"urgent": 0, "urgency_reason": "", "submitted_at": submitted})
			}
			cases := []struct {
				name, submitted, on string
				ok                  bool
			}{
				{"submitted just after midnight, verbal yesterday", justAfter, yesterday, false},
				{"submitted just after midnight, verbal today", justAfter, today, true},
				{"submitted just before midnight, verbal yesterday", justBefore, yesterday, true},
				{"submitted just before midnight, verbal the day before", justBefore, dayBefore, false},
				{"verbal tomorrow", justBefore, tomorrow, false},
			}
			for _, c := range cases {
				// MarkUrgent, by the requester.
				id := plant(c.submitted)
				_, err := s.MarkUrgent(ctx, p.requester, id, "Site stopped", &VerbalApproval{How: "phone", On: c.on}, true)
				if (err == nil) != c.ok {
					t.Errorf("MarkUrgent %s: err = %v, want ok=%v", c.name, err, c.ok)
				}
				// PayOnVerbalApproval with Accounts entering the verbal approval.
				id = plant(c.submitted)
				if _, err := s.DB().Exec(`UPDATE payment_requests SET urgent=1, urgency_reason='x' WHERE id=?`, id); err != nil {
					t.Fatal(err)
				}
				err = s.PayOnVerbalApproval(ctx, p.accountant, id, true, &VerbalApproval{How: "message", On: c.on}, r2VerbalRevision(t, s, id), true)
				if (err == nil) != c.ok {
					t.Errorf("PayOnVerbalApproval %s: err = %v, want ok=%v", c.name, err, c.ok)
				}
			}
		})
	}
}

// The payment-date rule on a verbal request compares local days: paid_on may
// equal verbal_on, never precede it, and "today" is the server's local day, so
// a payment dated the verbal day is accepted one minute after local midnight
// even though it is still the previous day in UTC. B4 follows the same clock.
func TestAdvPaymentDateRuleAtLocalMidnight(t *testing.T) {
	setLocal(t, advIST)
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	justAfter := time.Date(2026, 11, 18, 0, 1, 0, 0, time.Local) // 2026-11-17 18:31 UTC
	if justAfter.UTC().Format("2006-01-02") != "2026-11-17" {
		t.Fatal("fixture: expected the UTC day to lag")
	}
	id := seedUrgentPending(t, s, 1, p.requester.ID, p.manager.ID, p.headID, requestRow{
		"submitted_at": "2026-11-16 10:00:00", "verbal_how": "phone", "verbal_on": "2026-11-18", "verbal_recorded_by": p.requester.ID,
	})
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	in := advPay("2026-11-17", 18500000)
	in.Now = justAfter
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, in, "settled", "", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("payment the day before the verbal approval: %v, want ErrValidation", err)
	}
	in.PaidOn = "2026-11-18"
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, in, "settled", "", nil); err != nil {
		t.Fatalf("payment on the verbal day just after local midnight: %v", err)
	}

	// B4: approved in the app, paid earlier on a verbal approval dated the
	// local today, one minute after local midnight.
	b4 := seedApprovedRequest(t, s, 2, p.requester.ID, p.manager.ID, p.headID, 500000, 500000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET urgent=1, submitted_at='2026-11-16 10:00:00', approved_at='2026-11-25 10:00:00' WHERE id=?`, b4); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(ctx, p.accountant, b4); err != nil {
		t.Fatal(err)
	}
	in = advPay("2026-11-18", 500000)
	in.Now = justAfter
	in.Verbal, in.VerbalAuthorized = &VerbalApproval{How: "phone", On: "2026-11-18"}, true
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, b4, in, "settled", "", nil); err != nil {
		t.Fatalf("B4 on the local day just after midnight: %v", err)
	}
	if v := readVerbalRow(t, s, b4); v.PaidOnVerbal != 1 || v.VerbalOn != "2026-11-18" || !v.ApprovalRecordedAt.Valid {
		t.Fatalf("B4 row = %+v", v)
	}
}

// Recording on the local day of payment reads "on the day of payment" in IST.
func TestAdvRecordApprovalGapUsesTheLocalDay(t *testing.T) {
	setLocal(t, advIST)
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, time.Now().Format("2006-01-02"))
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if _, summary := lastAudit(t, s, id); !strings.Contains(summary, "Recorded on the day of payment") {
		t.Fatalf("summary = %q", summary)
	}
}

// ---------------------------------------------------------------- 6. money and ledger

// gridActual is the head's actual on the budget grid for month.
func gridActual(t *testing.T, s *Store, month string, headID int64) int64 {
	t.Helper()
	g, err := s.Grid(context.Background(), month, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range g.Rows {
		if r.HeadID == headID {
			return r.Actual
		}
	}
	return 0
}

// Pay on verbal approval, an installment, the balance, then the approval is
// recorded. Payments sum to the request, the grid counts each payment in its
// paid_on month, the ceiling holds, and while the approval is unrecorded the
// reminder keeps covering it — including between the installment and the
// balance, when the request is back in 'approved'.
func TestAdvInstallmentThenBalanceOnAVerbalRequest(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 1000000)
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	first, second := localDay(3), localDay(0)
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(first, 1000001), "settled", "", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("over the requested amount: %v, want ErrValidation", err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(first, 600000), "installment", "", nil); err != nil {
		t.Fatalf("installment: %v", err)
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "approved" || !r.ApprovalToRecord() || r.PaidAmount != 600000 {
		t.Fatalf("after the installment: %s to-record=%v paid=%d", r.Status, r.ApprovalToRecord(), r.PaidAmount)
	}
	// Still in the approver's reminder while the balance waits.
	due, err := s.RequestsApprovalToRecordReminder(ctx, time.Now().AddDate(0, 0, 10), ReminderThresholds{PendingAfterDays: 3, RepeatEveryDays: 2, StaleAfterDays: 1})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range due {
		found = found || d.ID == id
	}
	if !found {
		t.Fatalf("an approval to record in 'approved' after an installment dropped out of the reminder")
	}
	// Releasing a reservation that has a payment goes to 'approved', not back
	// to pending, and keeps the stand-in approval.
	if err := s.ReserveRequest(ctx, p.accountant, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseRequest(ctx, p.accountant, id, "later", true, false); err != nil {
		t.Fatal(err)
	}
	if v := readVerbalRow(t, s, id); v.Status != "approved" || v.PaidOnVerbal != 1 || v.ApprovedAm.Int64 != 1000000 {
		t.Fatalf("release after an installment = %+v", v)
	}
	if err := s.ReserveRequest(ctx, p.accountant, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(second, 400001), "settled", "", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("balance over the remainder: %v, want ErrValidation", err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(second, 400000), "settled", "", nil); err != nil {
		t.Fatalf("balance: %v", err)
	}
	r, err = s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "completed" || r.PaidAmount != 1000000 {
		t.Fatalf("after the balance: %s paid=%d", r.Status, r.PaidAmount)
	}
	// The grid counts each payment in its own paid_on month.
	byMonth := map[string]int64{first[:7]: 600000}
	byMonth[second[:7]] += 400000
	for month, want := range byMonth {
		if got := gridActual(t, s, month, p.headID); got != want {
			t.Errorf("grid %s actual = %d, want %d", month, got, want)
		}
	}
	list, err := s.ListPayments(ctx, PaymentListOptions{Scope: ScopeAll, RequestScope: ScopeAll, PaidOnVerbal: true})
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, py := range list {
		if py.RequestID != nil && *py.RequestID == id {
			sum += py.Amount
			if !py.PaidOnVerbal || py.RequestFirstPaidOn != first {
				t.Errorf("ledger row %+v", py)
			}
		}
	}
	if sum != 1000000 {
		t.Fatalf("verbal ledger sum = %d, want 1000000", sum)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	_, summary := lastAudit(t, s, id)
	if !strings.Contains(summary, "Recorded 3 days after payment") {
		t.Fatalf("record summary = %q, want the gap from the first payment", summary)
	}
	advIntegrity(t, s)
}

// A short payment on a verbal request goes to partial review; the approver can
// accept the shortfall and still record their approval afterwards.
func TestAdvPartialSettlementOnAVerbalRequest(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 1000000)
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(localDay(2), 700000), "partial", "vendor short-shipped", nil); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, s, id); got != "partial_review" {
		t.Fatalf("status = %s, want partial_review", got)
	}
	if err := s.AcceptPartial(ctx, p.manager, id, "fine"); err != nil {
		t.Fatalf("accept partial: %v", err)
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "completed_partial" || r.PaidAmount != 700000 || !r.ApprovalToRecord() {
		t.Fatalf("after accept: %s paid=%d to-record=%v", r.Status, r.PaidAmount, r.ApprovalToRecord())
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("record after completed_partial: %v", err)
	}
	if gridActual(t, s, localDay(2)[:7], p.headID) != 700000 {
		t.Fatal("grid does not count the partial payment")
	}
	advIntegrity(t, s)
}

// A recoverable urgent request has no head. It goes through the verbal path,
// its payment carries no head, and the budget grid does not count it.
func TestAdvRecoverableUrgentRequestThroughTheVerbalPath(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000901", "status": "pending", "treatment": "recoverable", "type": "employee_advance",
		"recoverable_category": "emd", "recoverable_category_id": recoverableCategoryID(t, s, "emd"),
		"project_id": projectOfHead(t, s, p.headID), "head_id": nil, "amount": int64(250000),
		"purpose": "Tender deposit", "counterparty": "Ridge Metro", "expected_return_date": r4TextReturnDate, "repayment_notes": "Refund on close",
		"requester_id": p.requester.ID, "manager_id": p.manager.ID, "urgent": 1, "urgency_reason": "Tender closes today",
		"submitted_at": time.Now().UTC().AddDate(0, 0, -5).Format("2006-01-02 15:04:05"),
	})
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, &VerbalApproval{How: "in_person", On: localDay(1)}, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	payID, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(localDay(1), 250000), "settled", "", nil)
	if err != nil {
		t.Fatalf("recoverable payment: %v", err)
	}
	py, err := s.Payment(ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if py.HeadID != 0 || !py.PaidOnVerbal || py.Treatment != "recoverable" {
		t.Fatalf("recoverable payment = %+v", py)
	}
	if got := gridActual(t, s, localDay(1)[:7], p.headID); got != 0 {
		t.Fatalf("grid counted a recoverable: %d", got)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	advIntegrity(t, s)
}

// ---------------------------------------------------------------- 7. audit

// The whole flow writes exactly one audit row per action, each new action
// with its before/after, and the request history shows them in order.
func TestAdvAuditAndHistoryOfTheWholeFlow(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := seedUrgentPending(t, s, 1, p.requester.ID, p.manager.ID, p.headID, requestRow{"urgent": 0, "urgency_reason": ""})

	// Refusals along the way write nothing.
	if _, err := s.MarkUrgent(ctx, p.other, id, "x", nil, true); err == nil {
		t.Fatal("a stranger marked the request urgent")
	}
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err == nil {
		t.Fatal("paid a request that is not urgent")
	}
	if n := advAuditCount(t, s, id); n != 0 {
		t.Fatalf("refusals wrote %d audit rows", n)
	}

	if _, err := s.MarkUrgent(ctx, p.requester, id, "Generator down", &VerbalApproval{How: "phone", On: localDay(2)}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(localDay(1), 18500000), "settled", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "confirmed", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	want := []string{"mark_urgent", "reserve_verbal", "settle", "record_approval"}
	if got := advActions(t, s, id); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("audit actions = %v, want %v", got, want)
	}
	entries, err := s.Audit(ctx, "payment_request", id, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch e.Action {
		case "mark_urgent", "reserve_verbal", "record_approval":
			if e.BeforeJSON == "" || e.AfterJSON == "" || e.ActorID == nil {
				t.Errorf("%s audit lacks before/after or actor: %+v", e.Action, e)
			}
		}
		switch e.Action {
		case "mark_urgent":
			if *e.ActorID != p.requester.ID || !strings.Contains(e.Summary, "(was normal)") || !strings.Contains(e.Summary, "by phone") {
				t.Errorf("mark_urgent = %q", e.Summary)
			}
		case "reserve_verbal":
			if *e.ActorID != p.accountant.ID {
				t.Errorf("reserve_verbal actor = %d", *e.ActorID)
			}
		case "record_approval":
			if *e.ActorID != p.manager.ID || !strings.Contains(e.Summary, "Recorded 1 day after payment") || !strings.Contains(e.Summary, "verbal approval given") {
				t.Errorf("record_approval = %q", e.Summary)
			}
		}
	}
	thread, err := s.RequestThread(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, e := range thread {
		if e.Kind == "event" {
			events = append(events, e.Action)
		}
	}
	if fmt.Sprint(events) != fmt.Sprint(want) {
		t.Fatalf("history = %v, want %v", events, want)
	}
	advIntegrity(t, s)
}
