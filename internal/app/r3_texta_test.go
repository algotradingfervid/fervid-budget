package app

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// INP-11 (R3-15): only a blank or a real zero means no interest or penalty.
// Anything else that does not read as an amount is refused, on the same form,
// with what was typed kept, instead of being saved as ₹0.
func TestTextAUnreadablePenaltyIsRefused(t *testing.T) {
	f := newStatutoryFixture(t)
	for i, penalty := range []string{"0.0.0", ",,", "1.2.3"} {
		form := f.tdsForm()
		form.Set("statutory_period", []string{"2026-04", "2026-05", "2026-06"}[i])
		form.Set("penalty_amount", penalty)
		resp := f.s.postForm("/requests", form)
		if resp.StatusCode == http.StatusSeeOther || resp.StatusCode >= 500 {
			t.Fatalf("penalty %q: status = %d, want the form again", penalty, resp.StatusCode)
		}
		body := responseBody(t, resp)
		if !strings.Contains(strings.ToLower(body), "enter the interest or penalty as an amount, or leave it empty") {
			t.Fatalf("penalty %q: the form does not say why it was refused", penalty)
		}
		mustContain(t, "the refused form", body, `value="`+penalty+`"`)
	}
	var n int
	if err := f.s.st.DB().QueryRowContext(f.s.ctx, `SELECT COUNT(*) FROM payment_requests WHERE type='statutory'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d statutory requests were saved with an unreadable penalty", n)
	}
	// Positive controls: blank, a real zero and a real amount are accepted.
	for i, penalty := range []string{"", "0", "0.00", "1,250"} {
		form := f.tdsForm()
		form.Set("statutory_period", []string{"2026-07", "2026-08", "2026-09", "2026-10"}[i])
		form.Set("penalty_amount", penalty)
		createdID(t, f.s.postForm("/requests", form))
	}
}

// INP-02: an authority of invisible characters is marked on the form like a
// blank one.
func TestTextAInvisibleAuthorityIsBlank(t *testing.T) {
	f := newStatutoryFixture(t)
	form := f.tdsForm()
	form.Set("vendor_payee", "\u200b\u2060")
	resp := f.s.postForm("/requests", form)
	if resp.StatusCode == http.StatusSeeOther || resp.StatusCode >= 500 {
		t.Fatalf("status = %d, want the form again", resp.StatusCode)
	}
	if body := responseBody(t, resp); !strings.Contains(strings.ToLower(body), "say which authority is paid") {
		t.Fatal("the form does not ask which authority is paid")
	}
}

// INP-02, QUA-03: a void reason of invisible characters, or one over the
// limit, is refused on the payment's own page with a sentence; a real reason
// voids it.
func TestTextAVoidReasonRefusedOnThePage(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Void text")
	s.loginAdmin()
	id, err := s.st.CreatePayment(s.ctx, admin, store.PaymentInput{HeadID: headID, PaidOn: "2026-04-12", Amount: 12345, VendorPayee: "Void Test", PaymentMode: "cash"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/payments/" + strconv.FormatInt(id, 10) + "/void"
	for _, reason := range []string{"\u200b\u2060", strings.Repeat("v", 2001)} {
		resp := s.postForm(path, url.Values{"reason": {reason}})
		requireStatus(t, resp, http.StatusBadRequest)
		body := responseBody(t, resp)
		mustContain(t, "the refused void", body, `class="alert error" role="alert"`, "<h2>Void Payment</h2>")
		if low := strings.ToLower(body); !strings.Contains(low, "void reason is required") && !strings.Contains(low, "keep the void reason within 2000 characters") {
			t.Fatalf("the refused void does not say why: %s", firstLines(body))
		}
	}
	requireStatus(t, s.postForm(path, url.Values{"reason": {"Duplicate entry"}}), http.StatusSeeOther)
	if p, err := s.st.Payment(s.ctx, id); err != nil || p.VoidedAt == nil {
		t.Fatalf("a real reason did not void the payment: %+v, %v", p, err)
	}
}

// INP-02: the request form marks a title, purpose, advance reason or invoice
// number of invisible characters as missing, as it marks a blank one, and
// leaves real text unmarked.
func TestTextARequestFieldMarksIgnoreInvisible(t *testing.T) {
	const invisible = "\u200b\u2060\u200d"
	for _, tc := range []struct {
		field string
		in    store.RequestInput
	}{
		{"short-title", store.RequestInput{ShortTitle: invisible}},
		{"purpose", store.RequestInput{Purpose: invisible}},
		{"advance-reason", store.RequestInput{Type: "employee_advance", AdvanceReason: invisible}},
		{"invoice-no", store.RequestInput{Type: "vendor_invoice", InvoiceNo: invisible}},
	} {
		if _, ok := requestFieldErrors(tc.in)[tc.field]; !ok {
			t.Errorf("%s of invisible characters is not marked", tc.field)
		}
	}
	real := store.RequestInput{Type: "vendor_invoice", ShortTitle: "Cab fare", Purpose: "Client visit", InvoiceNo: "INV-1"}
	for _, field := range []string{"short-title", "purpose", "invoice-no"} {
		if msg, ok := requestFieldErrors(real)[field]; ok {
			t.Errorf("real text in %s was marked: %s", field, msg)
		}
	}
	if _, ok := requestFieldErrors(store.RequestInput{Type: "employee_advance", AdvanceReason: "Travel"})["advance-reason"]; ok {
		t.Error("a real advance reason was marked")
	}
}

// QUA-03: an over-long lock reason goes back to the grid with a sentence, like
// a missing one, not to a bare error page; a reason at the limit locks.
func TestTextALongLockReasonReturnsToTheGrid(t *testing.T) {
	s := newAppTestServer(t)
	s.seedHead("Lock text")
	s.loginAdmin()
	requireLockRefusal(t, s.postForm("/months/2031-07/lock", url.Values{"reason": {strings.Repeat("r", 2001)}}), "2031-07", "reason-long")
	if page := s.get("/grid?month=2031-07&lock_error=reason-long"); !strings.Contains(page, "Keep the reason to lock or unlock 2031-07 within 2000 characters.") {
		t.Fatalf("grid does not explain the refused lock: %s", firstLines(page))
	}
	if locked, err := s.st.MonthIsLocked(s.ctx, "2031-07"); err != nil || locked {
		t.Fatalf("an over-long lock reason was applied (%v)", err)
	}
	requireLockRefusal(t, s.postForm("/months/2031-07/lock", url.Values{"reason": {"\u200b\u2060"}}), "2031-07", "reason")
	requireStatus(t, s.postForm("/months/2031-07/lock", url.Values{"reason": {strings.Repeat("r", 2000)}}), http.StatusSeeOther)
	if locked, err := s.st.MonthIsLocked(s.ctx, "2031-07"); err != nil || !locked {
		t.Fatalf("a lock reason at the limit was refused (%v)", err)
	}
}
