package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// FIX3: a payment is first recorded under the same placeholder rule a
// correction uses: "N/A", "-", "0000" and the like are refused as a sentence,
// with the form drawn again as typed and nothing written.
func TestFix3NewPaymentRefusesPlaceholderReference(t *testing.T) {
	s := newAppTestServer(t)
	_, head := s.seedHead("Fix3 placeholder reference")
	s.loginAdmin()
	id := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), head, 101)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", id), url.Values{}), http.StatusSeeOther)
	form := url.Values{"request_id": {strconvFormat(id)}, "amount": {"1.01"}, "paid_on": {"2026-06-15"}, "payment_mode": {"neft"}, "settlement": {"settled"}}
	for _, ref := range []string{"N/A", "na", "-", "0000", "TBD", "none"} {
		form.Set("reference_no", ref)
		resp := s.postPayment(form)
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%q: status %d, want 400", ref, resp.StatusCode)
		}
		if !strings.Contains(strings.ToLower(body), "is not a transaction reference. enter the utr, cheque number or other reference the bank gave") {
			t.Fatalf("%q: no placeholder refusal in %s", ref, body)
		}
		if !strings.Contains(body, `name="reference_no"`) {
			t.Fatalf("%q: the payment form was not drawn again", ref)
		}
		rows, err := s.st.RequestPayments(s.ctx, id)
		if err != nil || len(rows) != 0 {
			t.Fatalf("%q: a placeholder reference wrote a payment: %v %v", ref, rows, err)
		}
	}
	form.Set("reference_no", "UTR-FIX3-1")
	requireStatus(t, s.postPayment(form), http.StatusSeeOther)
	rows, err := s.st.RequestPayments(s.ctx, id)
	if err != nil || len(rows) != 1 || rows[0].ReferenceNo != "UTR-FIX3-1" {
		t.Fatalf("a real reference was not saved: %v %v", rows, err)
	}
}
