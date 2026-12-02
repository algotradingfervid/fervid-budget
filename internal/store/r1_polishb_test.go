package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"
)

// r1PolishBIDs runs query and returns the int64 ids it selects, sorted.
func r1PolishBIDs(t *testing.T, s *Store, query string, args ...any) []int64 {
	t.Helper()
	rows, err := s.DB().Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// r1PolishBInsertPayment writes one payment row directly and returns its id.
func r1PolishBInsertPayment(t *testing.T, s *Store, headID int64, vendorID any, payee, paidOn string, amount, enteredBy int64) int64 {
	t.Helper()
	res, err := s.DB().Exec(`INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?,?)`,
		headID, vendorID, paidOn, amount, payee, enteredBy)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// POLISH-B 2: the payment scope rule has one home. The ledger, the vendor's
// Payments tab, the statutory reports' payment access and the one-payment
// check used when a payment is opened by id must agree for every scope.
func TestR1PolishBPaymentScopeRuleAgreesEverywhere(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	viewer, headID := seedActorAndHead(t, s)
	other := seedUser(t, s, "other@example.com", "Other Accounts", "admin")
	vendorID := seedVendorNamed(t, s, "Scope Vendor")
	vendor, err := s.Vendor(ctx, vendorID, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	mine := r1PolishBInsertPayment(t, s, headID, vendorID, "Scope Vendor", "2026-05-04", 1000, viewer.ID)
	theirs := r1PolishBInsertPayment(t, s, headID, vendorID, "Scope Vendor", "2026-05-05", 2000, other.ID)
	byID := map[int64]Payment{}
	for _, id := range []int64{mine, theirs} {
		p, err := s.Payment(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		byID[id] = p
	}

	for _, tc := range []struct {
		scope string
		want  []int64
	}{
		{ScopeAll, []int64{mine, theirs}},
		{ScopeOwn, []int64{mine}},
		{ScopeAssigned, []int64{mine}},
		{"", nil},
		{"nonsense", nil},
	} {
		t.Run("scope="+tc.scope, func(t *testing.T) {
			ledger, err := s.ListPayments(ctx, PaymentListOptions{Scope: tc.scope, RequestScope: ScopeAll, ViewerID: viewer.ID})
			if err != nil {
				t.Fatal(err)
			}
			tab, err := s.VendorPayments(ctx, vendor, tc.scope, ScopeAll, viewer.ID, 100, 0)
			if err != nil {
				t.Fatal(err)
			}
			pred, args := paymentAccessSQL("py", PaymentAccess{View: true, Scope: tc.scope, RequestScope: ScopeAll, ViewerID: viewer.ID})
			access := r1PolishBIDs(t, s, `SELECT py.id FROM payments py WHERE `+pred, args...)
			var reached []int64
			for id, p := range byID {
				if PaymentScopeReaches(tc.scope, viewer.ID, p) {
					reached = append(reached, id)
				}
			}
			slices.Sort(reached)
			for name, got := range map[string][]int64{
				"ListPayments": r1PolishBPaymentIDs(ledger), "VendorPayments": r1PolishBPaymentIDs(tab),
				"paymentAccessSQL": access, "PaymentScopeReaches": reached,
			} {
				if !slices.Equal(got, tc.want) {
					t.Errorf("%s(%q) = %v, want %v", name, tc.scope, got, tc.want)
				}
			}
		})
	}
	// No payment:view at all reaches nothing, whatever the scope says.
	pred, args := paymentAccessSQL("py", PaymentAccess{Scope: ScopeAll, RequestScope: ScopeAll, ViewerID: viewer.ID})
	if got := r1PolishBIDs(t, s, `SELECT py.id FROM payments py WHERE `+pred, args...); len(got) != 0 {
		t.Fatalf("access without payment:view = %v, want none", got)
	}
}

func r1PolishBPaymentIDs(ps []Payment) []int64 {
	var out []int64
	for _, p := range ps {
		out = append(out, p.ID)
	}
	slices.Sort(out)
	return out
}

// POLISH-B 3: the month and year filters on paid_on are date ranges, so the
// paid_on index can serve them. They must select exactly the rows the old
// substr(paid_on,…) comparisons did, on every side of a month and year
// boundary. Each expectation below is the old substr predicate, run as SQL.
func TestR1PolishBDateRangeFiltersMatchSubstr(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	actor, headID := seedActorAndHead(t, s)
	all := PaymentAccess{View: true, Scope: ScopeAll, RequestScope: ScopeAll}

	dates := []string{"2025-12-31", "2026-01-01", "2026-01-15", "2026-01-31", "2026-02-01", "2026-02-28", "2026-03-01", "2026-03-31", "2026-04-01"}
	for i, d := range dates {
		req := seedRecoverableRequestOnly(t, s, actor, headID, 0, fmt.Sprintf("PR-2026-%06d", 700+i), "completed", "emd", "Boundary Co", "2027-06-30", int64(1000*(i+1)), false)
		pay := payRecoverable(t, s, actor, headID, req, d, int64(1000*(i+1)))
		for _, kind := range []string{"tds", "tcs"} {
			if _, err := s.DB().Exec(`INSERT INTO payment_deductions(payment_id,kind,section,rate,amount) VALUES(?,?,'194C','1',?)`, pay, kind, int64(10*(i+1))); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A voided payment on a boundary date stays out of every live figure.
	req := seedRecoverableRequestOnly(t, s, actor, headID, 0, "PR-2026-000799", "completed", "emd", "Boundary Co", "2027-06-30", 5000, false)
	voided := payRecoverable(t, s, actor, headID, req, "2026-02-01", 5000)
	if _, err := s.DB().Exec(`INSERT INTO payment_deductions(payment_id,kind,amount) VALUES(?,'tds',99)`, voided); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payments SET voided_at=CURRENT_TIMESTAMP, voided_by=?, void_reason='dup' WHERE id=?`, actor.ID, voided); err != nil {
		t.Fatal(err)
	}

	months := []string{"2025-11", "2025-12", "2026-01", "2026-02", "2026-03", "2026-04", "2026-05"}
	for _, m := range months {
		// The ledger's month filter.
		page, err := s.ListPayments(ctx, PaymentListOptions{Scope: ScopeAll, RequestScope: ScopeAll, Month: m, Status: "all", Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := r1PolishBPaymentIDs(page), r1PolishBIDs(t, s, `SELECT id FROM payments WHERE substr(paid_on,1,7)=?`, m); !slices.Equal(got, want) {
			t.Errorf("ListPayments(%s) = %v, substr wants %v", m, got, want)
		}
		// The statutory drill-down.
		for _, kind := range []string{"tds", "tcs"} {
			lines, err := s.DeductionDetail(ctx, m, kind, all)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, l := range lines {
				got = append(got, l.PaymentID)
			}
			slices.Sort(got)
			want := r1PolishBIDs(t, s, `SELECT py.id FROM payment_deductions pd JOIN payments py ON py.id=pd.payment_id WHERE py.voided_at IS NULL AND pd.kind=? AND substr(py.paid_on,1,7)=?`, kind, m)
			if !slices.Equal(got, want) {
				t.Errorf("DeductionDetail(%s,%s) = %v, substr wants %v", m, kind, got, want)
			}
		}
		// The recoverables dashboard's "paid this month".
		asOf, _ := time.Parse("2006-01-02", m+"-10")
		metrics, err := recovTestMetrics(s.RecoverableDashboard(ctx, asOf, RecoverableViewerAll()))
		if err != nil {
			t.Fatal(err)
		}
		var wantAmount int64
		var wantCount int
		if err := s.DB().QueryRow(`SELECT COALESCE(SUM(amount),0),COUNT(*) FROM payments WHERE voided_at IS NULL AND substr(paid_on,1,7)=?`, m).Scan(&wantAmount, &wantCount); err != nil {
			t.Fatal(err)
		}
		if metrics.PaidThisMonthAmount != wantAmount || metrics.PaidThisMonthCount != wantCount {
			t.Errorf("RecoverableMetrics(%s) paid this month = %d/%d, substr wants %d/%d", m, metrics.PaidThisMonthAmount, metrics.PaidThisMonthCount, wantAmount, wantCount)
		}
	}

	for i, from := range months {
		for _, to := range months[i:] {
			// The TDS/TCS comparison's range.
			rows, err := s.DeductionComparison(ctx, from, to, all)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, r := range rows {
				got[r.Period+"/"+r.Kind] = fmt.Sprintf("%d/%d", r.Deducted, r.DeductionPayments)
			}
			want := map[string]string{}
			sq, err := s.DB().Query(`SELECT substr(py.paid_on,1,7),pd.kind,SUM(pd.amount),COUNT(DISTINCT py.id) FROM payment_deductions pd JOIN payments py ON py.id=pd.payment_id
				WHERE py.voided_at IS NULL AND pd.kind IN ('tds','tcs') AND substr(py.paid_on,1,7) BETWEEN ? AND ? GROUP BY 1,2`, from, to)
			if err != nil {
				t.Fatal(err)
			}
			for sq.Next() {
				var period, kind string
				var amount int64
				var count int
				if err := sq.Scan(&period, &kind, &amount, &count); err != nil {
					t.Fatal(err)
				}
				want[period+"/"+kind] = fmt.Sprintf("%d/%d", amount, count)
			}
			sq.Close()
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("DeductionComparison(%s..%s) = %v, substr wants %v", from, to, got, want)
			}
			// The recoverables register's paid-in range.
			report, err := s.RecoverableReport(ctx, RecoverableReportOptions{From: from, To: to, Viewer: RecoverableViewerAll()})
			if err != nil {
				t.Fatal(err)
			}
			var ids []int64
			for _, r := range report {
				ids = append(ids, r.RequestID)
			}
			slices.Sort(ids)
			wantIDs := r1PolishBIDs(t, s, `SELECT DISTINCT request_id FROM payments WHERE voided_at IS NULL AND substr(paid_on,1,7) BETWEEN ? AND ?`, from, to)
			if !slices.Equal(ids, wantIDs) {
				t.Errorf("RecoverableReport(%s..%s) = %v, substr wants %v", from, to, ids, wantIDs)
			}
		}
	}
}

// POLISH-B 3: the vendor list's "Paid this year" counts the payments of this
// calendar year and no other, across the 31 December / 1 January boundary,
// for linked and payee-name payments alike.
func TestR1PolishBVendorPaidThisYearMatchesSubstr(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	actor, headID := seedActorAndHead(t, s)
	vendorID := seedVendorNamed(t, s, "Year Edge Traders")
	year, _ := strconv.Atoi(time.Now().Format("2006"))
	for i, d := range []string{
		fmt.Sprintf("%d-12-31", year-1), fmt.Sprintf("%d-01-01", year), fmt.Sprintf("%d-06-30", year),
		fmt.Sprintf("%d-12-31", year), fmt.Sprintf("%d-01-01", year+1),
	} {
		r1PolishBInsertPayment(t, s, headID, vendorID, "Year Edge Traders", d, int64(100*(i+1)), actor.ID)
		r1PolishBInsertPayment(t, s, headID, nil, " year edge traders ", d, int64(10000*(i+1)), actor.ID)
	}
	rows, err := s.ListVendors(ctx, VendorListOptions{}, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	var want int64
	// Only the linked payments are the vendor's (leak fix d-L04); the
	// payee-text rows stay in the ledger as unlinked noise around the edges.
	if err := s.DB().QueryRow(`SELECT COALESCE(SUM(amount),0) FROM payments WHERE voided_at IS NULL AND vendor_id=? AND substr(paid_on,1,4)=?`, vendorID, strconv.Itoa(year)).Scan(&want); err != nil {
		t.Fatal(err)
	}
	// This year's rows are the 1 January, 30 June and 31 December payments.
	if want != 200+300+400 {
		t.Fatalf("fixture: substr total = %d", want)
	}
	if got := vendorByName(t, rows, "Year Edge Traders").PaidThisYear; got != want {
		t.Fatalf("PaidThisYear = %d, substr wants %d", got, want)
	}
}

// POLISH-B 4: the "not waiting for Accounts review" message capitalises its
// first letter by rune, so a phrase that starts with a multi-byte letter is
// not cut in half.
func TestR1PolishBUpperFirstIsRuneSafe(t *testing.T) {
	for in, want := range map[string]string{
		"":           "",
		"paid":       "Paid",
		"état payé":  "État payé",
		"₹ pending":  "₹ pending",
		"ಕನ್ನಡ text": "ಕನ್ನಡ text",
	} {
		if got := upperFirst(in); got != want {
			t.Errorf("upperFirst(%q) = %q, want %q", in, got, want)
		}
	}
}

// POLISH-B 5: sign-in throttling replaced the account lockout, so a run of
// wrong passwords counts the failures but never writes users.locked.
func TestR1PolishBFailedLoginsNeverLockTheAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	userID, err := s.CreateUser(ctx, "login@example.com", "Login User", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		if err := s.RecordFailedLogin(ctx, "LOGIN@example.com "); err != nil {
			t.Fatalf("failure %d: %v", i+1, err)
		}
	}
	var attempts int
	var locked bool
	if err := s.DB().QueryRow(`SELECT attempt_count, locked IS NOT NULL FROM users WHERE id=?`, userID).Scan(&attempts, &locked); err != nil {
		t.Fatal(err)
	}
	if attempts != 7 || locked {
		t.Fatalf("after 7 failures: attempt_count=%d locked=%v, want 7 and no lock", attempts, locked)
	}
	// Positive control: a successful sign-in clears the count.
	if err := s.ResetLoginFailures(ctx, "login@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT attempt_count FROM users WHERE id=?`, userID).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 0 {
		t.Fatalf("attempt_count after reset = %d, want 0", attempts)
	}
	// An unknown address records nothing and reports nothing.
	if err := s.RecordFailedLogin(ctx, "nobody@example.com"); err != nil {
		t.Fatalf("unknown address: %v", err)
	}
}

// POLISH-B 6: "₹X to transfer" on the Assigned to me tab is the whole set the
// reader holds, from SQL, net of payments already made and of the deduction
// lines; it is not narrowed to the rows on one page.
func TestR1PolishBAssignedToTransferCoversTheWholeSet(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	accountant, requester, managerID, headID := seedRequestParty(t, s)
	other := seedUser(t, s, "other@example.com", "Other Accounts", "admin")
	hold := func(seq int, holder int64, amount, approved int64) int64 {
		t.Helper()
		id := seedApprovedRequest(t, s, seq, requester.ID, managerID, headID, amount, approved)
		if _, err := s.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, holder, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	const n = 205
	var first int64
	for i := 0; i < n; i++ {
		id := hold(1000+i, accountant.ID, 10000, 10000)
		if i == 0 {
			first = id
		}
	}
	// One held request has an installment already paid and a TDS line.
	partly := hold(2000, accountant.ID, 500000, 400000)
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'partial')`,
		headID, "2026-05-01", 100000, "Acme Landlord", accountant.ID, partly); err != nil {
		t.Fatal(err)
	}
	voided := r1PolishBInsertPayment(t, s, headID, nil, "Acme Landlord", "2026-05-02", 50000, accountant.ID)
	if _, err := s.DB().Exec(`UPDATE payments SET request_id=?, voided_at=CURRENT_TIMESTAMP, voided_by=?, void_reason='dup' WHERE id=?`, partly, accountant.ID, voided); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO request_deductions(request_id,kind,section,rate,amount) VALUES(?,'tds','194C','2',6000),(?,'tds','194C','2',100)`, partly, first); err != nil {
		t.Fatal(err)
	}
	// Held by someone else, and approved but not held: neither counts.
	hold(3000, other.ID, 70000, 70000)
	seedApprovedRequest(t, s, 3001, requester.ID, managerID, headID, 80000, 80000)

	got, err := s.AssignedToTransfer(ctx, ScopeAll, accountant.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := int64(n*10000-100) + (400000 - 100000 - 6000)
	if got != want {
		t.Fatalf("AssignedToTransfer = %d, want %d", got, want)
	}
	// The reader's request scope still applies: none reads nothing.
	if got, err := s.AssignedToTransfer(ctx, "", accountant.ID); err != nil || got != 0 {
		t.Fatalf("AssignedToTransfer with no scope = %d, %v; want 0", got, err)
	}
}

// POLISH-B review: editing a payment applies the same payment scope rule as
// reading one. Out of scope answers ErrNotFound; the positive controls show the
// payments each scope does reach can still be edited.
func TestR1PolishBPaymentWriteAccessFollowsTheScopeRule(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	admin, head := seedActorAndHead(t, s)
	in := PaymentInput{HeadID: head, PaidOn: time.Now().Format("2006-01-02"), Amount: 10000, VendorPayee: "Scoped payee", PaymentMode: "cash"}
	for i, tc := range []struct {
		scope           string
		ownOK, othersOK bool
	}{
		{ScopeAll, true, true},
		{ScopeOwn, true, false},
		{ScopeAssigned, true, false},
		{"", false, false},
	} {
		t.Run("scope="+tc.scope, func(t *testing.T) {
			role, err := s.CreateRole(ctx, admin, fmt.Sprintf("Payments %d", i), "")
			if err != nil {
				t.Fatal(err)
			}
			var scopes []ScopeGrant
			if tc.scope != "" {
				scopes = []ScopeGrant{{"payment", tc.scope}}
			}
			if err := s.UpdateRolePermissions(ctx, admin, role, []Grant{{"payment", "view"}, {"payment", "edit"}}, scopes); err != nil {
				t.Fatal(err)
			}
			uid, err := s.CreateUserWithRoles(ctx, fmt.Sprintf("pay%d@test", i), "Payer", "hash", "data_entry", true, []int64{role})
			if err != nil {
				t.Fatal(err)
			}
			actor, err := s.UserByID(ctx, uid)
			if err != nil {
				t.Fatal(err)
			}
			mine, err := s.CreatePayment(ctx, admin, in)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB().Exec(`UPDATE payments SET entered_by=? WHERE id=?`, actor.ID, mine); err != nil {
				t.Fatal(err)
			}
			theirs, err := s.CreatePayment(ctx, admin, in)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct {
				name string
				id   int64
				ok   bool
			}{{"own payment", mine, tc.ownOK}, {"another's payment", theirs, tc.othersOK}} {
				err := s.UpdatePayment(ctx, actor, c.id, in)
				if c.ok && err != nil {
					t.Errorf("%s: edit refused: %v", c.name, err)
				}
				if !c.ok && !errors.Is(err, ErrNotFound) {
					t.Errorf("%s: edit = %v, want ErrNotFound", c.name, err)
				}
			}
		})
	}
}
