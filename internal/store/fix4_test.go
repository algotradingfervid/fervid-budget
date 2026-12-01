package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// fix4 follow-ups from the video re-recording (2026-12-02).

// Line 1 of a statutory split whose head belongs to another project is
// refused naming the line, as lines 2 and on are.
func TestFix4StatutoryLineOneHeadOfAnotherProject(t *testing.T) {
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	in := p.epfInput()
	in.Splits[0].HeadID = p.metHead // line 1 names Headquarters, with a Ridge Metro head
	_, err := s.CreateRequest(t.Context(), p.am, in)
	want := "Line 1: Ridge Metro Phase II / Site staff is not a head of Headquarters."
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// The self-review phrase ends the history line with a full stop.
func TestFix4SelfReviewPhraseEndsWithFullStop(t *testing.T) {
	u := User{ID: 7}
	got := selfReviewPhrase(u, Request{RequesterID: 7})
	if !strings.HasSuffix(got, ".") {
		t.Fatalf("selfReviewPhrase = %q, want a closing full stop", got)
	}
	if selfReviewPhrase(u, Request{RequesterID: 8}) != "" {
		t.Fatal("another requester's review got the phrase")
	}
}

// fix4SearchData plants two requests whose invoice numbers carry punctuation:
// one for a vendor, one paid to a typed payee.
func fix4SearchData(t *testing.T, s *Store) (requester, manager User, vendorRow, payeeRow int64) {
	t.Helper()
	requester, manager, headID := seedRequestActors(t, s)
	vendorID := seedVendorNamed(t, s, "Sundaram Electricals")
	row := func(seq int, invoice string, vendor bool) int64 {
		r := requestRow{
			"number": fmt.Sprintf("PR-2026-%06d", seq), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(1000 * seq),
			"short_title": "Switchgear", "purpose": "Panels", "invoice_no": invoice, "invoice_key": InvoiceKey(invoice),
			"requester_id": requester.ID, "manager_id": manager.ID,
		}
		if vendor {
			r["vendor_id"] = vendorID
		} else {
			r["vendor_payee"] = "Acme Landlord"
		}
		return insertRequestRow(t, s, r)
	}
	vendorRow = row(1, "SE/2026/0412", true)
	payeeRow = row(2, "AB-77", false)
	row(3, "SE/2026/0413", true) // a near miss that must not match
	return requester, manager, vendorRow, payeeRow
}

// Request search ignores punctuation in invoice numbers: "SE-2026-0412" and
// "SE20260412" find "SE/2026/0412" (its InvoiceKey), in every scope, in the
// list, the count and the tab counts. A search with no key (only
// punctuation) matches no invoice by key.
func TestFix4SearchMatchesInvoiceKey(t *testing.T) {
	s := newTestStore(t)
	requester, manager, vendorRow, payeeRow := fix4SearchData(t, s)
	cases := []struct {
		q    string
		want []int64
	}{
		{"SE-2026-0412", []int64{vendorRow}}, {"SE20260412", []int64{vendorRow}}, {"se 2026 0412", []int64{vendorRow}},
		{"SE/2026/0412", []int64{vendorRow}}, {"AB77", []int64{payeeRow}}, {"ab.77", []int64{payeeRow}},
		{"--", nil}, {"//", nil},
	}
	scopes := []struct {
		scope  string
		viewer int64
	}{{ScopeAll, manager.ID}, {ScopeAssigned, manager.ID}, {ScopeOwn, requester.ID}}
	for _, sc := range scopes {
		for _, c := range cases {
			opts := RequestListOptions{Scope: sc.scope, ViewerID: sc.viewer, Query: c.q, Bucket: "all"}
			if got := searchListedIDs(t, s, opts); !slices.Equal(got, c.want) {
				t.Errorf("scope %s, search %q: found %v, want %v", sc.scope, c.q, got, c.want)
			}
			if n, err := s.CountRequests(t.Context(), opts); err != nil || n != len(c.want) {
				t.Errorf("scope %s, search %q: count %d, %v; want %d", sc.scope, c.q, n, err, len(c.want))
			}
			counts, err := s.RequestTabCounts(t.Context(), opts)
			if err != nil || counts["all"] != len(c.want) {
				t.Errorf("scope %s, search %q: all tab %d, %v; want %d", sc.scope, c.q, counts["all"], err, len(c.want))
			}
			// A work queue's LIKE-only read finds it too.
			queue := opts
			queue.RoutedToViewer = true
			if sc.scope != ScopeOwn {
				if got := searchListedIDs(t, s, queue); !slices.Equal(got, c.want) {
					t.Errorf("queue, scope %s, search %q: found %v, want %v", sc.scope, c.q, got, c.want)
				}
			}
		}
	}
}

// The invoice-key match is read through indexes: the request_search MATCH for
// the text and idx_requests_invoice_key for the key, never a scan of
// payment_requests in the subquery, in both of the list's reads and the count.
func TestFix4SearchInvoiceKeyPlanUsesIndexes(t *testing.T) {
	s := newTestStore(t)
	_, manager, _, _ := fix4SearchData(t, s)
	opts := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: "SE-2026-0412", Bucket: "all"}
	type shape struct {
		name string
		q    string
		args []any
	}
	list, listArgs := requestListQuery(RequestPageOptions{RequestListOptions: opts})
	few, fewArgs := requestListQuery(RequestPageOptions{RequestListOptions: opts, fewMatches: true})
	count, countArgs := requestCountQuery(opts)
	for _, sh := range []shape{{"list", list, listArgs}, {"few matches", few, fewArgs}, {"count", count, countArgs}} {
		plan := queryPlan(t, s, sh.q, sh.args)
		if !strings.Contains(plan, "request_search") {
			t.Errorf("%s: the search does not read request_search:\n%s", sh.name, plan)
		}
		if !strings.Contains(plan, "idx_requests_invoice_key") {
			t.Errorf("%s: the invoice key is not read off idx_requests_invoice_key:\n%s", sh.name, plan)
		}
		for line := range strings.SplitSeq(plan, "\n") {
			if strings.Contains(line, "SCAN payment_requests") && !strings.Contains(line, "USING") {
				t.Errorf("%s: a bare scan of payment_requests: %q\n%s", sh.name, line, plan)
			}
		}
	}
}

// fix4ThreadOrder is the thread's lines as "kind:title-or-file".
func fix4ThreadOrder(t *testing.T, s *Store, id int64) []string {
	t.Helper()
	thread, err := s.RequestThread(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range thread {
		switch e.Kind {
		case "event":
			out = append(out, "event:"+e.Action)
		case "attachment":
			out = append(out, "attachment:"+e.FileName)
		default:
			out = append(out, e.Kind+":"+e.Body)
		}
	}
	return out
}

// The history puts each document where it was attached, even when later
// events fall in the same second: one attached at submit right after the
// submit, one uploaded later right after what came before it, and a comment
// in its own place.
func TestFix4ThreadOrdersAttachmentsByWhenAttached(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Sundaram Electricals Pvt Ltd")
	id, err := s.CreateRequest(ctx, req, RequestInput{Treatment: "budget", Type: "vendor_invoice",
		ShortTitle: "July switchgear", ProjectID: 1, HeadID: headID, Amount: 100000, Purpose: "panels",
		ManagerID: mgr.ID, VendorID: vendorID, InvoiceNo: "SE/26-27/1184", InvoiceDate: "2026-07-18",
		Attachments: []AttachmentInput{{OriginalName: "invoice.pdf", StoredPath: "/tmp/inv.pdf", MimeType: "application/pdf", SizeBytes: 12}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRequestComment(ctx, mgr, id, "Is this the final invoice?"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRequestAttachment(ctx, req, id, AttachmentInput{OriginalName: "delivery.pdf", StoredPath: "/tmp/d.pdf", MimeType: "application/pdf", SizeBytes: 9}); err != nil {
		t.Fatal(err)
	}
	if err := s.ApproveRequest(ctx, mgr, id, 100000, ""); err != nil {
		t.Fatal(err)
	}
	// Everything happened within one second, as a quick run through the app does.
	for _, q := range []string{
		`UPDATE audit_log SET created_at='2026-11-02 10:00:00' WHERE entity_type='payment_request' AND entity_id=?`,
		`UPDATE request_attachments SET created_at='2026-11-02 10:00:00' WHERE request_id=?`,
		`UPDATE request_comments SET created_at='2026-11-02 10:00:00' WHERE request_id=?`,
	} {
		if _, err := s.DB().ExecContext(ctx, q, id); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"event:submit", "attachment:invoice.pdf", "comment:Is this the final invoice?", "attachment:delivery.pdf", "event:approve"}
	if got := fix4ThreadOrder(t, s, id); !slices.Equal(got, want) {
		t.Fatalf("thread order\n got %v\nwant %v", got, want)
	}
	// A later second still comes later, whatever the ids say.
	if _, err := s.DB().ExecContext(ctx, `UPDATE request_attachments SET created_at='2026-11-02 10:00:05' WHERE request_id=? AND original_name='invoice.pdf'`, id); err != nil {
		t.Fatal(err)
	}
	want = []string{"event:submit", "comment:Is this the final invoice?", "attachment:delivery.pdf", "event:approve", "attachment:invoice.pdf"}
	if got := fix4ThreadOrder(t, s, id); !slices.Equal(got, want) {
		t.Fatalf("thread order by time\n got %v\nwant %v", got, want)
	}
}

// A vendor's create audit names the payment details it was given, never
// claiming a change.
func TestFix4VendorCreateAuditNamesPaymentParts(t *testing.T) {
	s := newTestStore(t)
	actor := vendorActor(t, s)
	id, err := s.CreateVendor(t.Context(), actor, VendorInput{Name: "Fix4 Traders", VendorType: "company", Status: "active",
		Bank: &VendorBank{AccountNumber: "123456789012", IFSC: "HDFC0000521", DefaultPaymentMode: "NEFT"}})
	if err != nil {
		t.Fatal(err)
	}
	var after string
	if err := s.DB().QueryRow(`SELECT after_json FROM audit_log WHERE entity_type='vendor' AND entity_id=? AND action='create'`, id).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(after, `"bank_changed_parts":["account number","IFSC","default payment mode"]`) {
		t.Fatalf("create audit does not name the parts given: %s", after)
	}
	if strings.Contains(after, "123456789012") || strings.Contains(after, "HDFC0000521") {
		t.Fatalf("create audit holds bank values: %s", after)
	}
}
