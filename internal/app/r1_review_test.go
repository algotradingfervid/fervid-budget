package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// Round-1 fixes on the review side: USR-01 (R1-10), INP-02 and INP-01.

// installmentBackInReview approves the fixture's ₹1,00,000 request with TDS
// ₹2,000 to acc, who pays ₹48,000 to the bank as an installment, so ₹50,000
// is settled and the request is back in Accounts review (spec R1).
func (f reviewAppFixture) installmentBackInReview(t *testing.T) {
	t.Helper()
	f.s.login(f.am.Email, amPassword)
	resp := f.s.postForm(f.path("accounts-approve"), f.approveForm(t, "2,000"))
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if _, err := f.s.st.RecordPaymentForRequest(f.s.ctx, f.acc, f.id, store.PaymentInput{PaidOn: time.Now().Format(time.DateOnly), Amount: 4800000,
		PaymentMode: "neft", ReferenceNo: "UTR-R1"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	if got := requestStatusApp(t, f.s, f.id); got != "accounts_review" {
		t.Fatalf("after the installment status = %q, want accounts_review", got)
	}
}

// USR-01 / R1-10: the re-review works from the ₹50,000 unpaid balance,
// shows the ₹2,000 TDS already deducted as read-only history, offers no
// suggestion (spec R7), and a deduction entered now reaches the assignee's
// queue and payment entry instead of being dropped.
func TestR1ReviewReReviewShowsUnpaidBalance(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	f.installmentBackInReview(t)

	page := s.get(f.path("accounts-review"))
	mustContain(t, "re-review", page, `data-gross="5000000"`, "Unpaid balance (gross)", "Paid earlier", "− ₹50,000.00",
		"Already deducted on earlier payments. These can't be changed.", "TDS 194C at 2% · paid ", "₹2,000.00",
		"come off the ₹50,000.00 unpaid balance and go on the next payment.", "The request completes at ₹1,00,000.00.")
	net := between(t, page, `<span class="l">Net to transfer</span>`, "</div>")
	mustContain(t, "net to transfer", net, "₹50,000.00")
	mustNotContain(t, "re-review", page, "Suggested from the vendor master", `name="ded_amount" aria-label="Amount" value="2,000"`)

	resp := s.postForm(f.path("accounts-approve"), url.Values{
		"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)},
		"deductions": {"deduct"}, "ded_kind": {"tds"}, "ded_section": {"194C"}, "ded_rate": {"2"}, "ded_amount": {"1,000"}, "ded_note": {""},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()

	s.login(f.acc.Email, accPassword)
	mustContain(t, "assigned to me", s.get("/accounts-queue?tab=mine"), "₹49,000.00", "of ₹50,000.00 · TDS ₹1,000.00")
	entry := s.get(fmt.Sprintf("/payments/new?request=%d", f.id))
	mustContain(t, "payment entry", entry, "What to transfer", "Unpaid balance (gross)", "₹50,000.00", `data-approved="4900000"`,
		"The request will complete at ₹1,00,000.00")
	if _, err := s.st.RecordPaymentForRequest(s.ctx, f.acc, f.id, store.PaymentInput{PaidOn: time.Now().Format(time.DateOnly), Amount: 4900000,
		PaymentMode: "neft", ReferenceNo: "UTR-R2"}, "settled", "", nil); err != nil {
		t.Fatalf("paying the new net: %v", err)
	}
	if got := requestStatusApp(t, s, f.id); got != "completed" {
		t.Fatalf("status = %q, want completed", got)
	}
	detail := s.get(fmt.Sprintf("/requests/%d", f.id))
	block := between(t, detail, `id="deductions-outcome"`, "</section>")
	mustContain(t, "payment outcome", block, "Payment outcome", "₹2,000.00", "₹1,000.00", "₹97,000.00")
}

// The net block's refusal speaks of the unpaid balance after an
// installment.
func TestR1ReviewReReviewRefusalNamesTheBalance(t *testing.T) {
	f := newReviewAppFixture(t)
	f.installmentBackInReview(t)
	page := f.s.get(f.path("accounts-review"))
	resp := f.s.postForm(f.path("accounts-approve"), url.Values{
		"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)},
		"deductions": {"deduct"}, "ded_kind": {"tds"}, "ded_section": {""}, "ded_rate": {""}, "ded_amount": {"60,000"}, "ded_note": {""},
	})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400\n%s", resp.StatusCode, firstLines(body))
	}
	mustContain(t, "refusal", body, "Net to transfer must be more than ₹0", "more than the unpaid balance")
}

// INP-02: a vendor rate that is not a percentage from 0 to 100 suggests
// nothing; a valid one still does.
func TestR1ReviewInvalidVendorRateSuggestsNothing(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	setRate := func(rate string) {
		t.Helper()
		if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE vendors SET tds_rate=? WHERE id=?`, rate, f.vendorID); err != nil {
			t.Fatal(err)
		}
	}
	for _, rate := range []string{"NaN", "Inf", "+Inf", "-Inf", "abc", "150", "100.5", "1e1", "0x1p2", "-2", "0", ""} {
		setRate(rate)
		page := s.get(f.path("accounts-review"))
		mustNotContain(t, "rate "+rate, page, "Suggested from the vendor master", "% on file", "TDS 194C at")
		net := between(t, page, `<span class="l">Net to transfer</span>`, "</div>")
		mustContain(t, "rate "+rate+" net", net, "₹1,00,000.00")
	}
	setRate("2.5%")
	mustContain(t, "rate 2.5%", s.get(f.path("accounts-review")),
		"Suggested from the vendor master: 194C at 2.5% of ₹1,00,000.00.", `value="2,500"`, "TDS 194C at 2.5% on file")
}

func TestR1ReviewRatePercent(t *testing.T) {
	for rate, want := range map[string]int64{"2": 200000, "2%": 200000, " 0.75 ": 75000, "100": 10000000, "0": 0,
		"NaN": 0, "Inf": 0, "1e1": 0, "101": 0, "-1": 0, "abc": 0, "": 0} {
		if got := rateAmount(10000000, rate); got != want {
			t.Errorf("rateAmount(₹1,00,000, %q) = %d, want %d", rate, got, want)
		}
	}
}

// splitLines is an EPF form with n project lines of ₹100 each.
func (f statutoryFixture) splitLines(n int) url.Values {
	v := f.epfForm()
	v.Del("split_project_id")
	v.Del("split_head_id")
	for i := 0; i < n; i++ {
		v.Add("split_project_id", strconvFormat(f.hqProject))
		v.Add("split_head_id", strconvFormat(f.hqHead))
		v.Add("split_amount", "100")
	}
	v.Set("amount", fmt.Sprint(n*100))
	return v
}

// INP-01: the split editor never draws more than store.MaxSplitLines lines.
func TestR1ReviewStatutorySplitRowLimit(t *testing.T) {
	f := newStatutoryFixture(t)
	q := f.splitLines(store.MaxSplitLines + 1)
	resp := f.s.htmxGet("/requests/new/statutory-fields?" + q.Encode())
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("fields with %d lines: status %d, want 400", store.MaxSplitLines+1, resp.StatusCode)
	}
	mustContain(t, "too many lines", body, store.MsgTooManySplitLines)
	mustNotContain(t, "too many lines", body, `name="split_project_id"`)

	// At the limit the lines are drawn, and "Add project" gives way to the limit.
	q = f.splitLines(store.MaxSplitLines)
	q.Set("split_op", "add")
	body = responseBody(t, f.s.htmxGet("/requests/new/statutory-fields?"+q.Encode()))
	if n := strings.Count(body, `name="split_project_id"`); n != store.MaxSplitLines {
		t.Fatalf("at the limit %d lines are drawn, want %d", n, store.MaxSplitLines)
	}
	mustContain(t, "at the limit", body, store.MsgTooManySplitLines)
	mustNotContain(t, "at the limit", body, "＋ Add project")

	// Saving more lines than that is refused, and the form comes back bounded.
	resp = f.s.postForm("/requests", f.splitLines(store.MaxSplitLines+1))
	body = responseBody(t, resp)
	if resp.StatusCode == http.StatusSeeOther || resp.StatusCode >= 500 {
		t.Fatalf("saving %d lines: status %d, want the form again", store.MaxSplitLines+1, resp.StatusCode)
	}
	mustContain(t, "refused save", body, store.MsgTooManySplitLines)
	if n := strings.Count(body, `name="split_project_id"`); n > store.MaxSplitLines {
		t.Fatalf("the refused form draws %d lines", n)
	}
	var n int
	if err := f.s.st.DB().QueryRowContext(f.s.ctx, `SELECT COUNT(*) FROM payment_requests WHERE type='statutory'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d statutory requests saved, want none", n)
	}

	// Positive control: two lines still work.
	two := f.splitLines(2)
	createdID(t, f.s.postForm("/requests", two))
}

// R1-10 on the request page: while the balance waits for payment with new
// lines, the earlier payment's lines stay visible as read-only history.
func TestR1ReviewRequestPageKeepsEarlierDeductions(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	f.installmentBackInReview(t)
	page := s.get(f.path("accounts-review"))
	resp := s.postForm(f.path("accounts-approve"), url.Values{
		"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)},
		"deductions": {"deduct"}, "ded_kind": {"gst"}, "ded_section": {""}, "ded_rate": {""}, "ded_amount": {"1,800"}, "ded_note": {""},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()

	block := between(t, s.get(fmt.Sprintf("/requests/%d", f.id)), `id="deductions-outcome"`, "</section>")
	history := between(t, block, "data-applied-deductions", "</div></div>")
	mustContain(t, "earlier deductions", history, "Already deducted on earlier payments", "TDS 194C at 2% · paid ", "₹2,000.00")
	mustNotContain(t, "earlier deductions", history, "GST")
	mustContain(t, "pending deductions", block, "What to transfer", "Unpaid balance (gross)", "GST", "− ₹1,800.00", "₹48,200.00")
}

// Spec R3: send-back deletes the deductions entered, and the sheet says so.
func TestR1ReviewSendBackSheetSaysDeductionsAreCleared(t *testing.T) {
	f := newReviewAppFixture(t)
	f.s.login(f.am.Email, amPassword)
	sheet := between(t, f.s.get(f.path("accounts-review")), `id="send-back-sheet"`, "</form>")
	mustContain(t, "send-back sheet", sheet,
		"The deductions entered here are cleared. The next review starts again from the vendor master.")
	mustNotContain(t, "send-back sheet", sheet, "kept as a draft")
}

// R1-10 on the review list: after an installment a row and the total show
// the unpaid balance, with the approved amount as secondary text.
func TestR1ReviewListShowsUnpaidBalance(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	list := s.get("/accounts-review")
	mustNotContain(t, "list before payment", list, "unpaid of")
	mustContain(t, "list before payment", list, `<span class="metric-foot">₹1,00,000.00</span>`)

	f.installmentBackInReview(t)
	list = s.get("/accounts-review")
	row := between(t, list, `<td class="num" data-label="Amount">`, "</td>")
	mustContain(t, "row amount", row, "₹50,000.00", "unpaid of ₹1,00,000.00 approved")
	card := between(t, list, `<span class="rc-amt">`, "</a>")
	mustContain(t, "phone card", card, "₹50,000.00", "unpaid of ₹1,00,000.00 approved")
	mustContain(t, "total", list, `<span class="metric-foot">₹50,000.00 unpaid</span>`, "1 waiting · ₹50,000.00 unpaid")
}
