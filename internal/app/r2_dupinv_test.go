package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"testing"

	"fervidbudget/internal/store"
)

// r2DupinvParty is a signed-in requester, an approver, a head and a vendor,
// plus a second requester whose requests the first may not open.
type r2DupinvParty struct {
	s                         *appTestServer
	approver, head, vendor    int64
	requester, otherRequester store.User
}

func newR2DupinvParty(t *testing.T) r2DupinvParty {
	t.Helper()
	s := newAppTestServer(t)
	_, head := s.seedHead("R2 DUPINV")
	p := r2DupinvParty{s: s, head: head, approver: seedSecondApprover(t, s),
		vendor:         s.seedVendor(store.VendorInput{Name: "Kaveri Logistics", VendorType: "company", Status: "active"}),
		requester:      s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345"),
		otherRequester: s.seedRequester("omar@example.test", "Omar Other", "OmarPass12345"),
	}
	s.login("rhea@example.test", "RheaPass12345")
	return p
}

// form is a vendor invoice as the new-request form posts it.
func (p r2DupinvParty) form(invoice string) url.Values {
	return url.Values{
		"type": {"vendor_invoice"}, "treatment": {"budget"}, "short_title": {"Freight"},
		"amount": {"645"}, "purpose": {"Freight to site"}, "vendor_id": {strconvFormat(p.vendor)},
		"invoice_no": {invoice}, "invoice_date": {"2026-07-21"},
		"project_id": {"1"}, "head_id": {strconvFormat(p.head)}, "manager_id": {strconvFormat(p.approver)},
	}
}

// raise stores a vendor invoice for who, straight through the store.
func (p r2DupinvParty) raise(t *testing.T, who store.User, invoice string) store.Request {
	t.Helper()
	id, err := p.s.st.CreateRequest(p.s.ctx, who, store.RequestInput{Treatment: "budget", Type: "vendor_invoice",
		ShortTitle: "Freight", ProjectID: 1, HeadID: p.head, Amount: 64500, Purpose: "freight", ManagerID: p.approver,
		VendorID: p.vendor, InvoiceNo: invoice, InvoiceDate: "2026-07-21"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := p.s.st.Request(p.s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// USR-13: when the only match is a request the requester may not open, the
// refusal says so instead of pointing at it, and keeps what they typed.
func TestR2DupinvUnseenMatchIsExplained(t *testing.T) {
	p := newR2DupinvParty(t)
	theirs := p.raise(t, p.otherRequester, "KL/77")
	resp := p.s.postForm("/requests", p.form("kl/77 "))
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "unseen match", body, "already on a request you can't open", `name="invoice_no"`)
	mustNotContain(t, "unseen match", body, theirs.Number, "review the matching request", "similar request already exists")

	// Positive control: an override reason lets it through.
	withReason := p.form("kl/77")
	withReason.Set("duplicate_reason", "Second consignment on the same bill")
	requireStatus(t, p.s.postForm("/requests", withReason), http.StatusSeeOther)
}

// A match the requester may open is listed on the refused form, new and edit
// alike, and the edit never lists the request being edited.
func TestR2DupinvVisibleMatchIsListed(t *testing.T) {
	p := newR2DupinvParty(t)
	mine := p.raise(t, p.requester, "ÉCOLE-9")
	resp := p.s.postForm("/requests", p.form("école-9"))
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "new form", body, "review the matching request", "A similar request already exists", mine.Number)

	// Edit another request of theirs onto the same invoice.
	other := p.raise(t, p.requester, "ÉCOLE-10")
	page := p.s.get(fmt.Sprintf("/requests/%d/edit", other.ID))
	edit := p.form("école-9")
	edit.Set("revision", regexp.MustCompile(`name="revision" value="([^"]+)"`).FindStringSubmatch(page)[1])
	resp = p.s.postForm(fmt.Sprintf("/requests/%d/edit", other.ID), edit)
	requireStatus(t, resp, http.StatusBadRequest)
	body = html.UnescapeString(responseBody(t, resp))
	mustContain(t, "edit form", body, "review the matching request", "A similar request already exists", `href="/requests/`+strconvFormat(mine.ID)+`"`)
	mustNotContain(t, "edit form", body, `class="req-card" href="/requests/`+strconvFormat(other.ID)+`"`)
}
