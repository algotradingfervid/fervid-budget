package app

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// ACC-03 (R5-7): a request's documents follow the request page's own rule,
// store.CanViewRequest: request:view and a request scope that reaches it.
// "Attachments: view" with a request scope but no "Requests: view" opens no
// request, so it downloads none of their documents either.
func TestAccess5RequestDocumentNeedsRequestView(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Access5Docs")
	reqID := s.seedApprovedRequest(1, admin.ID, admin.ID, headID, 250000)
	invoice := s.seedAttachmentFile("access5-invoice.txt", "ACCESS5-REQUEST-INVOICE")
	attID, err := s.st.AddRequestAttachment(s.ctx, admin, reqID, invoice)
	if err != nil {
		t.Fatal(err)
	}
	download := fmt.Sprintf("/requests/%d/attachments/%d", reqID, attID)
	allRequests := []store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}}

	s.seedProbeUser("attonly@example.test", "Attach Only", "AttachOnly1234", "access5-attach-only",
		[]store.Grant{{Resource: "attachment", Action: "view"}}, allRequests)
	s.seedProbeUser("attview@example.test", "Attach And View", "AttachView1234", "access5-attach-view",
		[]store.Grant{{Resource: "attachment", Action: "view"}, {Resource: "request", Action: "view"}}, allRequests)

	// Refused: the request page answers no, and so does its document.
	s.login("attonly@example.test", "AttachOnly1234")
	page := s.request(http.MethodGet, fmt.Sprintf("/requests/%d", reqID), nil, "")
	if page.StatusCode == http.StatusOK {
		t.Fatal("fixture is wrong: the attachment-only role can open the request")
	}
	_ = responseBody(t, page)
	resp := s.request(http.MethodGet, download, nil, "")
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusNotFound || strings.Contains(body, "ACCESS5-REQUEST-INVOICE") {
		t.Fatalf("attachment:view without request:view downloaded a request document: %d %q", resp.StatusCode, body)
	}

	// Positive control: the same grants plus request:view download it.
	viewer := newAppTestClient(t, s)
	viewer.login("attview@example.test", "AttachView1234")
	resp = viewer.request(http.MethodGet, download, nil, "")
	requireStatus(t, resp, http.StatusOK)
	if body := responseBody(t, resp); !strings.Contains(body, "ACCESS5-REQUEST-INVOICE") {
		t.Fatalf("request:view and attachment:view did not download the document: %q", body)
	}
}

// ACC-03 (R5-7): a payment's attachments follow the payment visibility rule
// (paymentRuleSQL, userReadsPayment): payment:view, a payment scope that
// reaches the payment and, for a request's payment, a request scope that
// reaches the request. That rule does not ask for request:view (R3-6), so
// neither does the download.
func TestAccess5PaymentAttachmentFollowsThePaymentRule(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Access5Pay")
	s.loginAdmin()
	reqID, payID := s.settleOneRequest(1, headID, 500000, "5000.00", "settled", "2026-07-25")
	advice := s.seedAttachmentFile("access5-advice.txt", "ACCESS5-BANK-ADVICE")
	attID := s.seedPaymentAttachment(payID, admin.ID, advice)
	download := fmt.Sprintf("/attachments/%d", attID)
	invoice := s.seedAttachmentFile("access5-pay-invoice.txt", "ACCESS5-PAY-INVOICE")
	invoiceID, err := s.st.AddRequestAttachment(s.ctx, admin, reqID, invoice)
	if err != nil {
		t.Fatal(err)
	}
	invoiceLink := fmt.Sprintf(`href="/requests/%d/attachments/%d"`, reqID, invoiceID)
	grants := []store.Grant{{Resource: "attachment", Action: "view"}, {Resource: "payment", Action: "view"}}

	s.seedProbeUser("payall@example.test", "Pay All", "PayAllPass1234", "access5-pay-all", grants,
		[]store.ScopeGrant{{Resource: "payment", Scope: store.ScopeAll}, {Resource: "request", Scope: store.ScopeAll}})
	s.seedProbeUser("payown@example.test", "Pay Own Requests", "PayOwnPass1234", "access5-pay-own", grants,
		[]store.ScopeGrant{{Resource: "payment", Scope: store.ScopeAll}, {Resource: "request", Scope: store.ScopeOwn}})

	reader := newAppTestClient(t, s)
	reader.login("payall@example.test", "PayAllPass1234")
	resp := reader.request(http.MethodGet, download, nil, "")
	requireStatus(t, resp, http.StatusOK)
	if body := responseBody(t, resp); !strings.Contains(body, "ACCESS5-BANK-ADVICE") {
		t.Fatalf("the payment rule's reader did not get the bank advice: %q", body)
	}
	// The payment page still names the request's invoice (R3-6) but offers
	// no download this reader would be refused: it lacks request:view.
	paymentPage := reader.get(fmt.Sprintf("/payments/%d", payID))
	mustContain(t, "the payment page", paymentPage, "access5-pay-invoice.txt", fmt.Sprintf(`href="/attachments/%d"`, attID))
	mustNotContain(t, "the payment page", paymentPage, invoiceLink)
	// Positive control: the administrator, who holds request:view, gets it.
	mustContain(t, "the administrator's payment page", s.get(fmt.Sprintf("/payments/%d", payID)), invoiceLink)

	outsider := newAppTestClient(t, s)
	outsider.login("payown@example.test", "PayOwnPass1234")
	resp = outsider.request(http.MethodGet, download, nil, "")
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusNotFound || strings.Contains(body, "ACCESS5-BANK-ADVICE") {
		t.Fatalf("a request scope that misses the payment's request downloaded its advice: %d %q", resp.StatusCode, body)
	}
}

// access5PastTheEnd is an offset no list reaches: a bookmarked link that
// outlived its rows, or a hand-edited one.
const access5PastTheEnd = "9223372036854775807"

// INP-06 (R5-7): every paged list opened at an offset past its end shows its
// last page (here the only page), with its rows, never "Showing 0 of N" and a
// lone Previous link. Each list's positive control is the same list at
// offset 0, which shows the same row.
func TestAccess5EveryPagedListShowsItsLastPagePastTheEnd(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	admin := s.admin()
	s.loginAdmin()
	s.seedPendingRequest(2, f.requester.ID, admin.ID, f.headID, 120000)      // waits on the administrator
	s.seedApprovedRequest(3, f.requester.ID, f.approverID, f.headID, 130000) // waits in the payment queue
	_, payID := s.settleOneRequest(4, f.headID, 500000, "5000.00", "settled", "2026-07-25")
	acme := s.seedVendor(store.VendorInput{Name: "Acme Landlord", VendorType: "company", Status: "active"})
	// A vendor's payments are those linked to it by id (leak fix d-L04), so
	// the settled payment is linked to Acme for its Payments tab to list it.
	if _, err := s.st.DB().Exec(`UPDATE payments SET vendor_id=? WHERE id=?`, acme, payID); err != nil {
		t.Fatal(err)
	}
	seedRecoverable(t, s, f.headID, "PR-2026-000901", "emd", "Ridge Metro", r4TextReturnDate, "2026-07-05", 90000)
	seedNotification(t, s, admin.ID, "request_submitted", "info", "Access5 notice", "/requests/2")

	cases := []struct{ path, row string }{
		{"/users", "Sneha Pillai"},
		{"/vendors?status=all", "Sundaram Electricals Pvt Ltd"},
		{"/payments?month=2026-07", fmt.Sprintf(`href="/payments/%d"`, payID)},
		{"/requests?scope=all&bucket=all", requestNumber(141)},
		{"/approvals", requestNumber(2)},
		{"/accounts-queue?tab=approved", requestNumber(3)},
		{"/accounts-review", requestNumber(141)},
		{"/recoverables/list", "PR-2026-000901"},
		{"/months", `href="/grid?month=2026-07"`},
		{"/audit", "Acme Landlord"},
		{"/notifications", "Access5 notice"},
		{fmt.Sprintf("/vendors/%d/requests", f.vendorID), requestNumber(141)},
		{fmt.Sprintf("/vendors/%d/payments", acme), fmt.Sprintf(">Payment %d<", payID)},
		{fmt.Sprintf("/vendors/%d/history", acme), "Acme Landlord"},
		{"/reports/heads?from=2026-07&to=2026-07", "Rent Review"},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			sep := "?"
			if strings.Contains(c.path, "?") {
				sep = "&"
			}
			first := s.withT(t).get(c.path)
			mustContain(t, c.path+" at offset 0", first, c.row) // positive control
			past := s.withT(t).get(c.path + sep + "offset=" + access5PastTheEnd)
			mustContain(t, c.path+" past the end", past, c.row)
			mustNotContain(t, c.path+" past the end", past, "Showing 0 of", "offset=92233720368547")
		})
	}
}

// ACC-03 (R5-7): the edit form (request:edit) lists the request's documents,
// but offers a Download link only to someone the download route would serve,
// which needs request:view too.
func TestAccess5EditFormOffersDownloadOnlyWithRequestView(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Access5Edit")
	own := []store.ScopeGrant{{Resource: "request", Scope: store.ScopeOwn}}
	editGrants := []store.Grant{{Resource: "request", Action: "edit"}, {Resource: "request", Action: "create"}, {Resource: "attachment", Action: "view"}}
	editor := s.seedProbeUser("editonly@example.test", "Edit Only", "EditOnlyPass1234", "access5-edit-only", editGrants, own)
	viewer := s.seedProbeUser("editview@example.test", "Edit And View", "EditViewPass1234", "access5-edit-view",
		append(editGrants, store.Grant{Resource: "request", Action: "view"}), own)

	check := func(u store.User, password string, seq int, wantLink bool) {
		t.Helper()
		reqID := s.seedPendingRequest(seq, u.ID, admin.ID, headID, 120000)
		doc := s.seedAttachmentFile(fmt.Sprintf("access5-edit-%d.txt", seq), "ACCESS5-EDIT-DOC")
		attID, err := s.st.AddRequestAttachment(s.ctx, u, reqID, doc)
		if err != nil {
			t.Fatal(err)
		}
		c := newAppTestClient(t, s)
		c.login(u.Email, password)
		resp := c.request(http.MethodGet, fmt.Sprintf("/requests/%d/edit", reqID), nil, "")
		requireStatus(t, resp, http.StatusOK)
		form := responseBody(t, resp)
		link := fmt.Sprintf(`href="/requests/%d/attachments/%d"`, reqID, attID)
		mustContain(t, "the edit form", form, doc.OriginalName)
		if strings.Contains(form, link) != wantLink {
			t.Fatalf("%s: Download link shown = %v, want %v", u.Email, !wantLink, wantLink)
		}
	}
	check(editor, "EditOnlyPass1234", 1, false)
	check(viewer, "EditViewPass1234", 2, true) // positive control
}
