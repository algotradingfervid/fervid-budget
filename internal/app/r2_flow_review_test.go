package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// A statutory payment outside the budget says so on the payments list and
// the payment's own page, rather than a bare "/"; a budget payment still
// names its project and head.
func TestR2FlowOutsideBudgetOnPaymentScreens(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	s.loginAdmin()
	var tdsPay, budgetPay int64
	if err := s.st.DB().QueryRow(`SELECT p.id FROM payments p JOIN payment_requests r ON r.id=p.request_id WHERE r.number=?`, requestNumber(903)).Scan(&tdsPay); err != nil {
		t.Fatal(err)
	}
	if err := s.st.DB().QueryRow(`SELECT p.id FROM payments p JOIN payment_requests r ON r.id=p.request_id WHERE r.number=?`, requestNumber(901)).Scan(&budgetPay); err != nil {
		t.Fatal(err)
	}
	row := func(page string, id int64) string {
		link := `<a href="/payments/` + strconvFormat(id) + `">`
		i := strings.Index(page, link)
		if i < 0 {
			t.Fatalf("no link to payment %d", id)
		}
		return page[i : i+strings.Index(page[i:], "</a>")]
	}
	list := s.get("/payments?month=2026-11") + s.get("/payments?month=2026-10")
	if got := row(list, tdsPay); !strings.Contains(got, "Outside the budget") {
		t.Fatalf("payments list row for the TDS payment: %s", got)
	}
	if got := row(list, budgetPay); strings.Contains(got, "Outside the budget") || !strings.Contains(got, " / ") {
		t.Fatalf("payments list row for the budget payment: %s", got)
	}
	detail := s.get("/payments/" + strconvFormat(tdsPay))
	mustContain(t, "TDS payment page", detail, "Outside the budget")
	mustNotContain(t, "TDS payment page", detail, "<dd> / </dd>", `class="rh-meta"> / `)
}

// r2FlowChangeUnderneath changes a decision field of the request after the
// Accounts Manager's review page was drawn.
func r2FlowChangeUnderneath(t *testing.T, f reviewAppFixture) {
	t.Helper()
	if _, err := f.s.st.DB().Exec(`UPDATE payment_requests SET purpose='Panel wiring and earthing' WHERE id=?`, f.id); err != nil {
		t.Fatal(err)
	}
}

// Ruling R2-17 on the Accounts review page: a stale approve comes back at the
// current revision, with what changed and what was typed, and the next save
// goes through.
func TestR2FlowStaleAccountsApproveComesBackCurrent(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	form := f.approveForm(t, "2,000")
	r2FlowChangeUnderneath(t, f)
	resp := s.postForm(f.path("accounts-approve"), form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "stale approve", body, "What changed since you opened it", "Pay before Friday — vendor is holding delivery.")
	if !strings.Contains(strings.ToLower(body), "changed while you were reviewing it") {
		t.Fatal("the stale approve does not say the request changed")
	}
	redrawn := requestRevisionFromPage(t, body)
	if now := requestRevisionFromPage(t, s.get(f.path("accounts-review"))); redrawn != now {
		t.Fatalf("stale review carries revision %q, want the current %q", redrawn, now)
	}
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("a stale approve changed the status to %q", got)
	}
	// The redrawn page saves.
	form.Set("revision", redrawn)
	requireStatus(t, s.postForm(f.path("accounts-approve"), form), http.StatusSeeOther)
	if got := requestStatusApp(t, s, f.id); got != "processing" {
		t.Fatalf("approve from the redrawn page left status %q", got)
	}
}

// The same for sending back: the comment is kept in the shut window and the
// redrawn page's revision sends it.
func TestR2FlowStaleAccountsSendBackComesBackCurrent(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	seen := requestRevisionFromPage(t, s.get(f.path("accounts-review")))
	r2FlowChangeUnderneath(t, f)
	comment := "Invoice is for Block D, not C"
	resp := s.postForm(f.path("accounts-send-back"), url.Values{"revision": {seen}, "comment": {comment}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "stale send-back", body, "What changed since you opened it", comment+"</textarea>", `id="send-back-sheet" popover`)
	redrawn := requestRevisionFromPage(t, body)
	if redrawn == seen {
		t.Fatal("the stale send-back kept the stale revision")
	}
	requireStatus(t, s.postForm(f.path("accounts-send-back"), url.Values{"revision": {redrawn}, "comment": {comment}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, f.id); got != "pending" {
		t.Fatalf("send-back from the redrawn page left status %q", got)
	}
}

// r2FlowVerbalReview makes the fixture's request a pending urgent one on a
// verbal approval, reviewed by the Accounts Manager (signed in), and returns
// the review form with "I've checked this verbal approval" ticked.
func r2FlowVerbalReview(t *testing.T, f reviewAppFixture) url.Values {
	t.Helper()
	if _, err := f.s.st.DB().Exec(`UPDATE payment_requests SET status='pending', approved_amount=NULL, approved_by=NULL, approved_at=NULL, urgent=1, urgency_reason='Site stops tomorrow',
		invoice_date='2026-07-01', verbal_how='phone', verbal_on=date('now','localtime'), verbal_note='yes on call', verbal_recorded_by=? WHERE id=?`, f.requester.ID, f.id); err != nil {
		t.Fatal(err)
	}
	f.s.login(f.am.Email, amPassword)
	page := f.s.get(f.path("accounts-review"))
	return url.Values{"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {strconvFormat(f.acc.ID)}, "deductions": {"none"}, "checked": {"on"}}
}

const r2FlowCheckedBox = `<input type="checkbox" name="checked" required checked>`

// Review MAJOR 1: after a stale refusal the verbal-approval check comes back
// unticked, because what was checked is no longer what is shown.
func TestR2FlowStaleVerbalReviewUnticksTheCheck(t *testing.T) {
	f := newReviewAppFixture(t)
	form := r2FlowVerbalReview(t, f)
	r2FlowChangeUnderneath(t, f)
	resp := f.s.postForm(f.path("accounts-approve"), form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "stale verbal review", body, "What changed since you opened it", "I've checked this verbal approval")
	mustNotContain(t, "stale verbal review", body, r2FlowCheckedBox)
}

// Positive control: any other refusal keeps the tick.
func TestR2FlowRefusedVerbalReviewKeepsTheCheck(t *testing.T) {
	f := newReviewAppFixture(t)
	form := r2FlowVerbalReview(t, f)
	form.Del("deductions")
	resp := f.s.postForm(f.path("accounts-approve"), form)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "refused verbal review", responseBody(t, resp), r2FlowCheckedBox)
}

// Review m6: /accounts-review pages, and its count and total are the whole
// list's, equal to the nav badge, not the rows on the page.
func TestR2FlowAccountsReviewListPages(t *testing.T) {
	f := newReviewAppFixture(t) // one ₹1,00,000 request already waiting
	for i := 0; i < accountsReviewPageSize; i++ {
		f.s.insertRequest(t, map[string]any{
			"number": requestNumber(2000 + i), "status": "accounts_review", "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOf(t, f.s, f.headID), "head_id": f.headID, "amount": int64(100), "purpose": "Spares",
			"short_title": "Spares", "vendor_id": f.vendorID, "vendor_payee": "", "requester_id": f.requester.ID, "manager_id": f.approverID,
			"approved_amount": int64(100), "approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
		})
	}
	total := accountsReviewPageSize + 1
	f.s.login(f.am.Email, amPassword)
	page := f.s.get("/accounts-review")
	// ₹1,00,000 + 100 × ₹1.
	mustContain(t, "first page", page, fmt.Sprintf(`Waiting review</span><span class="metric-value">%d</span>`, total),
		"₹1,00,100.00", fmt.Sprintf("Showing 1–%d of %d", accountsReviewPageSize, total), "Next →",
		fmt.Sprintf(`Accounts review<span class="n">%d</span>`, total))
	if n := strings.Count(page, `class="btn small`); n != accountsReviewPageSize {
		t.Fatalf("the first page lists %d rows, want %d", n, accountsReviewPageSize)
	}
	next := f.s.get(fmt.Sprintf("/accounts-review?offset=%d", accountsReviewPageSize))
	mustContain(t, "second page", next, fmt.Sprintf("Showing %d–%d of %d", total, total, total), "← Previous")
}

// Final minors: a stale statutory edit names what the form said in the
// attachment reason, and each typed project line by project, head and amount.
func TestR2FlowStaleStatutoryNotesNameReasonAndLines(t *testing.T) {
	f := newStatutoryFixture(t)
	if err := f.s.st.SetAppSetting(f.s.ctx, f.s.admin(), "require_attachments", "1"); err != nil {
		t.Fatal(err)
	}
	form := f.epfForm("68,000", "1,78,000")
	form.Set("attachment_exception_reason", "Challan not issued yet")
	id := createdID(t, f.s.postForm("/requests", form))
	path := fmt.Sprintf("/requests/%d/edit", id)
	seen := requestRevisionFromPage(t, f.s.get(path))
	// The same requester saves other lines and another reason in a second tab.
	other := f.epfForm("1,00,000", "1,46,000")
	other.Set("attachment_exception_reason", "Portal down today")
	other.Set("revision", seen)
	requireStatus(t, f.s.postForm(path, other), http.StatusSeeOther)
	form.Set("revision", seen)
	resp := f.s.postForm(path, form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "stale statutory notes", body, `value="Portal down today"`, "You typed: Challan not issued yet",
		"You typed: Operations HQ / Rent HQ 68,000.00, Operations Metro / Rent Metro 1,78,000.00")
}

// Re-check A: a stale statutory edit shows what somebody else changed as it is
// now, with what the form said beside it, keeps what only the requester
// changed, and saving it again keeps the new approver.
func TestR2FlowStaleStatutoryEditKeepsOthersChanges(t *testing.T) {
	f := newStatutoryFixture(t)
	m2 := seedThirdApprover(t, f.s)
	id := createdID(t, f.s.postForm("/requests", f.tdsForm()))
	path := fmt.Sprintf("/requests/%d/edit", id)
	seen := requestRevisionFromPage(t, f.s.get(path))
	if err := f.s.st.ReassignRequest(f.s.ctx, f.s.admin(), id, m2, "Kavita is on leave", true); err != nil {
		t.Fatal(err)
	}
	form := f.tdsForm()
	form.Set("revision", seen)
	form.Set("purpose", "TDS for October 2026, corrected")
	resp := f.s.postForm(path, form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "stale statutory edit", body, fmt.Sprintf(`<option value="%d" selected>`, m2), "You typed: Kavita Rao",
		`value="TDS for October 2026, corrected"`, "What changed since you opened it")
	mustNotContain(t, "stale statutory edit", body, fmt.Sprintf(`<option value="%d" selected>`, f.approver))

	form.Set("revision", requestRevisionFromPage(t, body))
	form.Set("manager_id", strconvFormat(m2))
	requireStatus(t, f.s.postForm(path, form), http.StatusSeeOther)
	got, _ := f.s.st.Request(f.s.ctx, id)
	if got.ManagerID != m2 || got.Purpose != "TDS for October 2026, corrected" {
		t.Fatalf("after the second save: manager %d (want %d), purpose %q", got.ManagerID, m2, got.Purpose)
	}
}
