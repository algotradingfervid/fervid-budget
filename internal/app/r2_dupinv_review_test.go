package app

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The panel heading never states a number: the list is capped, so a count of
// the rows shown could be short of the real one.
func TestR2DupinvPanelHeadingHasNoCount(t *testing.T) {
	p := newR2DupinvParty(t)
	p.raise(t, p.requester, "KL/5")
	reason := p.form("KL/5")
	reason.Set("duplicate_reason", "Second consignment on the same bill")
	requireStatus(t, p.s.postForm("/requests", reason), http.StatusSeeOther)

	resp := p.s.postForm("/requests", p.form("kl/5"))
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "two matches", body, "Similar requests already exist")
	mustNotContain(t, "two matches", body, "2 similar requests")
}

// The live duplicate check reads an amount it cannot parse as no amount: it
// still matches on the invoice number, and with nothing else to match on it
// shows nothing.
func TestR2DupinvCheckWithUnreadableAmount(t *testing.T) {
	p := newR2DupinvParty(t)
	mine := p.raise(t, p.requester, "KL/8")
	check := func(invoice string) string {
		resp := p.s.postFormHX("/requests/duplicate-check", url.Values{"type": {"vendor_invoice"},
			"vendor_id": {strconvFormat(p.vendor)}, "amount": {"12abc"}, "invoice_no": {invoice}})
		requireStatus(t, resp, http.StatusOK)
		return responseBody(t, resp)
	}
	mustContain(t, "invoice match", check("kl/8"), mine.Number)
	if got := strings.TrimSpace(check("")); got != "" {
		t.Fatalf("unreadable amount and no invoice = %q, want nothing", got)
	}
}
