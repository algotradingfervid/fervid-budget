package store

// Round 2 leak fixes, group queue: r2e-L01 (badge), r2e-L04 (held in
// Processing), r2e-L03 (splits in the queue), r2b-L05 (payee search),
// br1-B01 (a split's approved share), decision 7 (joiners in search) and the
// r2b-U4 / br1-U6 hygiene. Each test checks a surface beside the one acted on.

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// queueFix2Tab lists the ids on one Accounts queue tab for viewer, with its
// counts and total, after search q.
func queueFix2Tab(t *testing.T, s *Store, viewer User, tab, q string) ([]int64, LinkableSet) {
	t.Helper()
	set, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{ViewerID: viewer.ID, Scope: ScopeAll, Status: tab, Query: q, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, r := range append(append([]Request{}, set.Available...), set.Unavailable...) {
		ids = append(ids, r.ID)
	}
	return ids, set
}

// queueFix2Review lists the ids of the Accounts review list after search q.
func queueFix2Review(t *testing.T, s *Store, viewer User, q string) ([]int64, AccountsReviewPage) {
	t.Helper()
	page, err := s.AccountsReviewList(t.Context(), AccountsReviewOptions{ViewerID: viewer.ID, Scope: ScopeAll, Query: q, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, r := range page.Requests {
		ids = append(ids, r.ID)
	}
	return ids, page
}

// queueFix2Requests lists the ids the request list finds for q, as viewer
// with scope.
func queueFix2Requests(t *testing.T, s *Store, viewer User, scope, q string) []int64 {
	t.Helper()
	reqs, err := s.ListRequests(t.Context(), RequestListOptions{Scope: scope, ViewerID: viewer.ID, Bucket: "all", Query: q})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, r := range reqs {
		ids = append(ids, r.ID)
	}
	return ids
}

// r2e-L01: with Accounts review on, a verbal request is the Accounts review
// group's work. The Accounts Manager's queue badge must not count it a
// second time, so it equals the queue tabs it adds up (Approved + Assigned
// to me), while the review badge, the review list and the verbal tab still
// show it. With review off it is the queue's, and the review badge drops it.
func TestQueueFix2VerbalCountedOnceForTheAccountsManager(t *testing.T) {
	f := newReviewFixture(t)
	ctx := t.Context()
	id := insertRequestRow(t, f.s, requestRow{
		"number": "PR-2026-000911", "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, f.s, f.headID), "head_id": f.headID, "amount": 900000,
		"purpose": "Crane", "vendor_payee": "Sundaram Cranes", "requester_id": f.requester.ID, "manager_id": f.manager.ID,
		"urgent": 1, "urgency_reason": "Crane down", "verbal_how": "phone", "verbal_on": time.Now().Format(time.DateOnly), "submitted_at": sqlNow,
	})
	perms, err := f.s.EffectivePermissions(ctx, f.am.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{true, false} {
		f.enable(t, on)
		queue, err := f.s.AccountsQueueBadge(ctx, f.am.ID, ScopeAll, MayPayVerbal(perms, on))
		if err != nil {
			t.Fatal(err)
		}
		review, err := f.s.AccountsReviewBadge(ctx, f.am.ID, ScopeAll)
		if err != nil {
			t.Fatal(err)
		}
		_, set := queueFix2Tab(t, f.s, f.am, "mine", "")
		tabs := set.Counts.Approved + set.Counts.ReservedByMe
		verbalIDs, _ := queueFix2Tab(t, f.s, f.am, "verbal", "")
		if !slices.Contains(verbalIDs, id) {
			t.Fatalf("review on=%v: the verbal tab lost request %d: %v", on, id, verbalIDs)
		}
		wantQueue, wantReview := tabs, 1
		if !on {
			wantQueue, wantReview = tabs+set.Counts.Verbal, 0
		}
		if queue != wantQueue || review != wantReview {
			t.Fatalf("review on=%v: queue badge %d (tabs %d, verbal %d), review badge %d; want %d and %d",
				on, queue, tabs, set.Counts.Verbal, review, wantQueue, wantReview)
		}
		if on && queue+review != tabs+1 {
			t.Fatalf("review on: the verbal request counts %d times across the two badges, want once", queue+review-tabs)
		}
	}
}

// r2e-L04: a held request leaves Processing. It is counted and listed under
// On hold only, and the stale-reservation figure ("N of them") is a part of
// "Reserved by you", which leaves holds out, as the holder's badge does.
func TestQueueFix2HeldRequestLeavesProcessing(t *testing.T) {
	f := newReviewFixture(t)
	ctx := t.Context()
	old := sqlExpr("datetime('now','-30 days')")
	held := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": old, "on_hold": 1, "hold_reason": "Send the invoice"})
	working := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": old})

	ids, set := queueFix2Tab(t, f.s, f.acc1, "processing", "")
	if slices.Contains(ids, held) || !slices.Contains(ids, working) || set.Total != 1 || set.Counts.Processing != 1 {
		t.Fatalf("Processing lists %v (total %d, count %d); want only %d, not the held %d", ids, set.Total, set.Counts.Processing, working, held)
	}
	holdIDs, holdSet := queueFix2Tab(t, f.s, f.acc1, "hold", "")
	if !slices.Contains(holdIDs, held) || holdSet.Counts.Hold != 1 {
		t.Fatalf("On hold lists %v (count %d); want the held %d", holdIDs, holdSet.Counts.Hold, held)
	}
	if set.Counts.ReservedByMe != 1 || set.Counts.StaleReservations != 1 {
		t.Fatalf("reserved by me %d, stale %d; want 1 and 1 (the held one is neither)", set.Counts.ReservedByMe, set.Counts.StaleReservations)
	}
	badge, err := f.s.AccountsQueueBadge(ctx, f.acc1.ID, ScopeAll, false)
	if err != nil {
		t.Fatal(err)
	}
	if badge != set.Counts.Approved+set.Counts.ReservedByMe {
		t.Fatalf("badge %d, want Approved %d + Assigned to me %d", badge, set.Counts.Approved, set.Counts.ReservedByMe)
	}
	// Lifting the hold puts it back in Processing.
	if _, err := f.s.DB().Exec(`UPDATE payment_requests SET on_hold=0, hold_reason='' WHERE id=?`, held); err != nil {
		t.Fatal(err)
	}
	if ids, set := queueFix2Tab(t, f.s, f.acc1, "processing", ""); !slices.Contains(ids, held) || set.Counts.Processing != 2 {
		t.Fatalf("after the hold is lifted Processing lists %v (count %d); want both", ids, set.Counts.Processing)
	}
}

// queueFix2Split plants a statutory EPF request split Operations/Rent ₹4,000
// + People/Payroll ₹2,840, in status with extra columns.
func queueFix2Split(t *testing.T, f *reviewFixture, payroll int64, extra requestRow) int64 {
	t.Helper()
	row := requestRow{"type": "statutory", "statutory_category": "epf", "statutory_period": "2026-11", "amount": int64(684000), "approved_amount": int64(684000), "vendor_payee": "EPFO"}
	for k, v := range extra {
		row[k] = v
	}
	id := f.inReview(t, row)
	for i, sp := range []struct{ head, amount int64 }{{f.headID, 400000}, {payroll, 284000}} {
		if _, err := f.s.DB().Exec(`INSERT INTO request_splits(request_id,project_id,head_id,amount,sort_order) VALUES(?,?,?,?,?)`,
			id, projectOfHead(t, f.s, sp.head), sp.head, sp.amount, i); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// r2e-L03: the queue and the review list find a split request by any line's
// project or head, as the request list does, and their rows know it is split
// across two heads.
func TestQueueFix2SplitRequestFoundByEveryLine(t *testing.T) {
	f := newReviewFixture(t)
	payroll := seedHead(t, f.s, "People", "Payroll")
	assigned := queueFix2Split(t, f, payroll, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow})
	f.enable(t, true)
	reviewing := queueFix2Split(t, f, payroll, nil)

	for _, q := range []string{"People", "Payroll"} {
		if ids := queueFix2Requests(t, f.s, f.admin, ScopeAll, q); !slices.Contains(ids, assigned) {
			t.Fatalf("request list q=%s finds %v, want %d", q, ids, assigned)
		}
		ids, set := queueFix2Tab(t, f.s, f.acc1, "processing", q)
		if !slices.Contains(ids, assigned) {
			t.Fatalf("queue Processing q=%s finds %v, want %d", q, ids, assigned)
		}
		for _, r := range append(set.Available, set.Unavailable...) {
			if r.ID == assigned && r.SplitHeads != 2 {
				t.Fatalf("queue row SplitHeads = %d, want 2", r.SplitHeads)
			}
		}
		if ids, _ := queueFix2Tab(t, f.s, f.acc1, "mine", q); !slices.Contains(ids, assigned) {
			t.Fatalf("Assigned to me q=%s finds %v, want %d", q, ids, assigned)
		}
		rids, page := queueFix2Review(t, f.s, f.am, q)
		if !slices.Contains(rids, reviewing) || slices.Contains(rids, assigned) {
			t.Fatalf("review list q=%s finds %v, want %d only", q, rids, reviewing)
		}
		for _, r := range page.Requests {
			if r.ID == reviewing && r.SplitHeads != 2 {
				t.Fatalf("review row SplitHeads = %d, want 2", r.SplitHeads)
			}
		}
	}
	// A plain request is not called split.
	plain := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow})
	_, set := queueFix2Tab(t, f.s, f.acc1, "processing", "")
	for _, r := range append(set.Available, set.Unavailable...) {
		if r.ID == plain && r.SplitHeads != 0 {
			t.Fatalf("plain row SplitHeads = %d, want 0", r.SplitHeads)
		}
	}
}

// r2b-L05: after a rename, the queue, review and recoverables searches match
// the person's current name, as the rows show it, and never the payee text
// stored before the rename.
func TestQueueFix2PayeeSearchFollowsTheRename(t *testing.T) {
	f := newReviewFixture(t)
	riya := seedUser(t, f.s, "riya@example.com", "Riya Requester", "data_entry")
	paid := f.inReview(t, requestRow{"status": "completed", "type": "reimbursement", "requester_id": riya.ID, "vendor_payee": "Riya Requester"})
	f.enable(t, true)
	reviewing := f.inReview(t, requestRow{"type": "reimbursement", "requester_id": riya.ID, "vendor_payee": "Riya Requester", "short_title": "Taxi"})
	advance := f.inReview(t, requestRow{"status": "completed", "type": "employee_advance", "treatment": "recoverable", "requester_id": riya.ID,
		"vendor_payee": "Riya Requester", "project_id": nil, "head_id": nil, "advance_reason": "Travel"})
	vendor := seedTestVendor(t, f.s, "Sundaram Electricals")
	vendorReq := f.inReview(t, requestRow{"status": "completed", "vendor_id": vendor, "vendor_payee": "Sundaram Electricals"})
	if _, err := f.s.DB().Exec(`UPDATE users SET name='Riya Sharma' WHERE id=?`, riya.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB().Exec(`UPDATE vendors SET name='Sundaram Power' WHERE id=?`, vendor); err != nil {
		t.Fatal(err)
	}

	recoverables := func(q string) []int64 {
		rows, err := f.s.RecoverableReport(t.Context(), RecoverableReportOptions{Query: q, Viewer: RecoverableViewerAll()})
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, r := range rows {
			ids = append(ids, r.RequestID)
		}
		return ids
	}
	for _, c := range []struct {
		q    string
		want bool
	}{{"Riya Requester", false}, {"Riya Sharma", true}} {
		paidIDs, _ := queueFix2Tab(t, f.s, f.admin, "paid", c.q)
		reviewIDs, _ := queueFix2Review(t, f.s, f.am, c.q)
		listIDs := queueFix2Requests(t, f.s, f.admin, ScopeAll, c.q)
		if slices.Contains(paidIDs, paid) != c.want || slices.Contains(paidIDs, advance) != c.want ||
			slices.Contains(reviewIDs, reviewing) != c.want || slices.Contains(recoverables(c.q), advance) != c.want ||
			slices.Contains(listIDs, paid) != c.want {
			t.Fatalf("q=%q: Paid %v, review %v, recoverables %v, requests %v; want found=%v",
				c.q, paidIDs, reviewIDs, recoverables(c.q), listIDs, c.want)
		}
	}
	for _, c := range []struct {
		q    string
		want bool
	}{{"Sundaram Electricals", false}, {"Sundaram Power", true}} {
		paidIDs, _ := queueFix2Tab(t, f.s, f.admin, "paid", c.q)
		if slices.Contains(paidIDs, vendorReq) != c.want {
			t.Fatalf("vendor q=%q: Paid %v, want found=%v", c.q, paidIDs, c.want)
		}
	}
}

// br1-B01: a split statutory request's lines count their share of the
// approved amount, not their own amount, less what was paid on each line.
// The figures are the ones the approve sheet and request page show.
func TestQueueFix2SplitLinesCountTheirApprovedShare(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	id := seedStatutoryRequest(t, s, f, 1, "epf", 1000000, f.line(t, s, f.headA, 600000), f.line(t, s, f.headB, 400000))
	if _, err := s.DB().Exec(`UPDATE payment_requests SET approved_amount=500000 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	other := seedApprovedRequest(t, s, 2, f.req.ID, f.mgrID, f.headA, 200000, 200000)
	unpaid := func(head int64) int64 {
		u, err := s.HeadApprovedUnpaid(t.Context(), head, monthStartLocal(time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		return u.ThisMonth + u.Earlier
	}
	if a, b := unpaid(f.headA), unpaid(f.headB); a != 300000+200000 || b != 200000 {
		t.Fatalf("before paying: head A %d, head B %d; want 500000 (₹3,000 share + ₹2,000) and 200000", a, b)
	}
	if _, err := payStatutory(t, s, f, id, 200000, "installment"); err != nil {
		t.Fatal(err)
	}
	if a, b := unpaid(f.headA), unpaid(f.headB); a != 380000 || b != 120000 {
		t.Fatalf("after ₹2,000 paid: head A %d, head B %d; want 380000 and 120000 (other request %d)", a, b, other)
	}
	// An odd approved amount is allocated exactly: the lines add up to it.
	if _, err := s.DB().Exec(`UPDATE payment_requests SET approved_amount=500001 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if a, b := unpaid(f.headA), unpaid(f.headB); a+b != 500001-200000+200000 {
		t.Fatalf("odd approval: head A %d + head B %d = %d, want 500001 less ₹2,000 paid plus the other ₹2,000", a, b, a+b)
	}
}

// monthStartLocal is the start of t's local month.
func monthStartLocal(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.Local)
}

// Decision 7: search ignores ZWJ and ZWNJ when matching, either way round,
// while the stored text keeps them. It holds for the whole-company request
// search (through request_search), an own-scope search (LIKE alone), the
// Accounts queue and the vendor picker.
func TestQueueFix2SearchIgnoresJoiners(t *testing.T) {
	f := newReviewFixture(t)
	const withZWJ, without = "കൃഷ്‍ണ", "കൃഷ്ണ"
	stored := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow, "short_title": "Pooja " + withZWJ, "purpose": "Pooja " + withZWJ, "vendor_payee": withZWJ + " Temple"})
	plain := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow, "short_title": "Seva " + without, "vendor_payee": without + " Seva Trust"})
	if _, err := f.s.DB().Exec(`INSERT INTO vendors(name,vendor_type,status,gstin) VALUES(?,'company','active','')`, withZWJ+" Traders"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{without, withZWJ, "ക‌ൃഷ്ണ"} {
		for _, scope := range []string{ScopeAll, ScopeOwn} {
			ids := queueFix2Requests(t, f.s, f.requester, scope, q)
			if !slices.Contains(ids, stored) || !slices.Contains(ids, plain) {
				t.Fatalf("request search %s q=%q finds %v, want %d and %d", scope, q, ids, stored, plain)
			}
		}
		if ids, _ := queueFix2Tab(t, f.s, f.acc1, "processing", q); !slices.Contains(ids, stored) || !slices.Contains(ids, plain) {
			t.Fatalf("queue q=%q finds %v, want %d and %d", q, ids, stored, plain)
		}
		vs, err := f.s.SearchVendorNames(t.Context(), q, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(vs) != 1 {
			t.Fatalf("vendor picker q=%q finds %d vendors, want 1", q, len(vs))
		}
	}
	// A joiner alone searches nothing, rather than everything or an error.
	if ids := queueFix2Requests(t, f.s, f.requester, ScopeAll, "‍"); len(ids) != 2 {
		t.Fatalf("joiner-only search finds %v, want every row (no search)", ids)
	}
	r, err := f.s.Request(t.Context(), stored)
	if err != nil {
		t.Fatal(err)
	}
	if r.ShortTitle != "Pooja "+withZWJ {
		t.Fatalf("stored title %q lost its joiner", r.ShortTitle)
	}
	// The search index follows a rename written after the migration.
	if _, err := f.s.DB().Exec(`UPDATE payment_requests SET short_title=? WHERE id=?`, "Arati "+withZWJ, plain); err != nil {
		t.Fatal(err)
	}
	if ids := queueFix2Requests(t, f.s, f.requester, ScopeAll, "Arati "+without); !slices.Contains(ids, plain) {
		t.Fatalf("after an edit, search finds %v, want %d", ids, plain)
	}
}

// r2b-U4, br1-U6: a decided cancellation leaves no stale columns behind. A
// decline clears pre_cancel_status; an accepted cancellation clears the
// reservation holder. (An outright cancel is only from approved or Accounts
// review, which nobody holds.)
func TestQueueFix2CancellationClearsStaleColumns(t *testing.T) {
	f := newReviewFixture(t)
	ctx := t.Context()
	column := func(id int64) (pre string, holder any) {
		if err := f.s.DB().QueryRow(`SELECT pre_cancel_status, processing_by FROM payment_requests WHERE id=?`, id).Scan(&pre, &holder); err != nil {
			t.Fatal(err)
		}
		return pre, holder
	}
	ask := func(status string, holder any) int64 {
		row := requestRow{"status": status, "requester_id": f.requester.ID}
		if holder != nil {
			row["processing_by"], row["processing_at"] = holder, sqlNow
		}
		id := f.inReview(t, row)
		if err := f.s.RequestCancellation(ctx, f.requester, id, "Bought it elsewhere"); err != nil {
			t.Fatal(err)
		}
		return id
	}

	declined := ask("approved", nil)
	if err := f.s.DecideCancellation(ctx, f.manager, declined, false, "Still needed", queueFix2Revision(t, f.s, declined)); err != nil {
		t.Fatal(err)
	}
	if pre, _ := column(declined); pre != "" || requestStatus(t, f.s, declined) != "approved" {
		t.Fatalf("declined: pre_cancel_status %q, status %s; want '' and approved", pre, requestStatus(t, f.s, declined))
	}

	backToHolder := ask("processing", f.acc1.ID)
	if err := f.s.DecideCancellation(ctx, f.manager, backToHolder, false, "Still needed", queueFix2Revision(t, f.s, backToHolder)); err != nil {
		t.Fatal(err)
	}
	if pre, holder := column(backToHolder); pre != "" || holder == nil || requestStatus(t, f.s, backToHolder) != "processing" {
		t.Fatalf("declined from processing: pre %q holder %v status %s; want '', the holder, processing", pre, holder, requestStatus(t, f.s, backToHolder))
	}

	accepted := ask("processing", f.acc1.ID)
	if err := f.s.DecideCancellation(ctx, f.manager, accepted, true, "", queueFix2Revision(t, f.s, accepted)); err != nil {
		t.Fatal(err)
	}
	if pre, holder := column(accepted); pre != "" || holder != nil {
		t.Fatalf("accepted: pre %q holder %v; want '' and none", pre, holder)
	}

	// The holder's queue no longer counts either.
	if _, set := queueFix2Tab(t, f.s, f.acc1, "processing", ""); set.Counts.ReservedByOthers+set.Counts.ReservedByMe != 1 {
		t.Fatalf("reservations left: mine %d, others %d; want the one declined back to processing", set.Counts.ReservedByMe, set.Counts.ReservedByOthers)
	}
}

func queueFix2Revision(t *testing.T, s *Store, id int64) string {
	t.Helper()
	r, err := s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.RequestEditRevision(t.Context(), r)
	if err != nil {
		t.Fatal(fmt.Errorf("revision: %w", err))
	}
	return rev
}
