package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Round-2 VERBAL fixes: DAT-05, DAT-02 and DAT-07 (ruling R2-5), INP-08 and
// the history half of R2-16.

// r2VerbalRevision is the revision of request id as a screen would show it
// now, or "" when there is no such request.
func r2VerbalRevision(t *testing.T, s *Store, id int64) string {
	t.Helper()
	req, err := s.Request(t.Context(), id)
	if errors.Is(err, ErrNotFound) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.RequestEditRevision(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

// r2VerbalVendorRequest is a pending urgent vendor invoice the requester can
// edit, with a verbal approval the requester recorded.
func r2VerbalVendorRequest(t *testing.T, f *reviewFixture, seq int, vendorID int64) int64 {
	t.Helper()
	extra := requesterVerbal(f.requester.ID)
	for k, v := range (requestRow{"vendor_id": vendorID, "vendor_payee": "", "invoice_no": "INV-77", "invoice_date": "2026-07-01", "short_title": "Switchgear"}) {
		extra[k] = v
	}
	return seedUrgentPending(t, f.s, seq, f.requester.ID, f.manager.ID, f.headID, extra)
}

// DAT-05: Accounts opened the pay-on-verbal confirm window for ₹1,000; the
// requester then raised the amount. Confirming the old window must pay
// nothing, and the request must keep waiting for approval.
func TestR2VerbalPayRefusesARequestEditedAfterTheWindowOpened(t *testing.T) {
	ctx := context.Background()
	s, requester, _, _, id := staleVerbalFixture(t)
	acc := seedUser(t, s, "acc@example.com", "Arun Accounts", "admin")
	if _, err := s.DB().Exec(`UPDATE payment_requests SET amount=100000, verbal_how='', verbal_on=NULL, verbal_note='', verbal_recorded_by=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	shown := r2VerbalRevision(t, s, id)
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	in := requestInputOf(r)
	in.Amount = 90000000 // ₹9,00,000
	if err := s.UpdateRequest(ctx, requester, id, in); err != nil {
		t.Fatal(err)
	}
	v := &VerbalApproval{How: "phone", On: localTodayForMark(), Note: "OK on phone for 1,000"}
	err = s.PayOnVerbalApproval(ctx, acc, id, true, v, shown, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("stale confirm: err = %v, want a changed-request refusal", err)
	}
	if got := readVerbalRow(t, s, id); got.Status != "pending" || got.PaidOnVerbal != 0 || got.ApprovedAm.Valid || got.ProcessingBy.Valid {
		t.Fatalf("a stale confirm changed the request: %+v", got)
	}
	// Positive control: the window opened again shows ₹9,00,000 and pays it.
	if err := s.PayOnVerbalApproval(ctx, acc, id, true, v, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("fresh confirm: %v", err)
	}
	if got := readVerbalRow(t, s, id); got.Status != "processing" || got.ApprovedAm.Int64 != 90000000 {
		t.Fatalf("fresh confirm: %+v", got)
	}
}

// A blank revision is never current.
func TestR2VerbalPayRefusesABlankRevision(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requesterVerbal(requester.ID))
	if err := s.PayOnVerbalApproval(ctx, acc, id, true, nil, "", true); !errors.Is(err, ErrValidation) {
		t.Fatalf("blank revision: err = %v, want ErrValidation", err)
	}
	if got := readVerbalRow(t, s, id); got.Status != "pending" {
		t.Fatalf("status = %q after a blank revision", got.Status)
	}
}

// DAT-02: the Accounts Manager's verbal pay-out is bound to the revision the
// review page showed.
func TestR2VerbalAMPayoutRefusesAStaleRevision(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := r2VerbalVendorRequest(t, f, 970, seedVendorNamed(t, f.s, "Alpha Traders"))
	shown := f.revision(t, id)
	// The requester corrects the purpose after the review page opened: an
	// edit that keeps the verbal approval but moves the revision.
	r, err := f.s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	in := requestInputOf(r)
	in.Purpose = "Generator alternator repair, second visit"
	if err := f.s.UpdateRequest(ctx, f.requester, id, in); err != nil {
		t.Fatal(err)
	}
	err = f.s.PayOnVerbalAndAssign(ctx, f.am, id, true, nil, AccountsDecision{AssigneeID: f.acc1.ID, Revision: shown}, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("stale pay-out: err = %v, want a changed-request refusal", err)
	}
	if got := requestStatus(t, f.s, id); got != "pending" {
		t.Fatalf("status = %q after a stale pay-out", got)
	}
	// Positive control: at the current revision it goes through.
	if err := f.s.PayOnVerbalAndAssign(ctx, f.am, id, true, nil, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatalf("current revision: %v", err)
	}
	if got := requestStatus(t, f.s, id); got != "processing" {
		t.Fatalf("status = %q after the pay-out", got)
	}
}

// DAT-02 (t02): the vendor is swapped after the review page opened. The old
// page is refused, and the swap voided the verbal approval, so there is
// nothing left to pay on.
func TestR2VerbalAMPayoutRefusesAfterAVendorSwap(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	alpha, beta := seedVendorNamed(t, f.s, "Alpha Traders"), seedVendorNamed(t, f.s, "Beta Supplies")
	id := r2VerbalVendorRequest(t, f, 971, alpha)
	shown := f.revision(t, id)
	r, err := f.s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	in := requestInputOf(r)
	in.VendorID = beta
	if err := f.s.UpdateRequest(ctx, f.requester, id, in); err != nil {
		t.Fatal(err)
	}
	err = f.s.PayOnVerbalAndAssign(ctx, f.am, id, true, nil, AccountsDecision{AssigneeID: f.acc1.ID, Revision: shown}, true)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("pay-out after a vendor swap: err = %v, want ErrValidation", err)
	}
	if got := requestStatus(t, f.s, id); got != "pending" {
		t.Fatalf("status = %q after the refused pay-out", got)
	}
	if after, _ := f.s.Request(ctx, id); after.VerbalOn != "" {
		t.Fatalf("the vendor swap kept the verbal approval: %+v", after)
	}
}

// R2-5: changing the vendor, the payee or the urgency voids a recorded
// verbal approval, as changing the approver or amount already did.
func TestR2VerbalEditVoidsTheVerbalApprovalOnVendorPayeeOrUrgency(t *testing.T) {
	t.Run("vendor", func(t *testing.T) {
		s, requester, _, _, id := staleVerbalFixture(t)
		v1, v2 := seedVendorNamed(t, s, "Alpha Traders"), seedVendorNamed(t, s, "Beta Supplies")
		if _, err := s.DB().Exec(`UPDATE payment_requests SET type='vendor_invoice', vendor_id=?, vendor_payee='', invoice_no='INV-9', invoice_date='2026-07-01', expense_date=NULL WHERE id=?`, v1, id); err != nil {
			t.Fatal(err)
		}
		r, err := s.Request(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		in := requestInputOf(r)
		in.VendorID = v2
		if err := s.UpdateRequest(context.Background(), requester, id, in); err != nil {
			t.Fatal(err)
		}
		assertNoVerbal(t, s, id)
	})
	t.Run("payee", func(t *testing.T) {
		s, requester, _, _, id := staleVerbalFixture(t)
		if _, err := s.DB().Exec(`UPDATE payment_requests SET treatment='recoverable', type='recoverable', recoverable_category='emd', head_id=NULL,
			vendor_payee='Tender Authority', expected_return_date=?, repayment_notes='refund after award', expense_date=NULL WHERE id=?`, r4TextReturnDate, id); err != nil {
			t.Fatal(err)
		}
		r, err := s.Request(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		in := requestInputOf(r)
		in.VendorPayee = "Someone Else Ltd"
		if err := s.UpdateRequest(context.Background(), requester, id, in); err != nil {
			t.Fatal(err)
		}
		assertNoVerbal(t, s, id)
	})
	t.Run("urgency reason kept, urgent kept", func(t *testing.T) {
		// Positive control: the same edit with nothing that matters changed
		// keeps the verbal approval.
		s, requester, _, _, id := staleVerbalFixture(t)
		r, err := s.Request(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		in := requestInputOf(r)
		in.ShortTitle = "Generator repair, Block C"
		if err := s.UpdateRequest(context.Background(), requester, id, in); err != nil {
			t.Fatal(err)
		}
		if after, _ := s.Request(context.Background(), id); after.VerbalOn == "" {
			t.Fatalf("an unrelated edit dropped the verbal approval: %+v", after)
		}
	})
}

// DAT-07 (t11): sending a request back to its approver clears the verbal
// approval, so it cannot be paid on it again at once.
func TestR2VerbalSendBackClearsTheVerbalApproval(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := f.inReview(t, requestRow{"urgent": 1, "urgency_reason": "Crane hire today",
		"verbal_how": "phone", "verbal_on": localDay(0), "verbal_note": "OK on call", "verbal_recorded_by": f.requester.ID})
	if err := f.s.AccountsSendBack(ctx, f.am, id, "Wrong vendor bank details on the invoice", f.revision(t, id), 0, true); err != nil {
		t.Fatal(err)
	}
	r, err := f.s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "pending" || r.VerbalOn != "" || r.VerbalHow != "" || r.VerbalRecordedBy != nil {
		t.Fatalf("after send back: status=%q verbal on=%q how=%q by=%v", r.Status, r.VerbalOn, r.VerbalHow, r.VerbalRecordedBy)
	}
	page, err := f.s.AccountsReviewList(ctx, AccountsReviewOptions{Scope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range page.Requests {
		if row.ID == id {
			t.Fatal("the sent-back request is in the verbal queue again")
		}
	}
	err = f.s.PayOnVerbalAndAssign(ctx, f.am, id, true, nil, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("pay-out on the old verbal approval: err = %v, want ErrValidation", err)
	}
	// The audit row shows the clearing.
	a := latestMarkAudit(t, f.s, id)
	if a.Action != "accounts_return" || !strings.Contains(a.BeforeJSON, `"VerbalHow":"phone"`) || !strings.Contains(a.AfterJSON, `"VerbalHow":""`) {
		t.Fatalf("send-back audit does not show the cleared verbal approval: %s\n%s", a.BeforeJSON, a.AfterJSON)
	}
}

// INP-08: a deduction's rate is a percentage from 0 to 100.
func TestR2VerbalDeductionRateMustBeAPercentage(t *testing.T) {
	for _, bad := range []string{"five hundred", "500", "-2", "2.5.1", "1e2"} {
		_, err := CleanDeductions(10000000, []Deduction{{Kind: "tds", Rate: bad, Amount: 200000}})
		if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "rate") {
			t.Errorf("rate %q: err = %v, want a rate refusal", bad, err)
		}
	}
	// Positive control: plain, decimal, with a % sign, or none at all.
	for rate, want := range map[string]string{"2": "2", "1.5": "1.5", " 2% ": "2", "2 %": "2", "": "", "100": "100", "0": "0"} {
		ds, err := CleanDeductions(10000000, []Deduction{{Kind: "tds", Rate: rate, Amount: 200000}})
		if err != nil {
			t.Errorf("rate %q: %v", rate, err)
			continue
		}
		if ds[0].Rate != want {
			t.Errorf("rate %q stored as %q, want %q", rate, ds[0].Rate, want)
		}
	}
}

// R2-16, the history half: a payment with deductions names the amount it
// settled as well as the bank transfer and the deductions.
func TestR2VerbalInstallmentHistoryNamesTheGross(t *testing.T) {
	actor := User{Name: "Arun Accounts"}
	ds := []Deduction{{Kind: "tds", Amount: 100000}}
	got := deductionsSettleSummary(actor, "installment", 2000000, 2100000, 2900000, "accounts_review", ds, "")
	want := "Arun Accounts recorded ₹20,000.00 paid to the bank (₹21,000.00 settled: ₹20,000.00 bank + ₹1,000.00 TDS); ₹29,000.00 remains, back to Accounts review"
	if got != want {
		t.Errorf("installment line\n got %q\nwant %q", got, want)
	}
	got = deductionsSettleSummary(actor, "settled", 2850000, 5000000, 0, "completed", []Deduction{{Kind: "tds", Amount: 50000}}, "")
	want = "Arun Accounts recorded ₹28,500.00 paid to the bank and completed it at ₹50,000.00 (₹29,000.00 settled: ₹28,500.00 bank + ₹500.00 TDS)"
	if got != want {
		t.Errorf("settle line\n got %q\nwant %q", got, want)
	}
}

// PERF-12: the deduction lines of many requests come back in one read.
func TestR2VerbalRequestDeductionsForManyRequests(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	a, b, c := f.inReview(t, nil), f.inReview(t, nil), f.inReview(t, nil)
	for _, id := range []int64{a, b} {
		if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: reviewTDS2000, Revision: f.revision(t, id)}, true); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.s.RequestDeductionsFor(ctx, []int64{a, b, c})
	if err != nil {
		t.Fatal(err)
	}
	if len(got[a]) != 1 || len(got[b]) != 1 || len(got[c]) != 0 || got[a][0].Amount != 200000 || got[a][0].Section != "194C" {
		t.Fatalf("deductions by request = %+v", got)
	}
	if empty, err := f.s.RequestDeductionsFor(ctx, nil); err != nil || len(empty) != 0 {
		t.Fatalf("no ids: %v, %v", empty, err)
	}
}
