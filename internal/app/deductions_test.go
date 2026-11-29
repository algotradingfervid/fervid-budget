package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"
)

// deductionsAppFixture is a ₹1,00,000 vendor request that Priya Nair (an
// Accounts Manager) reviewed with ₹2,000 TDS under 194C at 2% and assigned to
// the administrator, who is signed in. There is no review flow on this branch,
// so the review's end state is written directly.
func deductionsAppFixture(t *testing.T) (*appTestServer, int64) {
	t.Helper()
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Ded")
	requester := s.seedRequester("sneha@example.test", "Sneha Pillai", "SnehaPass1234")
	priya := s.seedColleague("priya@example.test", "Priya Nair", "PriyaPass1234")
	reqID, _ := s.seedVendorRequest(141, requester.ID, s.accountsR3Approver(), headID, 10000000, "Sundaram Electricals Pvt Ltd")
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP,
		assigned_by=?, accounts_reviewed_by=?, accounts_reviewed_at=CURRENT_TIMESTAMP, assign_note='Pay before Friday' WHERE id=?`,
		admin.ID, priya.ID, priya.ID, reqID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`INSERT INTO request_deductions(request_id,kind,section,rate,amount) VALUES(?,'tds','194C','2',200000)`, reqID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	return s, reqID
}

func deductionsPaymentForm(reqID int64, amount string) url.Values {
	return url.Values{"request_id": {strconvFormat(reqID)}, "paid_on": {time.Now().Format(time.DateOnly)},
		"amount": {amount}, "settlement": {"settled"}, "reference_no": {"N309261105004217"}, "payment_mode": {"bank_transfer"}}
}

// Screen D: the assignee sees the gross, each deduction read-only and the net,
// and the bank amount opens filled in with the net.
func TestPaymentEntryShowsDeductionsReadOnly(t *testing.T) {
	s, reqID := deductionsAppFixture(t)
	body := s.get(fmt.Sprintf("/payments/new?request=%d", reqID))
	mustContain(t, "payment entry", body,
		"Assigned to you by Priya Nair", "What to transfer", "Approved (gross)", "TDS 194C at 2%", "− ₹2,000.00",
		`class="cmp-row net"`, "Net to transfer", "Deductions set by", "you can't change them",
		"Amount sent to the bank", `value="98,000.00"`, `data-approved="9800000"`,
		"Approved amount less the deductions Priya Nair set.",
		"The request will complete at ₹1,00,000.00 (₹98,000.00 bank &#43; ₹2,000.00 TDS).",
		"Release back to Accounts review")
	mustNotContain(t, "payment entry", body, "Amount actually paid", "What was approved", `name="deduction`)
}

// The confirm window: a payment that matches the net completes at the gross
// with no reason asked for, and today's "handled outside this system" line is
// gone.
func TestSettlementPreviewWithDeductions(t *testing.T) {
	s, reqID := deductionsAppFixture(t)
	resp := s.postFormHX(fmt.Sprintf("/requests/%d/settlement-preview", reqID), deductionsPaymentForm(reqID, "98,000.00"))
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "confirm window", body, "Approved (gross)", "Sent to the bank", "TDS 194C at 2%", "set by Priya Nair",
		"Completed at ₹1,00,000.00", "₹98,000.00 bank &#43; ₹2,000.00 TDS", "Nothing is short, so no reason is needed.",
		`name="settlement" value="settled"`)
	mustNotContain(t, "confirm window", body, "handled outside this system")
}

// Paying the net completes the request at the gross; the request page shows
// the deductions block and the history line, and the register shows the bank
// amount and the deductions.
func TestPaymentWithDeductionsShownAfterPayment(t *testing.T) {
	s, reqID := deductionsAppFixture(t)
	requireStatus(t, s.postPayment(deductionsPaymentForm(reqID, "98,000.00")), http.StatusSeeOther)
	if got := requestStatusApp(t, s, reqID); got != "completed" {
		t.Fatalf("status = %q, want completed", got)
	}
	detail := s.get(fmt.Sprintf("/requests/%d", reqID))
	block := between(t, detail, `id="deductions-outcome"`, "</section>")
	mustContain(t, "request deductions block", block,
		"Payment outcome", "Settled in full", "Approved (gross)", "TDS 194C at 2%",
		"set by Priya Nair in Accounts review", "Sent to the bank", "₹98,000.00", "N309261105004217",
		`class="cmp-row match"`, "Settled", "₹1,00,000.00", "on Operations Ded / Rent Ded in "+time.Now().Format("January 2006"))
	mustContain(t, "history", detail,
		"recorded ₹98,000.00 paid to the bank and completed it at ₹1,00,000.00 (₹98,000.00 bank &#43; ₹2,000.00 TDS)")

	var payID int64
	if err := s.st.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, reqID).Scan(&payID); err != nil {
		t.Fatal(err)
	}
	payment := s.get(fmt.Sprintf("/payments/%d", payID))
	mustContain(t, "payment page", payment, `<span class="l">TDS 194C at 2%</span><span class="v">₹2,000.00</span>`,
		`<span class="l">Sent to the bank</span><span class="v">₹98,000.00</span>`)

	register := s.get("/payments?month=" + currentMonthForTest())
	// Bank and deductions share one cell and the mode sits under the
	// reference and who entered it under the status, so the register fits
	// 1280 px with Actions in view.
	mustContain(t, "payments register", register, `<th class="num">Bank · deductions</th>`,
		`data-label="Bank · deductions">₹98,000.00<span class="t-sub">less ₹2,000.00</span>`,
		`<small>Bank transfer · N309261105004217</small>`, `<span class="t-sub">by `)
	mustNotContain(t, "payments register", register, "<th>Mode</th>", `<th class="num">Deductions</th>`, "<th>Entered by</th>")
}

// Before payment, the request page shows what the assignee will transfer.
func TestRequestDetailShowsDeductionsBeforePayment(t *testing.T) {
	s, reqID := deductionsAppFixture(t)
	detail := s.get(fmt.Sprintf("/requests/%d", reqID))
	block := between(t, detail, `id="deductions-outcome"`, "</section>")
	mustContain(t, "deductions before payment", block, "What to transfer", "Approved (gross)", "TDS 194C at 2%", "Net to transfer", "₹98,000.00")
}

// A bank amount above the net is refused with the mock-up's words.
func TestPaymentOverNetRefusedOnScreen(t *testing.T) {
	s, reqID := deductionsAppFixture(t)
	resp := s.postPayment(deductionsPaymentForm(reqID, "99,000.00"))
	body := responseBody(t, resp)
	mustContain(t, "over net", body, "₹99,000.00 is more than the net to transfer of ₹98,000.00.")
	if got := requestStatusApp(t, s, reqID); got != "processing" {
		t.Fatalf("status = %q, want processing", got)
	}
}
