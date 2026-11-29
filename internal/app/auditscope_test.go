package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// Ruling R3-6 (QUA-02): a payment's page, its attachments and its audit rows
// follow one rule with the ledger. A payment against a request needs the
// payment scope to reach the payment as well as the request to be visible, so
// a reader with payment scope "own" cannot open, by id, a payment the ledger
// hides from them.
func TestAuditscopePaymentPageFollowsThePaymentScope(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Scope rule")
	s.loginAdmin()
	_, payID := s.settleOneRequest(1, headID, 500000, "5000.00", "settled", "2026-07-25")
	attID := s.seedPaymentAttachment(payID, s.admin().ID, s.seedAttachmentFile("advice.txt", "BANK-ADVICE-BODY"))
	month := "2026-07"
	const ref = "N221260725004417" // settleOneRequest's reference

	// Payment scope "own" (they entered none of it), request scope "all".
	s.seedProbeUser("ownpay@example.test", "Own Payer", "OwnPayPass123", "own-payments",
		[]store.Grant{{Resource: "payment", Action: "view"}, {Resource: "request", Action: "view"},
			{Resource: "attachment", Action: "view"}, {Resource: "audit", Action: "view"}},
		[]store.ScopeGrant{{Resource: "payment", Scope: "own"}, {Resource: "request", Scope: "all"}})
	s.login("ownpay@example.test", "OwnPayPass123")
	if body := s.get("/payments?month=" + month); strings.Contains(body, ref) {
		t.Fatal("fixture is wrong: the ledger lists the payment to a payment scope of own")
	}
	for _, path := range []string{fmt.Sprintf("/payments/%d", payID), fmt.Sprintf("/attachments/%d", attID)} {
		resp := s.request(http.MethodGet, path, nil, "")
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404: the ledger hides this payment", path, resp.StatusCode)
		}
		if strings.Contains(body, ref) || strings.Contains(body, "BANK-ADVICE-BODY") {
			t.Errorf("GET %s disclosed the payment the ledger hides", path)
		}
	}
	if body := s.get(fmt.Sprintf("/audit?entity=payment&id=%d", payID)); strings.Contains(body, ref) {
		t.Error("the audit log disclosed the payment's reference")
	}

	// Positive control: once the payment is theirs, the same reader opens it,
	// its attachment and its audit rows.
	if _, err := s.st.DB().Exec(`UPDATE payments SET entered_by=(SELECT id FROM users WHERE email='ownpay@example.test') WHERE id=?`, payID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fmt.Sprintf("/payments/%d", payID), fmt.Sprintf("/attachments/%d", attID)} {
		requireStatus(t, s.request(http.MethodGet, path, nil, ""), http.StatusOK)
	}
	if body := s.get("/payments?month=" + month); !strings.Contains(body, ref) {
		t.Error("positive control: the ledger does not list the reader's own payment")
	}
	if body := s.get(fmt.Sprintf("/payments/%d", payID)); !strings.Contains(body, ref) {
		t.Error("positive control: the reader's own payment page does not show its reference")
	}
}

// A payment against a request still needs that request to be visible, even
// with a payment scope of "all".
func TestAuditscopePaymentPageStillNeedsTheRequest(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Scope rule")
	s.loginAdmin()
	_, payID := s.settleOneRequest(1, headID, 500000, "5000.00", "settled", "2026-07-25")
	s.seedProbeUser("allpay@example.test", "All Payer", "AllPayPass123", "all-payments-own-requests",
		[]store.Grant{{Resource: "payment", Action: "view"}, {Resource: "request", Action: "view"}},
		[]store.ScopeGrant{{Resource: "payment", Scope: "all"}, {Resource: "request", Scope: "own"}})
	s.login("allpay@example.test", "AllPayPass123")
	resp := s.request(http.MethodGet, fmt.Sprintf("/payments/%d", payID), nil, "")
	_ = responseBody(t, resp)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /payments/%d = %d, want 404: the request is outside the reader's scope", payID, resp.StatusCode)
	}
	// Positive control: with request scope "all" it opens.
	s.seedProbeUser("allboth@example.test", "All Both", "AllBothPass123", "all-both",
		[]store.Grant{{Resource: "payment", Action: "view"}, {Resource: "request", Action: "view"}},
		[]store.ScopeGrant{{Resource: "payment", Scope: "all"}, {Resource: "request", Scope: "all"}})
	s.login("allboth@example.test", "AllBothPass123")
	requireStatus(t, s.request(http.MethodGet, fmt.Sprintf("/payments/%d", payID), nil, ""), http.StatusOK)
}

// AuditPage clamps an offset past the end to the last page, so the vendor
// history tab must page from the offset it was given back, not the one asked
// for: its Previous link then steps back from the page actually shown.
func TestAuditscopeVendorHistoryPagesFromTheClampedOffset(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	id := s.seedVendor(store.VendorInput{Name: "Clamp Supplier"})
	for i := range 60 {
		if _, err := s.st.DB().Exec(`INSERT INTO audit_log(actor_name,action,entity_type,entity_id,summary) VALUES('Seeder','update','vendor',?,?)`,
			id, fmt.Sprintf("Vendor change %02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	// 61 rows (the create and 60 changes): the last page starts at 50.
	body := s.get(fmt.Sprintf("/vendors/%d/history?offset=500", id))
	if !strings.Contains(body, fmt.Sprintf("/vendors/%d/history?offset=0", id)) || strings.Contains(body, "offset=450") {
		t.Fatal("the Previous link does not step back from the last page actually shown")
	}
	if !strings.Contains(body, "Created vendor Clamp Supplier") {
		t.Fatal("an offset past the end does not show the last page of the history")
	}
}

// auditscopeGoFilter is the scoped audit filter as /audit ran it in Go before
// ruling R3-7 moved it into SQL (auditWithinRequestScope, with the R3-6 rule
// in userReadsPayment). It is kept here as the oracle the SQL must match.
func auditscopeGoFilter(t *testing.T, a *App, u store.User, entries []store.AuditEntry) []store.AuditEntry {
	t.Helper()
	if a.seesWholeAudit(u) {
		return entries
	}
	ctx := t.Context()
	scope := a.auth.Scope(u, "request")
	visible := map[int64]bool{}
	var out []store.AuditEntry
	for _, entry := range entries {
		if entry.EntityType == "payment" {
			if entry.EntityID != nil {
				p, err := a.st.Payment(ctx, *entry.EntityID)
				if err == nil && a.userReadsPayment(ctx, u, p) {
					out = append(out, entry)
				}
			}
			continue
		}
		if entry.EntityType != "payment_request" {
			out = append(out, entry)
			continue
		}
		if entry.EntityID == nil {
			continue
		}
		id := *entry.EntityID
		if _, known := visible[id]; !known {
			req, err := a.st.Request(ctx, id)
			visible[id] = err == nil && a.auth.Can(u, "request", "view") && store.RequestInScope(scope, u.ID, req)
		}
		if visible[id] {
			out = append(out, entry)
		}
	}
	return out
}

// auditscopeSummaries walks every /audit page the signed-in user is shown and
// returns the AUDITSCOPE-ROW summaries on them, in page order, and the
// "Showing …" line of the first page.
func auditscopeSummaries(t *testing.T, s *appTestServer) ([]string, string) {
	t.Helper()
	var got []string
	var showing string
	for offset := 0; ; offset += auditPageSize {
		body := s.get(fmt.Sprintf("/audit?offset=%d", offset))
		if offset == 0 {
			if i := strings.Index(body, "Showing "); i >= 0 {
				showing, _, _ = strings.Cut(body[i:], "<")
			}
		}
		for rest := body; ; {
			i := strings.Index(rest, "AUDITSCOPE-ROW-")
			if i < 0 {
				break
			}
			got = append(got, rest[i:i+len("AUDITSCOPE-ROW-0000")])
			rest = rest[i+1:]
		}
		if !strings.Contains(body, fmt.Sprintf("offset=%d", offset+auditPageSize)) {
			return got, showing
		}
		if offset > 100*auditPageSize {
			t.Fatal("the audit pages never end")
		}
	}
}

// Ruling R3-7 (PERF-01): the scope moved from Go into SQL, and a narrowed
// reader must see exactly the rows the Go filter showed, in the same order,
// with the same total and paging. Every combination of request and payment
// grant and scope reads a log mixing request rows, payment rows (with and
// without a request), rows with no id or a missing record, and other rows.
func TestAuditscopeSQLScopeMatchesTheGoFilter(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Audit scope")
	// One sign-in per reader is more than the default per-client allowance, so
	// serve the same store from an App that allows them all, and use that App
	// for the Go filter too.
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
	for _, reqView := range []bool{false, true} {
		for _, reqScope := range []string{"", "own", "assigned", "all"} {
			for _, payView := range []bool{false, true} {
				for _, payScope := range []string{"", "own", "all"} {
					n++
					grants := []store.Grant{{Resource: "audit", Action: "view"}}
					if reqView {
						grants = append(grants, store.Grant{Resource: "request", Action: "view"})
					}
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
					email := fmt.Sprintf("reader%02d@example.test", n)
					u := s.seedProbeUser(email, fmt.Sprintf("Reader %02d", n), password, fmt.Sprintf("reader-%02d", n), grants, scopes)
					readers = append(readers, reader{u, email})
				}
			}
		}
	}
	people := []int64{admin.ID}
	for _, r := range readers {
		people = append(people, r.user.ID)
	}
	pick := func(i int) int64 { return people[i%len(people)] }

	db := s.st.DB()
	row := 0
	audit := func(entityType, entityID any) {
		row++
		if _, err := db.Exec(`INSERT INTO audit_log(actor_name,action,entity_type,entity_id,summary) VALUES('Seeder','update',?,?,?)`,
			entityType, entityID, fmt.Sprintf("AUDITSCOPE-ROW-%04d", row)); err != nil {
			t.Fatal(err)
		}
	}
	var requests []int64
	for i := range 40 {
		id := s.seedApprovedRequest(i+1, pick(i), pick(i*7+3), headID, 100000)
		requests = append(requests, id)
		audit("payment_request", id)
	}
	for i := range 60 {
		var requestID any
		if i%3 != 0 {
			requestID = requests[i%len(requests)]
		}
		res, err := db.Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id) VALUES(?,?,?,?,?,?)`,
			headID, "2026-07-01", 1000, "Payee", pick(i*5+1), requestID)
		if err != nil {
			t.Fatal(err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		audit("payment", id)
		if i%4 == 0 {
			audit("payment_request", requests[(i*3)%len(requests)])
		}
	}
	// Rows with no id, a missing record, another entity, or no entity at all.
	audit("payment", nil)
	audit("payment", 999999)
	audit("payment_request", nil)
	audit("payment_request", 999999)
	audit("budget", 1)
	audit("user", admin.ID)
	audit(nil, nil)

	for _, r := range readers {
		s.login(r.email, password)
		all, err := s.st.AuditPage(s.ctx, store.AuditQuery{})
		if err != nil {
			t.Fatal(err)
		}
		visible := auditscopeGoFilter(t, a, r.user, all.Entries)
		var want []string
		for _, e := range visible {
			if strings.HasPrefix(e.Summary, "AUDITSCOPE-ROW-") {
				want = append(want, e.Summary)
			}
		}
		got, showing := auditscopeSummaries(t, s)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: /audit shows\n  %v\nthe Go filter shows\n  %v", r.email, got, want)
		}
		if !strings.HasSuffix(strings.TrimSpace(showing), fmt.Sprintf(" of %d", len(visible))) {
			t.Errorf("%s: /audit says %q, the Go filter has %d rows", r.email, showing, len(visible))
		}
	}
}
