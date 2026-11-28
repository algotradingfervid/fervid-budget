package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"
)

// CR-06: the "deductions applicable" switch on the Accounts review form
// (plan rules D1–D7).

const (
	cr06NoneChecked   = `value="none" required checked`
	cr06DeductChecked = `value="deduct" required checked`
)

// cr06Request inserts a ₹50,000 request waiting in Accounts review with the
// given extra columns.
func (f reviewAppFixture) cr06Request(t *testing.T, seq int, cols map[string]any) int64 {
	t.Helper()
	row := map[string]any{
		"number": requestNumber(seq), "status": "accounts_review", "treatment": "budget", "amount": int64(5000000),
		"purpose": "CR-06", "short_title": "CR-06", "requester_id": f.requester.ID, "manager_id": f.approverID,
		"approved_amount": int64(5000000), "approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
	}
	for k, v := range cols {
		row[k] = v
	}
	return f.s.insertRequest(t, row)
}

// cr06Form is a review form for the fixture's request with one line.
func (f reviewAppFixture) cr06Form(t *testing.T, choice, amount string) url.Values {
	t.Helper()
	form := f.approveForm(t, amount)
	form.Set("deductions", choice)
	return form
}

func TestCR06StatutoryReviewDefaultsToNoDeductions(t *testing.T) {
	f := newReviewAppFixture(t)
	id := f.cr06Request(t, 601, map[string]any{"type": "statutory", "vendor_payee": "Income Tax Department",
		"statutory_category": "tds", "statutory_period": "2026-10"})
	f.s.login(f.am.Email, amPassword)
	page := f.s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	mustContain(t, "statutory review", page, "No deductions — transfer the full amount", "Deduct from this payment",
		cr06NoneChecked, "data-deductions-editor")
	mustNotContain(t, "statutory review", page, cr06DeductChecked, "Suggested from the vendor master", `value="194C"`)
	// D6: the server never hides the editor; only the script does.
	mustNotContain(t, "editor", between(t, page, "<div data-deductions-editor", ">"), "hidden")
	// D7: the editor still carries one blank row for a browser without JS.
	mustContain(t, "blank row", page, `name="ded_amount" aria-label="Amount" value=""`)
	net := between(t, page, `<span class="l">Net to transfer</span>`, "</div>")
	mustContain(t, "net", net, "₹50,000.00")
}

// D1 as amended by the lead on 2026-11-28: a statutory request's kept lines
// win, so they are never hidden and then cleared on approve. A statutory
// request still gets no vendor suggestion.
func TestCR06StatutoryKeptDraftOpensOnDeduct(t *testing.T) {
	f := newReviewAppFixture(t)
	id := f.cr06Request(t, 603, map[string]any{"type": "statutory", "vendor_payee": "Income Tax Department",
		"statutory_category": "tds", "statutory_period": "2026-10", "vendor_id": f.vendorID})
	f.s.login(f.am.Email, amPassword)
	page := f.s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	mustContain(t, "statutory, no draft", page, cr06NoneChecked)
	mustNotContain(t, "statutory, no draft", page, cr06DeductChecked, "Suggested from the vendor master", `value="194C"`)

	if _, err := f.s.st.DB().ExecContext(f.s.ctx, `INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order)
		VALUES(?,?,?,?,?,?,?)`, id, "other", "", "", 50000, "Late fee", 0); err != nil {
		t.Fatal(err)
	}
	page = f.s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	mustContain(t, "statutory draft", page, cr06DeductChecked, `value="500"`, `value="Late fee"`)
	mustNotContain(t, "statutory draft", page, cr06NoneChecked, "Suggested from the vendor master")
}

// Positive control: a vendor with 194C at 2% opens on "Deduct" with the
// suggested line.
func TestCR06VendorSuggestionDefaultsToDeduct(t *testing.T) {
	f := newReviewAppFixture(t)
	f.s.login(f.am.Email, amPassword)
	page := f.s.get(f.path("accounts-review"))
	mustContain(t, "vendor review", page, cr06DeductChecked, `value="194C"`, `value="2,000"`,
		"Suggested from the vendor master: 194C at 2%")
	mustNotContain(t, "vendor review", page, cr06NoneChecked)
}

func TestCR06PlainRequestWithoutSuggestionDefaultsToNone(t *testing.T) {
	f := newReviewAppFixture(t)
	id := f.cr06Request(t, 602, map[string]any{"type": "vendor_invoice", "vendor_payee": "Comfort Seating Systems",
		"project_id": projectOf(t, f.s, f.headID), "head_id": f.headID})
	f.s.login(f.am.Email, amPassword)
	page := f.s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	mustContain(t, "plain review", page, cr06NoneChecked)
	mustNotContain(t, "plain review", page, cr06DeductChecked, "Suggested from the vendor master")
}

// D2: "No deductions" ignores every posted line and clears a kept draft.
func TestCR06NoneIgnoresPostedLines(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order)
		VALUES(?,?,?,?,?,?,?)`, f.id, "gst", "", "", 180000, "draft", 0); err != nil {
		t.Fatal(err)
	}
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	mustContain(t, "kept draft", page, cr06DeductChecked, `value="1,800"`) // D1: saved lines open on "Deduct"

	// A refusal for another reason keeps the posted choice.
	form := f.cr06Form(t, "none", "2,000")
	form.Del("assignee_id")
	resp := s.postForm(f.path("accounts-approve"), form)
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "no assignee", body, "Choose who will pay it.", cr06NoneChecked)
	mustNotContain(t, "no assignee", body, cr06DeductChecked)
	// The server-drawn net already leaves the lines out, for a browser without JS.
	net := between(t, body, `<span class="l">Net to transfer</span>`, "</div>")
	mustContain(t, "no assignee net", net, "₹1,00,000.00")
	mustNotContain(t, "no assignee summary", between(t, body, "data-ded-summary", "Net to transfer"), "TDS", "GST", "cmp-row ded")

	// The mirror image: the same refusal on "Deduct" counts the line.
	form = f.cr06Form(t, "deduct", "2,000")
	form.Del("assignee_id")
	resp = s.postForm(f.path("accounts-approve"), form)
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "deduct, no assignee", body, "Choose who will pay it.", cr06DeductChecked)
	mustContain(t, "deduct, no assignee net", between(t, body, `<span class="l">Net to transfer</span>`, "</div>"), "₹98,000.00")
	mustContain(t, "deduct, no assignee summary", between(t, body, "data-ded-summary", "Net to transfer"), "cmp-row ded", "TDS 194C at 2%")

	resp = s.postForm(f.path("accounts-approve"), f.cr06Form(t, "none", "2,000"))
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	ds, err := s.st.RequestDeductions(s.ctx, f.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 0 {
		t.Fatalf("deductions after \"none\" = %+v, want none", ds)
	}
	s.login(f.acc.Email, accPassword)
	queue := s.get("/accounts-queue?tab=mine")
	mustContain(t, "assigned to me", queue, "₹1,00,000.00", "no deductions")
	mustNotContain(t, "assigned to me", queue, "₹98,000.00", "TDS ₹2,000.00", "GST ₹1,800.00")

	// The same on a verbal approval, taken through PayOnVerbalAndAssign.
	verbal := s.insertRequest(t, map[string]any{
		"number": requestNumber(604), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(5000000),
		"purpose": "Generator repair", "short_title": "Generator repair", "vendor_id": f.vendorID, "vendor_payee": "",
		"requester_id": f.requester.ID, "manager_id": f.approverID, "urgent": 1, "urgency_reason": "Generator down",
		"submitted_at": sqlNow, "verbal_how": "phone", "verbal_on": time.Now().Format("2006-01-02"), "verbal_note": "on call", "verbal_recorded_by": f.requester.ID,
	})
	s.login(f.am.Email, amPassword)
	page = s.get(fmt.Sprintf("/requests/%d/accounts-review", verbal))
	resp = s.postForm(fmt.Sprintf("/requests/%d/accounts-approve", verbal), url.Values{
		"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)}, "checked": {"on"},
		"deductions": {"none"}, "ded_kind": {"tds"}, "ded_section": {"194C"}, "ded_rate": {"2"}, "ded_amount": {"1,000"}, "ded_note": {""},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	req, err := s.st.Request(s.ctx, verbal)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "processing" || !req.PaidOnVerbal {
		t.Fatalf("verbal after \"none\": status %q, paid on verbal %v", req.Status, req.PaidOnVerbal)
	}
	if ds, err := s.st.RequestDeductions(s.ctx, verbal); err != nil || len(ds) != 0 {
		t.Fatalf("verbal deductions after \"none\" = %+v (%v), want none", ds, err)
	}
}

// D3: "Deduct" with only blank rows is refused on the field, nothing is
// saved, and the choice is kept.
func TestCR06DeductWithoutLinesIsRefused(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	form := f.cr06Form(t, "deduct", "")
	form.Set("ded_section", "")
	form.Set("ded_rate", "")
	resp := s.postForm(f.path("accounts-approve"), form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400\n%s", resp.StatusCode, firstLines(body))
	}
	mustContain(t, "D3 refusal", body, cr06DeductChecked,
		`<p class="field-error-message" id="ded-error">Add a deduction, or choose No deductions.</p>`,
		"You chose to deduct from this payment, but every deduction line is blank. Nothing was saved.",
		`aria-describedby="ded-error"`, "autofocus", "Pay before Friday")
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("status = %q", got)
	}
	if ds, _ := s.st.RequestDeductions(s.ctx, f.id); len(ds) != 0 {
		t.Fatalf("deductions saved: %+v", ds)
	}
}

// Positive control for D3.
func TestCR06DeductWithLinesSaves(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	resp := s.postForm(f.path("accounts-approve"), f.cr06Form(t, "deduct", "2,000"))
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	ds, err := s.st.RequestDeductions(s.ctx, f.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 1 || ds[0].Amount != 200000 || ds[0].Section != "194C" {
		t.Fatalf("deductions = %+v", ds)
	}
}

// D4: a missing or unknown choice is refused, never guessed.
func TestCR06MissingChoiceIsRefused(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	for _, choice := range []string{"", "yes", "NONE"} {
		form := f.cr06Form(t, choice, "2,000")
		if choice == "" {
			form.Del("deductions")
		}
		resp := s.postForm(f.path("accounts-approve"), form)
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("choice %q: status = %d, want 400\n%s", choice, resp.StatusCode, firstLines(body))
		}
		mustContain(t, "D4 "+choice, body, "Choose whether to deduct anything from this payment.",
			`id="deductions-error"`, `value="2,000"`)
		// With no valid choice the posted line still counts in the drawn net.
		mustContain(t, "D4 net "+choice, between(t, body, `<span class="l">Net to transfer</span>`, "</div>"), "₹98,000.00")
		mustContain(t, "D4 summary "+choice, between(t, body, "data-ded-summary", "Net to transfer"), "cmp-row ded", "TDS 194C at 2%")
		if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
			t.Fatalf("choice %q: status = %q", choice, got)
		}
	}
	if ds, _ := s.st.RequestDeductions(s.ctx, f.id); len(ds) != 0 {
		t.Fatalf("deductions saved: %+v", ds)
	}
}

// D5: after an installment the default is "No deductions" when nothing is
// pending, though earlier payments carried a deduction.
func TestCR06ReReviewAfterInstalmentUsesPendingLinesOnly(t *testing.T) {
	f := newReviewAppFixture(t)
	f.installmentBackInReview(t)
	page := f.s.get(f.path("accounts-review"))
	mustContain(t, "re-review", page, cr06NoneChecked, "Already deducted on earlier payments", "TDS 194C at 2% · paid ")
	mustNotContain(t, "re-review", page, cr06DeductChecked)
	// N8: the history sits above the switch.
	mustContain(t, "order", between(t, page, "data-applied-deductions", "data-deductions-editor"), `name="deductions"`)

	// The pending lines alone switch it to "Deduct".
	if _, err := f.s.st.DB().ExecContext(f.s.ctx, `INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order)
		VALUES(?,?,?,?,?,?,?)`, f.id, "gst", "", "", 90000, "", 0); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "pending line", f.s.get(f.path("accounts-review")), cr06DeductChecked)
}
