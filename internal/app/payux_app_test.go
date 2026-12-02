package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// Journeys round 2, payments (task payux): the screens and notices.

// V-pay-07, V-pay-09 (decisions 3 and 5): an installment tells the
// requester; a reversal tells the person who recorded the payment and the
// accountant whose reservation it ended, never the reverser.
func TestPayuxInstallmentAndReversalNotices(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("PayuxNotice")
	reqID, payID := s.settleOneRequest(1, headID, 1000000, "4000.00", "installment", reverseToday())
	if !hasEvent(notificationTitles(t, s, s.accountsR3Raiser()), notify.EventInstallmentPaid) {
		t.Fatal("the requester was not told part of the request was paid")
	}
	holder := s.seedRoleUser("hari.holder@example.test", "Hari Holder", "HolderPass12345", "Accounts")
	if err := s.st.ReserveRequest(s.ctx, holder, reqID); err != nil {
		t.Fatal(err)
	}
	rev, revUser := reverseAdminClient(t, s)
	requireStatus(t, rev.postForm(fmt.Sprintf("/payments/%d/reverse", payID), url.Values{"reason": {"Paid to the wrong account"}}), http.StatusSeeOther)
	for name, who := range map[string]int64{"payer": s.admin().ID, "holder": holder.ID} {
		if !hasEvent(notificationTitles(t, s, who), notify.EventPaymentReversedAccounts) {
			t.Fatalf("the %s was not told of the reversal: %v", name, notificationTitles(t, s, who))
		}
	}
	if hasEvent(notificationTitles(t, s, revUser.ID), notify.EventPaymentReversedAccounts) {
		t.Fatal("the reverser was told of their own reversal")
	}
	// Decision 4: the reverser is not offered Record payment, and is refused.
	detail := rev.get(fmt.Sprintf("/requests/%d", reqID))
	mustNotContain(t, "reverser's request page", detail, fmt.Sprintf(`action="/requests/%d/record-payment"`, reqID))
	refused := rev.postForm(fmt.Sprintf("/requests/%d/record-payment", reqID), url.Values{})
	body := responseBody(t, refused)
	requireStatus(t, refused, http.StatusForbidden)
	mustContain(t, "reverser taking it", body, "You reversed a payment on this request, so someone else must pay it again.")
}

// V-pay-03 (decision 2): a reversal on a closed balance goes back to the
// approver, whose screen asks them to decide again.
func TestPayuxReversalOfAClosedBalanceAsksTheApprover(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("PayuxClosed")
	reqID, payID := s.settleOneRequest(1, headID, 1000000, "4000.00", "installment", reverseToday())
	closer := s.seedRoleUser("cara.closer@example.test", "Cara Closer", "CloserPass12345", "Accounts")
	if err := s.st.CloseBalance(s.ctx, closer, reqID, "vendor cancelled the rest of the order"); err != nil {
		t.Fatal(err)
	}
	rev, _ := reverseAdminClient(t, s)
	page := rev.get(fmt.Sprintf("/payments/%d", payID))
	mustContain(t, "reverse form on a closed balance", page, "will be back with Stand-in Approver to decide again")
	requireStatus(t, rev.postForm(fmt.Sprintf("/payments/%d/reverse", payID), url.Values{"reason": {"Paid to the wrong account"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, reqID); got != "partial_review" {
		t.Fatalf("status = %q, want partial_review", got)
	}
	if !hasEvent(notificationTitles(t, s, s.accountsR3Approver()), notify.EventPaymentReversedReview) {
		t.Fatal("the approver was not asked to decide again")
	}
	review := rev.get(fmt.Sprintf("/requests/%d/partial-review", reqID))
	mustContain(t, "partial review after a reversal", review, "A payment was reversed after the balance had been written off", "No payment stays recorded")
}

// V-pay-04, V-pay-13: no Correct or Reverse form where it can only fail.
func TestPayuxFixFormsOnlyWhereTheyCanWork(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("PayuxForms")
	reqID, first := s.settleOneRequest(1, headID, 1000000, "4000.00", "installment", reverseToday())
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", reqID), url.Values{}), http.StatusSeeOther)
	requireStatus(t, s.postPayment(url.Values{"request_id": {strconvFormat(reqID)}, "head_id": {strconvFormat(headID)}, "paid_on": {reverseToday()},
		"amount": {"6000.00"}, "vendor_payee": {"Acme Landlord"}, "settlement": {"settled"}, "reference_no": {"UTR-PX-2"}}), http.StatusSeeOther)
	rev, _ := reverseAdminClient(t, s)
	page := rev.get(fmt.Sprintf("/payments/%d", first))
	mustContain(t, "earlier installment", page, "reverse PAY-")
	mustNotContain(t, "earlier installment", page, `id="reverse-payment"`)
	mustContain(t, "earlier installment", page, `id="correct-payment"`)

	if err := s.st.LockMonth(s.ctx, s.admin(), reverseToday()[:7], "closing the books"); err != nil {
		t.Fatal(err)
	}
	page = rev.get(fmt.Sprintf("/payments/%d", first))
	mustContain(t, "locked month", page, "The month this payment was made in is locked")
	mustNotContain(t, "locked month", page, `id="correct-payment"`, `id="reverse-payment"`)
}

// V-pay-05, V-pay-06, V-pay-16: the ledger, the payment page and the
// vendor tab name a reversal and an installment for what they are.
func TestPayuxWordingOfReversedAndInstallmentPayments(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("PayuxWords")
	_, payID := s.settleOneRequest(1, headID, 1000000, "4000.00", "installment", reverseToday())
	page := s.get(fmt.Sprintf("/payments/%d", payID))
	mustContain(t, "installment payment page", page, "Installment — balance payable later")
	mustNotContain(t, "installment payment page", page, "Partial payment recorded")
	rev, _ := reverseAdminClient(t, s)
	requireStatus(t, rev.postForm(fmt.Sprintf("/payments/%d/reverse", payID), url.Values{"reason": {"Paid to the wrong account"}}), http.StatusSeeOther)
	ledger := s.get("/payments?month=" + reverseToday()[:7] + "&status=voided")
	mustContain(t, "ledger", ledger, "Reversed by Rekha Reverser · paid by")
}

// V-pay-21: a release without a reason redraws the form, as a sentence,
// with what was typed kept.
func TestPayuxReleaseRefusalRedrawsTheForm(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("PayuxRelease")
	reqID := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 100000)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", reqID), url.Values{}), http.StatusSeeOther)
	resp := s.postForm(fmt.Sprintf("/requests/%d/release", reqID), url.Values{"reason": {"Wrong invoice"}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "refused release", body, "Confirm that no payment was initiated before releasing.", `id="reservation-form"`, ">Wrong invoice</textarea>")
}

// V-adm-17: an empty Payment modes list is refused; repeats are dropped.
func TestPayuxPaymentModesListRules(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.postForm("/configuration", url.Values{"payment_modes": {" , "}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "blank modes", body, "list at least one payment mode")
	requireStatus(t, s.postForm("/configuration", url.Values{"payment_modes": {"NEFT, neft, UPI"}}), http.StatusSeeOther)
	settings, err := s.st.AppSettings(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if settings["payment_modes"] != "NEFT, UPI" {
		t.Fatalf("payment_modes = %q, want NEFT, UPI", settings["payment_modes"])
	}
}

// V-adm-16: a holder whose role lost payment:process can neither open the
// pay form nor preview the settlement.
func TestPayuxHolderWithoutProcessIsRefusedAtTheForm(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("PayuxProcess")
	reqID := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 100000)
	acc := s.seedRoleUser("nora.np@example.test", "Nora Noprocess", "NoraPass123456", "Accounts")
	if err := s.st.ReserveRequest(s.ctx, acc, reqID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`DELETE FROM role_permissions WHERE resource='payment' AND action='process' AND role_id=(SELECT id FROM roles WHERE name='Accounts')`); err != nil {
		t.Fatal(err)
	}
	c := newAppTestClient(t, s)
	c.login("nora.np@example.test", "NoraPass123456")
	for _, resp := range []*http.Response{
		c.request(http.MethodGet, fmt.Sprintf("/payments/new?request=%d", reqID), nil, ""),
		c.postForm(fmt.Sprintf("/requests/%d/settlement-preview", reqID), url.Values{"amount": {"1000.00"}}),
	} {
		body := responseBody(t, resp)
		requireStatus(t, resp, http.StatusForbidden)
		if !strings.Contains(body, "Paying a request needs the Payments · Process permission") {
			t.Fatalf("refusal missing: %s", firstLines(body))
		}
	}
	_ = store.ErrPayNeedsProcess
}

// V-pay-14: a payment form open while a payment was reversed is refused in
// the reversal's own words, not as "no longer reserved by you".
func TestPayuxPayingAfterAReversalSaysSo(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("PayuxMeanwhile")
	reqID, payID := s.settleOneRequest(1, headID, 1000000, "4000.00", "installment", reverseToday())
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", reqID), url.Values{}), http.StatusSeeOther)
	rev, _ := reverseAdminClient(t, s)
	requireStatus(t, rev.postForm(fmt.Sprintf("/payments/%d/reverse", payID), url.Values{"reason": {"Paid to the wrong account"}}), http.StatusSeeOther)
	resp := s.postPayment(url.Values{"request_id": {strconvFormat(reqID)}, "head_id": {strconvFormat(headID)}, "paid_on": {reverseToday()},
		"amount": {"6000.00"}, "vendor_payee": {"Acme Landlord"}, "settlement": {"settled"}, "reference_no": {"UTR-PX-M"}, "expected_paid": {"400000"}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusConflict)
	mustContain(t, "paying after a reversal", body, "was reversed after this form opened")
	mustNotContain(t, "paying after a reversal", body, "no longer reserved by you")
}

// V-pay-28 (decision 6): a TDS amount that is not its rate of the gross is
// warned about, beyond ₹1 of rounding; a match, or no rate, says nothing.
func TestPayuxRateMismatchWarning(t *testing.T) {
	for _, c := range []struct {
		rate   string
		amount int64
		warn   bool
	}{
		{"1", 500000, true},    // 1% of ₹1,20,000 entered as ₹5,000
		{"1", 120000, false},   // exactly ₹1,200
		{"1", 120090, false},   // within ₹1
		{"1%", 130000, true},   // ₹100 off
		{"", 500000, false},    // no rate, nothing to compare
		{"abc", 500000, false}, // a refused rate is not repeated
	} {
		got := rateMismatch(12000000, c.rate, c.amount)
		if (got != "") != c.warn {
			t.Errorf("rateMismatch(%q, %d) = %q, want warning %v", c.rate, c.amount, got, c.warn)
		}
	}
	if got := rateMismatch(12000000, "1", 500000); !strings.Contains(got, "would be ₹1,200.00") {
		t.Errorf("warning %q does not say what the rate gives", got)
	}
}
