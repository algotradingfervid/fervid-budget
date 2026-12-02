package app

// The CR-03/05 screens against the approved mock-up
// (mockups/change-requests/cr-03-05-accounts-manager.html): the fixes from the
// UI review, each checked on the rendered HTML.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// approveToLakshmi approves the fixture request with ₹2,000 TDS and assigns
// it to the Accounts colleague, as the Accounts Manager.
func (f reviewAppFixture) approveToLakshmi(t *testing.T) {
	t.Helper()
	f.s.login(f.am.Email, amPassword)
	requireStatus(t, f.s.postForm(f.path("accounts-approve"), f.approveForm(t, "2,000")), http.StatusSeeOther)
}

// Item 1: the approve-and-assign history line reads as the Wording table, with
// the net and the quoted note, and no struck-out field changes.
func TestFXCApproveAndAssignHistoryReadsAsTheMockUp(t *testing.T) {
	f := newReviewAppFixture(t)
	f.approveToLakshmi(t)
	page := f.s.get(fmt.Sprintf("/requests/%d", f.id))
	entry := between(t, page, "Priya Nair approved it for payment with TDS ₹2,000.00 (194C) and assigned it to Lakshmi Iyer", "</li>")
	mustContain(t, "approve-and-assign entry", entry, "<p>Net to transfer ₹98,000.00.</p>", "<p>“Pay before Friday — vendor is holding delivery.”</p>")
	mustNotContain(t, "approve-and-assign entry", entry, "tl-change", `class="was"`)
}

// Item 14: a manager's approval reads "approved it for", with "Now waiting for
// Accounts review." as its body.
func TestFXCManagerApprovalLineReadsApprovedItFor(t *testing.T) {
	f := newReviewAppFixture(t)
	if _, err := f.s.st.DB().Exec(`INSERT INTO audit_log(actor_id,actor_name,action,entity_type,entity_id,summary) VALUES(?,?,?,?,?,?)`,
		f.approverID, "Kavita Rao", "approve", "payment_request", f.id,
		"Kavita Rao approved request "+requestNumber(141)+" for ₹1,00,000.00. Now waiting for Accounts review."); err != nil {
		t.Fatal(err)
	}
	f.s.login(f.am.Email, amPassword)
	page := f.s.get(fmt.Sprintf("/requests/%d", f.id))
	entry := between(t, page, "Kavita Rao approved it for ₹1,00,000.00</b>", "</li>")
	mustContain(t, "approval entry", entry, "<p>Now waiting for Accounts review.</p>")
	mustNotContain(t, "request page", page, "approved request "+requestNumber(141))
}

// Item 2: every CR-03/05 audit action has a person's label and phrase, and
// the payment page's trail never prints the raw action.
func TestFXCNewAuditActionsHaveLabels(t *testing.T) {
	for _, action := range []string{"accounts_approve", "accounts_return", "continue_payment", "cancel_decline"} {
		if got := actionText(action); got == action || strings.Contains(got, "_") {
			t.Errorf("actionText(%q) = %q", action, got)
		}
		if got := auditPhrase(action); strings.Contains(got, "_") {
			t.Errorf("auditPhrase(%q) = %q", action, got)
		}
	}
	f := newReviewAppFixture(t)
	f.approveToLakshmi(t)
	f.s.login(f.acc.Email, accPassword)
	requireStatus(t, f.s.postPayment(deductionsPaymentForm(f.id, "98,000.00")), http.StatusSeeOther)
	var payID int64
	if err := f.s.st.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, f.id).Scan(&payID); err != nil {
		t.Fatal(err)
	}
	trail := between(t, f.s.get(fmt.Sprintf("/payments/%d", payID)), "Full trail, request to payment", "action-bar")
	mustContain(t, "payment trail", trail, "Priya Nair approved it for payment and assigned it")
	mustNotContain(t, "payment trail", trail, "accounts_approve")
}

// Item 3: a payment that carried deductions leads with what left the bank and
// says what it settled; the old "outside this system" wording is gone.
func TestFXCPaymentDetailShowsBankAndDeductions(t *testing.T) {
	s, reqID := deductionsAppFixture(t)
	entry := s.get(fmt.Sprintf("/payments/new?request=%d", reqID))
	mustNotContain(t, "payment entry with deductions", entry, "This system does no tax arithmetic")
	requireStatus(t, s.postPayment(deductionsPaymentForm(reqID, "98,000.00")), http.StatusSeeOther)
	var payID int64
	if err := s.st.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, reqID).Scan(&payID); err != nil {
		t.Fatal(err)
	}
	page := s.get(fmt.Sprintf("/payments/%d", payID))
	mustContain(t, "payment page", page, `<span class="rh-amt">₹98,000.00</span>`,
		`<span class="l">Settled by this payment</span><span class="v">₹1,00,000.00</span>`,
		"Fully settled at ₹1,00,000.00 (₹98,000.00 bank &#43; ₹2,000.00 TDS)")
	mustNotContain(t, "payment page", page, "recorded with this payment", `<span class="l">Paid</span>`)
}

// Item 4: the over-net banner is worded from the Wording table and the
// "You will be asked…" note is only for a bank amount below the net.
func TestFXCOverNetBannerWording(t *testing.T) {
	s, reqID := deductionsAppFixture(t)
	page := s.get(fmt.Sprintf("/payments/new?request=%d", reqID))
	mustContain(t, "payment entry", page, `data-diff-over="{paid} is more than the net to transfer of ₹98,000.00."`,
		`data-less-note="You will be asked whether this settles the obligation in full or leaves a balance due."`)
	mustNotContain(t, "payment entry", page, "data-other-note")
}

// Item 5: with Accounts review on, the queue shows no "unclaimed / reserved
// by" tiles (N8; mock-up C has none).
func TestFXCQueueTilesFollowN8(t *testing.T) {
	f := newReviewAppFixture(t)
	f.approveToLakshmi(t)
	f.s.login(f.acc.Email, accPassword)
	page := f.s.get("/accounts-queue")
	mustContain(t, "queue", page, "Assigned to me")
	mustNotContain(t, "queue", page, `metric-label">Approved, unclaimed`, `metric-label">Reserved by you`, `metric-label">Reserved by others`)
}

// Item 6: on phones the review list and "Assigned to me" are request cards
// with the amount (or the net) top right, and the tiles stay on desktop.
func TestFXCPhoneCards(t *testing.T) {
	f := newReviewAppFixture(t)
	f.s.login(f.am.Email, amPassword)
	list := f.s.get("/accounts-review")
	mustContain(t, "review list", list, `class="metric-strip d-only"`, `class="req-list m-only"`,
		`<span class="rc-amt">₹1,00,000.00</span>`, "Approved by Kavita Rao")
	f.approveToLakshmi(t)
	f.s.login(f.acc.Email, accPassword)
	queue := f.s.get("/accounts-queue?tab=mine")
	mustContain(t, "assigned to me", queue, `class="req-list m-only"`, `<span class="rc-amt">₹98,000.00</span>`,
		"net of TDS ₹2,000.00 · approved ₹1,00,000.00", "Assigned to you by Priya Nair")
}

// Item 8: the payment entry page belongs to the Accounts queue in the nav, and
// the review form's posts to Accounts review.
func TestFXCPaymentEntryHighlightsTheQueue(t *testing.T) {
	for path, want := range map[string]string{
		"/payments/new":                   "accounts-queue",
		"/requests/42/accounts-approve":   "accounts-review",
		"/requests/42/accounts-send-back": "accounts-review",
		"/requests/42/accounts-review":    "accounts-review",
		"/payments/42":                    "payments",
		"/requests/42":                    "requests-list",
	} {
		if got := activeNavKey(path); got != want {
			t.Errorf("activeNavKey(%q) = %q, want %q", path, got, want)
		}
	}
}

// Items 9 and 10: the review page carries the per-line hint slot, the full
// "Check before you approve" list (collapsed on phones) and people's dates.
func TestFXCCheckBeforeYouApprove(t *testing.T) {
	f := newReviewAppFixture(t)
	if err := draftSetBudget(f.s.st, f.s.ctx, f.s.admin(), f.headID, currentMonthForTest(), 30000000); err != nil {
		t.Fatal(err)
	}
	f.s.login(f.am.Email, amPassword)
	page := f.s.get(f.path("accounts-review"))
	mustContain(t, "review page", page, "data-line-hint", "data-collapse-phone",
		"No other request with this vendor and invoice number.",
		"TDS 194C at 2% on file",
		"4 checks, no duplicate",
		"raised by Sneha Pillai on "+time.Now().Format("2 January 2006"))
	mustNotContain(t, "review page", page, "on "+time.Now().Format("2006-01-02"))
}

// Review follow-up 1: what is left of the head's budget shows only to a
// reader who may see the variance grid.
func TestFXCBudgetLeftNeedsGridView(t *testing.T) {
	f := newReviewAppFixture(t)
	if err := draftSetBudget(f.s.st, f.s.ctx, f.s.admin(), f.headID, currentMonthForTest(), 30000000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, f.s)
	left := "₹3,00,000.00 left in " + time.Now().Format("January")
	// The seeded Accounts Manager role may open the grid; take that away.
	var roleID int64
	if err := f.s.st.DB().QueryRow(`SELECT id FROM roles WHERE name='Accounts Manager'`).Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	grants, scopes, err := f.s.st.RolePermissions(f.s.ctx, roleID)
	if err != nil {
		t.Fatal(err)
	}
	var kept []store.Grant
	for _, g := range grants {
		if g != (store.Grant{Resource: "grid", Action: "view"}) {
			kept = append(kept, g)
		}
	}
	if len(kept) != len(grants)-1 {
		t.Fatalf("the Accounts Manager role should hold grid:view to start with: %v", grants)
	}
	if err := f.s.st.UpdateRolePermissions(f.s.ctx, f.s.admin(), roleID, kept, scopes); err != nil {
		t.Fatal(err)
	}
	f.s.login(f.am.Email, amPassword)
	mustNotContain(t, "review page without grid:view", f.s.get(f.path("accounts-review")), left, "left in ", "No budget set")
	f.s.grantAlso(f.am.ID, "Grid readers", []store.Grant{{Resource: "grid", Action: "view"}}, nil)
	f.s.login(f.am.Email, amPassword)
	mustContain(t, "review page with grid:view", f.s.get(f.path("accounts-review")), left)
}

// Review follow-up 3: a payment with deductions says on its trail what went
// to the bank and what it settled.
func TestFXCPaymentTrailNamesBankAndSettled(t *testing.T) {
	s, reqID := deductionsAppFixture(t)
	requireStatus(t, s.postPayment(deductionsPaymentForm(reqID, "98,000.00")), http.StatusSeeOther)
	var payID int64
	if err := s.st.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, reqID).Scan(&payID); err != nil {
		t.Fatal(err)
	}
	trail := between(t, s.get(fmt.Sprintf("/payments/%d", payID)), "Full trail, request to payment", "action-bar")
	mustContain(t, "payment trail", trail, "Recorded payment ₹98,000.00 to the bank (settles ₹1,00,000.00)")
	mustNotContain(t, "payment trail", trail, "Recorded payment ₹1,00,000.00")
}

// Item 11: "＋ Add project" adds a line even while one is still empty, and
// item 14: a typed split amount comes back formatted.
func TestFXCAddProjectWithAnEmptyLine(t *testing.T) {
	f := newStatutoryFixture(t)
	q := url.Values{"statutory_category": {"epf"}, "amount": {"2,46,000"}, "split_op": {"add"},
		"split_project_id": {""}, "split_head_id": {""}, "split_amount": {""}}
	two := responseBody(t, f.s.htmxGet("/requests/new/statutory-fields?"+q.Encode()))
	if n := strings.Count(two, `name="split_project_id"`); n != 2 {
		t.Fatalf("after adding a project there are %d lines, want 2", n)
	}
	// Typing into the first line re-draws the form: the empty second line
	// stays, and the typed amount comes back formatted.
	q = url.Values{"statutory_category": {"epf"}, "amount": {"2,46,000"},
		"split_project_id": {strconvFormat(f.hqProject), ""}, "split_head_id": {strconvFormat(f.hqHead), ""}, "split_amount": {"100000", ""}}
	redrawn := responseBody(t, f.s.htmxGet("/requests/new/statutory-fields?"+q.Encode()))
	if n := strings.Count(redrawn, `name="split_project_id"`); n != 2 {
		t.Fatalf("after a re-draw there are %d lines, want 2", n)
	}
	mustContain(t, "typed split amount", redrawn, `value="1,00,000.00"`)
}

// Item 12: the statutory form uses the request form's uploader.
func TestFXCStatutoryUploader(t *testing.T) {
	f := newStatutoryFixture(t)
	page := f.s.get("/requests/new?type=statutory")
	up := between(t, page, `<div class="uploader">`, "</div>\n")
	mustContain(t, "statutory uploader", page, `<div class="uploader">`)
	mustContain(t, "statutory uploader", up, `<div class="up-ico" aria-hidden="true">⇪`)
	mustNotContain(t, "statutory page", page, `class="uploader" style=`)
}

// Item 13: "Oldest" turns amber only after a day.
func TestFXCOldestTileAmberOnlyAfterADay(t *testing.T) {
	f := newReviewAppFixture(t)
	f.s.login(f.am.Email, amPassword)
	mustNotContain(t, "fresh review list", f.s.get("/accounts-review"), `class="metric warn"`)
	if _, err := f.s.st.DB().Exec(`UPDATE payment_requests SET approved_at=datetime('now','-2 days') WHERE id=?`, f.id); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "old review list", f.s.get("/accounts-review"), `class="metric warn"`)
}

// Item 14: the Accounts review pill has no dot wherever it appears.
func TestFXCReviewPillHasNoDot(t *testing.T) {
	if got := statusPill(store.Request{Status: "accounts_review"}, 0).Class; got != "review no-dot" {
		t.Fatalf("accounts_review pill class = %q, want %q", got, "review no-dot")
	}
}
