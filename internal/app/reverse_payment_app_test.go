package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// reverseToday is today's local date, the payment date these tests use.
func reverseToday() string { return time.Now().Format("2006-01-02") }

// reverseAdminClient signs in a second administrator, who neither raised,
// approved nor paid the fixtures' requests, so separation of duties lets
// them reverse.
func reverseAdminClient(t *testing.T, s *appTestServer) (*appTestServer, store.User) {
	t.Helper()
	u := s.seedUser("rekha.reverser@example.test", "Rekha Reverser", "ReverserPass123", "admin", "Admin")
	c := newAppTestClient(t, s)
	c.login("rekha.reverser@example.test", "ReverserPass123")
	return c, u
}

// The payment page offers the reverse form to an administrator who did not
// raise, approve or pay the request. A reason is required (refused in place
// as a sentence, the form open again); a reversal puts the request back to be
// paid, says so, marks the payment Reversed and tells the requester and the
// approver, with the reversed payment's amount, not the person who reversed it.
func TestReversePaymentFromThePaymentPage(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("Reverse")
	// ₹3,000 paid against ₹5,000 approved: the notice must say ₹3,000.00.
	reqID, payID := s.settleOneRequest(1, headID, 500000, "3000.00", "partial", reverseToday())
	rev, revUser := reverseAdminClient(t, s)

	// The admin recorded the payment, so is not offered the forms.
	mustNotContain(t, "payer's payment page", s.get(fmt.Sprintf("/payments/%d", payID)), `/reverse"`, `/correct"`)

	page := rev.get(fmt.Sprintf("/payments/%d", payID))
	mustContain(t, "payment page", page, `action="/payments/`+strconvFormat(payID)+`/reverse"`, `action="/payments/`+strconvFormat(payID)+`/correct"`, "Refunds are outside this version.")

	blank := rev.postForm(fmt.Sprintf("/payments/%d/reverse", payID), url.Values{"reason": {"   "}})
	body := responseBody(t, blank)
	requireStatus(t, blank, http.StatusBadRequest)
	mustContain(t, "refused reversal", body, "Give a reason for reversing this payment", `<details id="reverse-payment" class="inline-danger" open>`)
	if got := requestStatusApp(t, s, reqID); got != "partial_review" {
		t.Fatalf("status after a refused reversal = %q, want partial_review", got)
	}

	resp := rev.postForm(fmt.Sprintf("/payments/%d/reverse", payID), url.Values{"reason": {"Paid to the wrong account"}})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if got := requestStatusApp(t, s, reqID); got != "approved" {
		t.Fatalf("status after reversal = %q, want approved", got)
	}
	page = rev.get(fmt.Sprintf("/payments/%d", payID))
	mustContain(t, "reversed payment page", page, "Payment reversed.", "This payment was reversed", "Reason: Paid to the wrong account", `<span class="pill bad">Reversed</span>`)
	mustNotContain(t, "reversed payment page", page, `/reverse"`, `/correct"`)

	detail := rev.get(fmt.Sprintf("/requests/%d", reqID))
	mustContain(t, "request page", detail, `<span class="pill bad">Reversed</span>`)

	for _, who := range []int64{s.accountsR3Raiser(), s.accountsR3Approver()} {
		titles := notificationTitles(t, s, who)
		var notice string
		for _, title := range titles {
			if strings.HasPrefix(title, notify.EventPaymentReversed+"|") {
				notice = title
			}
		}
		if notice == "" {
			t.Fatalf("user %d was not told of the reversal: %v", who, titles)
		}
		if !strings.Contains(notice, "₹3,000.00") || strings.Contains(notice, "₹5,000.00") {
			t.Fatalf("reversal notice %q should name the reversed ₹3,000.00, not the approved ₹5,000.00", notice)
		}
	}
	if hasEvent(notificationTitles(t, s, revUser.ID), notify.EventPaymentReversed) {
		t.Fatal("the person who reversed it was notified of their own reversal")
	}

	// Accounts pays it again from the queue.
	again := url.Values{"request_id": {strconvFormat(reqID)}, "head_id": {strconvFormat(headID)}, "paid_on": {reverseToday()},
		"amount": {"5000.00"}, "vendor_payee": {"Acme Landlord"}, "settlement": {"settled"}, "reference_no": {"UTR-AGAIN"}}
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", reqID), url.Values{}), http.StatusSeeOther)
	requireStatus(t, s.postPayment(again), http.StatusSeeOther)
	if got := requestStatusApp(t, s, reqID); got != "completed" {
		t.Fatalf("status after paying again = %q, want completed", got)
	}
}

// The typo fix changes the reference, and one that changes nothing is
// refused in place.
func TestCorrectLinkedPaymentFromThePaymentPage(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("Correct")
	_, payID := s.settleOneRequest(1, headID, 500000, "5000.00", "settled", reverseToday())
	rev, _ := reverseAdminClient(t, s)

	// The person who recorded it is refused as a sentence.
	own := s.postForm(fmt.Sprintf("/payments/%d/correct", payID), url.Values{"reference_no": {"UTR-MINE"}, "payment_mode": {"rtgs"}, "reason": {"typo"}})
	body := responseBody(t, own)
	requireStatus(t, own, http.StatusForbidden)
	mustContain(t, "recorder correcting", body, "You recorded, reserved or checked a payment on this request, so someone else must reverse or correct it.")

	resp := rev.postForm(fmt.Sprintf("/payments/%d/correct", payID), url.Values{"reference_no": {"UTR-FIXED-1"}, "payment_mode": {"rtgs"}, "remarks": {"bank advice"}, "reason": {"UTR typed wrong"}})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	p, err := s.st.Payment(s.ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if p.ReferenceNo != "UTR-FIXED-1" || p.PaymentMode != "rtgs" || p.Amount != 500000 {
		t.Fatalf("corrected payment = %+v", p)
	}
	page := rev.get(fmt.Sprintf("/payments/%d", payID))
	mustContain(t, "corrected payment page", page, "Payment details corrected.", "UTR typed wrong")

	same := rev.postForm(fmt.Sprintf("/payments/%d/correct", payID), url.Values{"reference_no": {"UTR-FIXED-1"}, "payment_mode": {"rtgs"}, "remarks": {"bank advice"}, "reason": {"again"}})
	body = responseBody(t, same)
	requireStatus(t, same, http.StatusBadRequest)
	mustContain(t, "unchanged correction", body, "Nothing was changed", `<details id="correct-payment" open>`)
}

// An accountant without payment:reverse gets 403 from both routes, and the
// approver (an administrator here) is not offered the forms and is refused
// as a sentence on the page.
func TestReversePaymentRefusesTheUngrantedAndTheApprover(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("Refuse")
	reqID, payID := s.settleOneRequest(1, headID, 500000, "5000.00", "settled", reverseToday())
	rev, revUser := reverseAdminClient(t, s)

	clerk := newAppTestClient(t, s)
	s.seedRoleUser("clerk@example.test", "Chitra Clerk", "ClerkPass12345", "Accounts")
	clerk.login("clerk@example.test", "ClerkPass12345")
	page := clerk.get(fmt.Sprintf("/payments/%d", payID))
	mustNotContain(t, "accountant's payment page", page, `/reverse"`, `/correct"`)
	for _, path := range []string{"/reverse", "/correct"} {
		resp := clerk.postForm(fmt.Sprintf("/payments/%d%s", payID, path), url.Values{"reason": {"x"}})
		requireStatus(t, resp, http.StatusForbidden)
		_ = responseBody(t, resp)
	}

	// The reverser approved it after all: their own approval bars them.
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET manager_id=?, approved_by=? WHERE id=?`, revUser.ID, revUser.ID, reqID); err != nil {
		t.Fatal(err)
	}
	page = rev.get(fmt.Sprintf("/payments/%d", payID))
	mustNotContain(t, "approver's payment page", page, `/reverse"`)
	resp := rev.postForm(fmt.Sprintf("/payments/%d/reverse", payID), url.Values{"reason": {"mine"}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusForbidden)
	mustContain(t, "approver refused", body, "You approved this request, so someone else must reverse or correct its payment.")
	if got := requestStatusApp(t, s, reqID); got != "completed" {
		t.Fatalf("status = %q, want completed", got)
	}
	if st, err := s.st.Payment(s.ctx, payID); err != nil || st.VoidedAt != nil {
		t.Fatalf("the payment after a refused reversal = %+v, %v; want it live", st, err)
	}
}
