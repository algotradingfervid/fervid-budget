package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// screensLedgerIDs returns the payment ids the /payments ledger links to, in
// page order, walking every page.
func screensLedgerIDs(t *testing.T, s *appTestServer, path string) []int64 {
	t.Helper()
	link := regexp.MustCompile(`href="/payments/(\d+)"`)
	var ids []int64
	for offset, pages := 0, 0; ; pages++ {
		if pages > 50 {
			t.Fatal("the ledger pages never end")
		}
		body := s.get(fmt.Sprintf("%s&offset=%d", path, offset))
		before := len(ids)
		for _, m := range link.FindAllStringSubmatch(body, -1) {
			id, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(ids[before:], id) {
				ids = append(ids, id)
			}
		}
		next := fmt.Sprintf("offset=%d", offset+paymentLedgerTestPageSize)
		if !strings.Contains(body, next) {
			return ids
		}
		offset += paymentLedgerTestPageSize
	}
}

// paymentLedgerTestPageSize is the ledger's page size (store's
// paymentLedgerPageSize).
const paymentLedgerTestPageSize = 300

// AUDITSCOPE-Q3 (ruling R3-6): the ledger lists exactly the payments whose
// page opens. Every mix of payment grant, payment scope and request scope
// reads a ledger holding payments with and without a request, entered by
// different people against requests raised and approved by different people.
func TestR3ScreensLedgerListsExactlyTheReadablePayments(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Ledger scope")
	cfg := s.cfg
	cfg.LoginLimitPerIP = 1000
	a, srv, err := build(cfg, s.st)
	if err != nil {
		t.Fatal(err)
	}
	s.server = httptest.NewServer(srv.Handler)
	t.Cleanup(s.server.Close)

	type reader struct {
		user  store.User
		email string
	}
	const password = "ReaderPass123"
	var readers []reader
	n := 0
	for _, payView := range []bool{false, true} {
		for _, payScope := range []string{"", "own", "assigned", "all"} {
			for _, reqScope := range []string{"", "own", "assigned", "all"} {
				n++
				grants := []store.Grant{{Resource: "request", Action: "view"}}
				if payView {
					grants = append(grants, store.Grant{Resource: "payment", Action: "view"})
				}
				var scopes []store.ScopeGrant
				if reqScope != "" {
					scopes = append(scopes, store.ScopeGrant{Resource: "request", Scope: reqScope})
				}
				if payScope != "" {
					scopes = append(scopes, store.ScopeGrant{Resource: "payment", Scope: payScope})
				}
				email := fmt.Sprintf("ledger%02d@example.test", n)
				u := s.seedProbeUser(email, fmt.Sprintf("Ledger %02d", n), password, fmt.Sprintf("ledger-%02d", n), grants, scopes)
				readers = append(readers, reader{u, email})
			}
		}
	}
	people := []int64{admin.ID}
	for _, r := range readers {
		people = append(people, r.user.ID)
	}
	pick := func(i int) int64 { return people[i%len(people)] }

	db := s.st.DB()
	var requests []int64
	for i := range 30 {
		requests = append(requests, s.seedApprovedRequest(i+1, pick(i), pick(i*7+3), headID, 100000))
	}
	for i := range 90 {
		var requestID any
		if i%3 != 0 {
			requestID = requests[i%len(requests)]
		}
		if _, err := db.Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id) VALUES(?,?,?,?,?,?)`,
			headID, "2026-07-01", 1000, "Payee", pick(i*5+1), requestID); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.st.ListPayments(s.ctx, store.PaymentListOptions{Month: "2026-07", Status: "all", Scope: store.ScopeAll, RequestScope: store.ScopeAll, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 90 {
		t.Fatalf("fixture: %d payments, want 90", len(all))
	}

	listedSome, hidSome := false, false
	for _, r := range readers {
		var want []int64
		for _, p := range all {
			if a.userReadsPayment(s.ctx, r.user, p) {
				want = append(want, p.ID)
			}
		}
		s.login(r.email, password)
		if !a.auth.Can(r.user, "payment", "view") {
			resp := s.request(http.MethodGet, "/payments?month=2026-07&status=all", nil, "")
			_ = responseBody(t, resp)
			if resp.StatusCode != http.StatusForbidden || len(want) != 0 {
				t.Errorf("%s: no payment:view, ledger %d and %d readable payments", r.email, resp.StatusCode, len(want))
			}
			continue
		}
		got := screensLedgerIDs(t, s, "/payments?month=2026-07&status=all")
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: the ledger lists %v\nthe payment pages that open are %v", r.email, got, want)
		}
		listedSome = listedSome || len(want) > 0
		hidSome = hidSome || (len(want) > 0 && len(want) < len(all))
	}
	if !listedSome || !hidSome {
		t.Fatal("fixture: no reader saw part of the ledger, so the comparison proves nothing")
	}
}

// screensPartialFixture takes a request to partial review through the
// screens, adds a marked audit row to its payment and returns the request and
// the payment. The reference seedPartialReview records is N9912.
func screensPartialFixture(t *testing.T, s *appTestServer, headID int64) (int64, int64) {
	t.Helper()
	s.loginAdmin()
	reqID := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 10000000)
	s.seedPartialReview(reqID, headID, "Short by the TDS amount")
	var payID int64
	if err := s.st.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, reqID).Scan(&payID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`INSERT INTO audit_log(actor_name,action,entity_type,entity_id,summary) VALUES('Seeder','update','payment',?,'SCREENS-PAYMENT-AUDIT-ROW')`, payID); err != nil {
		t.Fatal(err)
	}
	return reqID, payID
}

// AUDITSCOPE-Q3 (ruling R3-6): the request page, the partial review and the
// reservation history show a payment's bank reference, documents and audit
// rows only to a reader who may open the payment itself.
func TestR3ScreensRequestScreensHideAPaymentTheReaderCannotOpen(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Request payment scope")
	reqID, payID := screensPartialFixture(t, s, headID)
	attID := s.seedPaymentAttachment(payID, s.admin().ID, s.seedAttachmentFile("advice.txt", "BANK-ADVICE"))
	grants := []store.Grant{{Resource: "payment", Action: "view"}, {Resource: "request", Action: "view"}, {Resource: "attachment", Action: "view"}}
	s.seedProbeUser("ownpay@example.test", "Own Payer", "OwnPayPass123", "own-payments", grants,
		[]store.ScopeGrant{{Resource: "payment", Scope: "own"}, {Resource: "request", Scope: "all"}})
	s.seedProbeUser("allpay@example.test", "All Payer", "AllPayPass123", "all-payments", grants,
		[]store.ScopeGrant{{Resource: "payment", Scope: "all"}, {Resource: "request", Scope: "all"}})
	pages := []string{fmt.Sprintf("/requests/%d", reqID), fmt.Sprintf("/requests/%d/partial-review", reqID)}

	s.login("ownpay@example.test", "OwnPayPass123")
	for _, path := range pages {
		body := s.get(path)
		mustContain(t, path+" still opens", body, "PR-2026-000001")
		mustNotContain(t, path+" for a reader who cannot open the payment", body,
			"N9912", "SCREENS-PAYMENT-AUDIT-ROW", fmt.Sprintf("/attachments/%d", attID), fmt.Sprintf(`href="/payments/%d"`, payID))
	}

	// Positive control: a reader whose payment scope reaches it sees it all.
	s.login("allpay@example.test", "AllPayPass123")
	mustContain(t, "request page", s.get(pages[0]), "N9912", fmt.Sprintf(`href="/payments/%d"`, payID))
	mustContain(t, "partial review", s.get(pages[1]), "N9912", "SCREENS-PAYMENT-AUDIT-ROW", fmt.Sprintf("/attachments/%d", attID))
}

// Lead ruling on R3-6: the requester and the approver of a request see its
// payments' summary (date, amount, mode, bank reference, the partial-review
// card) without payment access, but not the payment's link, proof or audit
// rows. Anyone else with request scope and no payment access sees no
// reference.
func TestR3ScreensPartiesToARequestSeeItsPaymentSummary(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Party summary")
	reqID, payID := screensPartialFixture(t, s, headID)
	attID := s.seedPaymentAttachment(payID, s.admin().ID, s.seedAttachmentFile("advice.txt", "BANK-ADVICE"))
	detail, review := fmt.Sprintf("/requests/%d", reqID), fmt.Sprintf("/requests/%d/partial-review", reqID)
	hidden := []string{fmt.Sprintf(`href="/payments/%d"`, payID), fmt.Sprintf("/attachments/%d", attID), "SCREENS-PAYMENT-AUDIT-ROW"}

	// The requester sees their own UTR on the request page.
	s.login("r3.raiser@example.test", accountsR3StandInPassword)
	body := s.get(detail)
	mustContain(t, "requester's request page", body, "N9912")
	mustNotContain(t, "requester's request page", body, hidden...)

	// The approver sees the partial-review payment card.
	s.accountsR3LoginApprover()
	body = s.get(review)
	mustContain(t, "approver's partial review", body, "N9912", "<dt>Mode</dt>")
	mustNotContain(t, "approver's partial review", body, hidden...)
	mustNotContain(t, "approver's partial review", body, "which you can&#39;t open")

	// A third reader who sees every request but no payment sees no reference.
	s.seedProbeUser("allreq@example.test", "All Requests", "AllReqPass123", "all-requests-no-payments",
		[]store.Grant{{Resource: "request", Action: "view"}},
		[]store.ScopeGrant{{Resource: "request", Scope: "all"}})
	s.login("allreq@example.test", "AllReqPass123")
	for _, path := range []string{detail, review} {
		body := s.get(path)
		mustContain(t, path+" still opens", body, "PR-2026-000001")
		mustNotContain(t, path+" for a reader who is no party and cannot open the payment", body, append([]string{"N9912"}, hidden...)...)
	}
}

// partyToRequest is about the request's own payments only: a requester or
// approver gets nothing from a payment recorded against another request.
func TestR3ScreensPartyRuleStaysOnTheRequestsOwnPayments(t *testing.T) {
	own, other := int64(7), int64(8)
	req := store.Request{ID: own, RequesterID: 11, ManagerID: 12}
	for _, u := range []store.User{{ID: 11}, {ID: 12}} {
		if !partyToRequest(u, req, store.Payment{ID: 1, RequestID: &own}) {
			t.Errorf("user %d: no summary of their own request's payment", u.ID)
		}
		if partyToRequest(u, req, store.Payment{ID: 2, RequestID: &other}) {
			t.Errorf("user %d: summary of another request's payment", u.ID)
		}
		if partyToRequest(u, req, store.Payment{ID: 3}) {
			t.Errorf("user %d: summary of a payment with no request", u.ID)
		}
	}
	if partyToRequest(store.User{ID: 13}, req, store.Payment{ID: 1, RequestID: &own}) {
		t.Error("a reader who is neither requester nor approver counts as a party")
	}
}

// The recoverable page shows the latest payment's details only to a reader
// who may open that payment.
func TestR3ScreensRecoverablePageHidesAPaymentTheReaderCannotOpen(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Recoverable payment scope")
	reqID := seedRecoverable(t, s, headID, "PR-2026-000071", "icd", "Ridge Metro", r4TextReturnDate, "2026-07-02", 500000)
	if _, err := s.st.DB().Exec(`UPDATE payments SET reference_no='SCREENS-REC-REF' WHERE request_id=?`, reqID); err != nil {
		t.Fatal(err)
	}
	grants := []store.Grant{{Resource: "payment", Action: "view"}, {Resource: "request", Action: "view"}, {Resource: "recoverable_report", Action: "view"}}
	s.seedProbeUser("ownpay@example.test", "Own Payer", "OwnPayPass123", "own-payments", grants,
		[]store.ScopeGrant{{Resource: "payment", Scope: "own"}, {Resource: "request", Scope: "all"}})
	s.seedProbeUser("allpay@example.test", "All Payer", "AllPayPass123", "all-payments", grants,
		[]store.ScopeGrant{{Resource: "payment", Scope: "all"}, {Resource: "request", Scope: "all"}})
	path := fmt.Sprintf("/recoverables/%d", reqID)

	s.login("ownpay@example.test", "OwnPayPass123")
	body := s.get(path)
	mustContain(t, "recoverable page still opens", body, "PR-2026-000071")
	mustNotContain(t, "recoverable page for a reader who cannot open the payment", body, "SCREENS-REC-REF", "No payment has been recorded")

	s.login("allpay@example.test", "AllPayPass123")
	mustContain(t, "positive control: recoverable page", s.get(path), "SCREENS-REC-REF")
}

// USR-05: "My open requests" counts the reader's own open requests, so its
// link opens that list, whatever the reader's request scope.
func TestR3ScreensMyOpenRequestsLinksToTheListItCounts(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("My open")
	u := s.seedProbeUser("wide@example.test", "Wide Viewer", "WidePass12345", "wide-requests",
		[]store.Grant{{Resource: "request", Action: "view"}, {Resource: "request", Action: "create"}},
		[]store.ScopeGrant{{Resource: "request", Scope: "all"}})
	s.seedPendingRequest(1, u.ID, admin.ID, headID, 10000)
	for i := range 3 {
		s.seedPendingRequest(i+2, admin.ID, admin.ID, headID, 10000)
	}
	s.login("wide@example.test", "WidePass12345")
	home := s.get("/")
	metric := regexp.MustCompile(`<a class="metric" href="([^"]+)">\s*<span class="metric-label">My open requests</span>\s*<span class="metric-value">(\d+)</span>`).FindStringSubmatch(home)
	if metric == nil {
		t.Fatal("no My open requests metric on Home")
	}
	if metric[2] != "1" {
		t.Fatalf("fixture: My open requests = %s, want 1", metric[2])
	}
	list := s.get(strings.ReplaceAll(metric[1], "&amp;", "&"))
	open := regexp.MustCompile(`Open <span class="n">(\d+)</span>`).FindStringSubmatch(list)
	if open == nil || open[1] != metric[2] {
		t.Fatalf("My open requests says %s but its link %s opens an Open tab of %v", metric[2], metric[1], open)
	}
	if !strings.Contains(home, `<a class="a-foot" href="`+metric[1]+`">`) {
		t.Error("the In progress area's foot does not link to the list it counts")
	}
}

// screensDuplicateFixture is a rejected vendor invoice of the requester's and
// a live request with the same vendor and invoice, raised by raiser.
func screensDuplicateFixture(t *testing.T, s *appTestServer, requesterID, raiserID, managerID, headID int64) (rejected int64) {
	t.Helper()
	vendor := s.seedVendor(store.VendorInput{Name: "Nova Print Works"})
	row := func(seq int, status string, requester int64) int64 {
		return s.insertRequest(t, map[string]any{
			"number": requestNumber(seq), "status": status, "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOf(t, s, headID), "head_id": headID, "amount": 250000,
			"purpose": "Brochures", "short_title": "Brochures", "vendor_id": vendor, "vendor_payee": "",
			"invoice_no": "INV-77", "invoice_key": store.InvoiceKey("INV-77"), "invoice_date": "2026-07-01",
			"requester_id": requester, "manager_id": managerID, "submitted_at": sqlNow,
		})
	}
	rejected = row(1, "rejected", requesterID)
	row(2, "pending", raiserID)
	return rejected
}

// USR-06: a re-raise refused as a duplicate invoice offers the override
// reason the refusal asks for and names the matching request; with a reason
// the re-raise goes through and keeps it.
func TestR3ScreensReraiseOffersTheDuplicateOverride(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Reraise duplicate")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	rejected := screensDuplicateFixture(t, s, requester.ID, requester.ID, admin.ID, headID)
	s.login("rhea@example.test", "RheaPass12345")
	path := fmt.Sprintf("/requests/%d/reraise", rejected)

	resp := s.postForm(path, url.Values{})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("re-raise of a duplicate = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refused re-raise", body, `name="duplicate_reason"`, "PR-2026-000002")

	// A reason that is too short is refused again, with what was typed kept.
	resp = s.postForm(path, url.Values{"duplicate_reason": {"short"}})
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "re-raise refused again", body, `name="duplicate_reason"`, ">short</textarea>")

	// Positive control: a real reason raises the copy and is stored on it.
	requireStatus(t, s.postForm(path, url.Values{"duplicate_reason": {"Second print run, separate invoice"}}), http.StatusSeeOther)
	var reason string
	if err := s.st.DB().QueryRow(`SELECT duplicate_override_reason FROM payment_requests WHERE reraised_from_id=?`, rejected).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason != "Second print run, separate invoice" {
		t.Fatalf("the copy's override reason = %q", reason)
	}
}

// USR-06: the matching request is named only to a reader who may open it;
// otherwise the page says the match is on a request they can't open.
func TestR3ScreensReraiseDoesNotNameAHiddenMatch(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Reraise hidden duplicate")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	rejected := screensDuplicateFixture(t, s, requester.ID, admin.ID, admin.ID, headID)
	s.login("rhea@example.test", "RheaPass12345")
	resp := s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "refused re-raise", strings.ToLower(body), `name="duplicate_reason"`, "already on a request you can&#39;t open")
	mustNotContain(t, "refused re-raise", body, "PR-2026-000002")
}

// USR-07: the server writes an amount in words as the browser does, and a
// refused form's words describe the amount shown in its field.
func TestR3ScreensRefusedFormsDescribeTheAmountShown(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Words")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	id := s.seedPendingRequest(1, requester.ID, admin.ID, headID, 100000)
	s.loginAdmin()
	resp := s.submitScreen(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"5000"}})
	body := responseBody(t, resp)
	if resp.StatusCode < 400 {
		t.Fatalf("over-approval = %d, want a refusal", resp.StatusCode)
	}
	mustContain(t, "refused approval", body, `value="5000"`, `<span class="in-words" data-empty-words="Enter the amount you are approving">Five thousand rupees only</span>`)

	// Positive control: the sheet as first drawn describes the amount asked.
	mustContain(t, "approve sheet", s.get(fmt.Sprintf("/requests/%d", id)), `<span class="in-words" data-empty-words="Enter the amount you are approving">One thousand rupees only</span>`)

	s.login("rhea@example.test", "RheaPass12345")
	resp = s.submitScreen("/requests", url.Values{"type": {"reimbursement"}, "amount": {"12,345.50"}})
	body = responseBody(t, resp)
	if resp.StatusCode < 400 {
		t.Fatalf("an incomplete request = %d, want a refusal", resp.StatusCode)
	}
	mustContain(t, "refused request form", body, `<span class="in-words">Twelve thousand three hundred forty five rupees and fifty paise only</span>`)
}

// USR-08: a settled payment of exactly the approved amount is "Fully
// settled"; the "handled outside" wording belongs to a settled shortfall.
func TestR3ScreensExactSettlementReadsFullySettled(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Exact settle")
	s.loginAdmin()
	_, exact := s.settleOneRequest(1, headID, 80000, "800.00", "settled", "2026-07-25")
	body := s.get(fmt.Sprintf("/payments/%d", exact))
	mustContain(t, "exact settlement", body, "<dd>Fully settled</dd>")
	mustNotContain(t, "exact settlement", body, "deductions handled outside")

	// Positive control: a settled shortfall still says so.
	short := s.seedApprovedRequest(2, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 80000)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", short), url.Values{}), http.StatusSeeOther)
	requireStatus(t, s.postPayment(url.Values{
		"request_id": {strconvFormat(short)}, "head_id": {strconvFormat(headID)}, "paid_on": {"2026-07-25"},
		"amount": {"700.00"}, "vendor_payee": {"Acme Landlord"}, "settlement": {"settled"},
		"partial_reason": {"TDS deducted at source"}, "reference_no": {"N2212"},
	}), http.StatusSeeOther)
	var shortPay int64
	if err := s.st.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, short).Scan(&shortPay); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "settled shortfall", s.get(fmt.Sprintf("/payments/%d", shortPay)), "Fully settled — deductions recorded with this payment")
}

// USR-09: a list row names the approved amount when it differs from the
// amount asked, as Home shows the approved amount.
func TestR3ScreensRequestListNamesADifferentApprovedAmount(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Approved differs")
	differs := s.seedApprovedRequest(1, admin.ID, admin.ID, headID, 100000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET approved_amount=80000 WHERE id=?`, differs); err != nil {
		t.Fatal(err)
	}
	s.seedApprovedRequest(2, admin.ID, admin.ID, headID, 30000)
	s.loginAdmin()
	body := s.get("/requests?bucket=all")
	mustContain(t, "request list", body, "₹1,000.00", "₹800.00 approved")
	// Positive control: an amount approved as asked gets no second figure.
	mustNotContain(t, "request list", body, "₹300.00 approved")
}

// USR-10: the requester's cancellation form says where a declined
// cancellation returns the request, as the approver's sheet does.
func TestR3ScreensCancellationFormNamesWhereADeclineReturns(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Cancel text")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	review := s.seedApprovedRequest(1, requester.ID, admin.ID, headID, 100000)
	approved := s.seedApprovedRequest(2, requester.ID, admin.ID, headID, 100000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='accounts_review' WHERE id=?`, review); err != nil {
		t.Fatal(err)
	}
	s.login("rhea@example.test", "RheaPass12345")
	body := s.get(fmt.Sprintf("/requests/%d/cancel", review))
	mustContain(t, "cancel form in Accounts review", body, "If they decline, it returns to <b>Accounts review</b>")
	mustNotContain(t, "cancel form in Accounts review", body, "Approved — awaiting payment")
	// Positive control: an approved request still returns to approved.
	mustContain(t, "cancel form when approved", s.get(fmt.Sprintf("/requests/%d/cancel", approved)), "If they decline, it returns to <b>Approved — awaiting payment</b>")
}

// INT-09: the recoverables CSV writes the status words the screens use.
func TestR3ScreensRecoverablesCSVWritesStatusWords(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Recoverable CSV")
	seedRecoverable(t, s, headID, "PR-2026-000081", "icd", "Ridge Metro", r4TextReturnDate, "2026-07-02", 500000)
	s.loginAdmin()
	csv := s.get("/recoverables/list.csv")
	mustContain(t, "recoverables CSV", csv, ",Completed,")
	mustNotContain(t, "recoverables CSV", csv, ",completed,")
}

// R3-6 on the vendor Payments tab: a payment against a request follows the
// request scope too; a payment with no request follows the payment scope only.
func TestR3ScreensVendorPaymentsFollowTheRequestScope(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Vendor payments scope")
	vendor := s.seedVendor(store.VendorInput{Name: "Scope Supplies"})
	reader := s.seedProbeUser("vendorpay@example.test", "Vendor Payer", "VendorPass123", "vendor-payments",
		[]store.Grant{{Resource: "vendor", Action: "view"}, {Resource: "payment", Action: "view"}, {Resource: "request", Action: "view"}},
		[]store.ScopeGrant{{Resource: "payment", Scope: "all"}, {Resource: "request", Scope: "own"}})
	others := s.seedApprovedRequest(1, admin.ID, admin.ID, headID, 100000)
	own := s.seedApprovedRequest(2, reader.ID, admin.ID, headID, 100000)
	pay := func(requestID any) int64 {
		t.Helper()
		res, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,vendor_id,entered_by,request_id) VALUES(?,?,?,?,?,?,?)`,
			headID, "2026-07-01", 1000, "Scope Supplies", vendor, admin.ID, requestID)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	othersPay, ownPay, directPay := pay(others), pay(own), pay(nil)
	link := func(id int64) string { return fmt.Sprintf(`href="/payments/%d?`, id) }

	s.login("vendorpay@example.test", "VendorPass123")
	body := s.get(fmt.Sprintf("/vendors/%d/payments", vendor))
	mustNotContain(t, "vendor payments tab", body, link(othersPay))
	// Positive control: their own request's payment and a direct payment.
	mustContain(t, "vendor payments tab", body, link(ownPay), link(directPay))
}

// R3-6 in the statutory register: a reader whose request scope does not
// reach a statutory request sees neither its row nor its bank reference, on
// screen or in the CSV.
func TestR3ScreensStatutoryRegisterFollowsTheRequestScope(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s) // every request is the admin's; TDS PR-2026-000903 paid with +ITNS281
	grants := []store.Grant{reportView, reportExport, paymentView, {Resource: "request", Action: "view"}}
	s.seedProbeUser("statown@example.test", "Stat Own", "StatOwnPass123", "stat-own-requests", grants,
		[]store.ScopeGrant{{Resource: "payment", Scope: "all"}, {Resource: "request", Scope: "own"}})
	s.seedProbeUser("statall@example.test", "Stat All", "StatAllPass123", "stat-all-requests", grants,
		[]store.ScopeGrant{{Resource: "payment", Scope: "all"}, {Resource: "request", Scope: "all"}})
	const register, csv = "/reports/statutory?from=2026-04&to=2026-11", "/reports/statutory.csv?from=2026-04&to=2026-11"

	s.login("statown@example.test", "StatOwnPass123")
	mustNotContain(t, "register on screen", s.get(register), "ITNS281", "PR-2026-000903")
	mustNotContain(t, "register CSV", s.get(csv), "ITNS281")

	// Positive control: request scope all reaches it.
	s.login("statall@example.test", "StatAllPass123")
	mustContain(t, "register on screen", s.get(register), "ITNS281", "PR-2026-000903")
	mustContain(t, "register CSV", s.get(csv), "ITNS281")
}

// USR-07 follow-up: with JavaScript off the words under a money field say
// what fervid-app.js says for the same value, never nothing.
func TestR3ScreensAmountInWordsMatchesTheBrowserForEveryValue(t *testing.T) {
	for _, c := range []struct{ shown, want string }{
		{"", "Enter the amount you are requesting"},
		{"0", "Enter an amount greater than zero."},
		{"0.00", "Enter an amount greater than zero."},
		{"-5", "Enter a positive amount; negative amounts are not supported."},
		{"abc", "Enter a valid amount using digits and up to two decimal places."},
		{"12.345", "Use no more than two decimal places; the amount has not been rounded."},
		{"99999999999999999999", "This amount is too large."},
		{"90071992547409920", "Amount too large to display in words"},
		{"1500000000", "One hundred fifty crore rupees only"},
		{"₹ 1,234.50", "One thousand two hundred thirty four rupees and fifty paise only"},
		// V-req-06: scientific notation is not an amount, at any size.
		{"2e5", "Enter a valid amount using digits and up to two decimal places."},
		{"1e-99999999999999999999", "Enter a valid amount using digits and up to two decimal places."},
		{"1e99999999999999999999", "Enter a valid amount using digits and up to two decimal places."},
		{"+500", "Enter a valid amount using digits and up to two decimal places."},
	} {
		if got := amountInWords(c.shown); got != c.want {
			t.Errorf("amountInWords(%q) = %q, want %q", c.shown, got, c.want)
		}
	}
}

// screensStatutoryOwnRaiser may raise statutory payments but sees only their
// own requests.
func screensStatutoryOwnRaiser(s *appTestServer) store.User {
	return s.seedProbeUser("ownstat@example.test", "Own Statutory", "OwnStatPass123", "own-statutory",
		[]store.Grant{{Resource: "request", Action: "view"}, {Resource: "request", Action: "create"},
			{Resource: "request", Action: "create_statutory"}, {Resource: "request", Action: "reraise"}},
		[]store.ScopeGrant{{Resource: "request", Scope: "own"}})
}

// USR-06 follow-up: a statutory duplicate refusal names the matching request
// only to a reader who may open it, on the new form and on a re-raise.
func TestR3ScreensStatutoryDuplicateDoesNotNameAHiddenRequest(t *testing.T) {
	f := newStatutoryFixture(t)
	first := createdID(t, f.s.postForm("/requests", f.tdsForm()))
	match, err := f.s.st.Request(f.s.ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	raiser := screensStatutoryOwnRaiser(f.s)
	rejected := f.s.insertRequest(t, map[string]any{
		"number": requestNumber(990), "status": "rejected", "treatment": "budget", "type": "statutory",
		"amount": 14860000, "purpose": "TDS deducted on vendor payments in October 2026", "short_title": "TDS October 2026", "vendor_payee": "Income Tax Department (TDS)",
		"needed_by": "2026-11-07", "statutory_category": "tds", "statutory_period": "2026-10",
		"requester_id": raiser.ID, "manager_id": f.approver, "submitted_at": sqlNow,
	})
	f.s.login("ownstat@example.test", "OwnStatPass123")

	body := responseBody(t, f.s.postForm("/requests", f.tdsForm()))
	mustContain(t, "new statutory form", strings.ToLower(body), "already on a request you can&#39;t open", `name="duplicate_reason"`)
	mustNotContain(t, "new statutory form", body, match.Number)

	resp := f.s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{})
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "statutory re-raise", strings.ToLower(body), "already on a request you can&#39;t open", `name="duplicate_reason"`)
	mustNotContain(t, "statutory re-raise", body, match.Number)

	// Positive control: once the match is theirs, it is named.
	if _, err := f.s.st.DB().Exec(`UPDATE payment_requests SET requester_id=? WHERE id=?`, raiser.ID, first); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "new statutory form", responseBody(t, f.s.postForm("/requests", f.tdsForm())), "already raised as "+match.Number)
	mustContain(t, "statutory re-raise", responseBody(t, f.s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{})), "already raised as "+match.Number)
}
