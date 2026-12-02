package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/notify"
)

// Final walk 2, screens group: N1, N4, N5 and N6. Each test acts on one
// screen and checks others.

// w2screensPaymentID is the live payment on request id.
func w2screensPaymentID(t *testing.T, s *appTestServer, id int64) int64 {
	t.Helper()
	var pid int64
	if err := s.st.DB().QueryRow(`SELECT id FROM payments WHERE request_id=? AND voided_at IS NULL`, id).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	return pid
}

// w2screensOnHold reads request id's on_hold flag.
func w2screensOnHold(t *testing.T, s *appTestServer, id int64) bool {
	t.Helper()
	var held bool
	if err := s.st.DB().QueryRow(`SELECT on_hold FROM payment_requests WHERE id=?`, id).Scan(&held); err != nil {
		t.Fatal(err)
	}
	return held
}

// N1: a part-paid verbal pay-out back in Accounts review (an installment),
// which the Accounts Manager checked, then disputed by its giver. Every
// reader's waiting line names an administrator; the AM is offered no hold
// and a posted one is refused with a sentence; the AM's payment page says
// someone else reverses it, the admin's says they can; the admin's Home
// lists it as the AM's review page does. Reversing it empties both.
func TestW2screensDisputedPayOutWaitsOnAnAdministrator(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 901, true)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='accounts_review', processing_by=NULL, processing_at=NULL, verbal_checked_by=? WHERE id=?`, f.am.ID, id); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/requests/%d", id)
	num := requestNumber(901)
	s.login(walkBApproverEmail, walkBApproverPassword)
	requireStatus(t, s.postForm(path+"/dispute-verbal", url.Values{"note": {"I never approved this."}}), http.StatusSeeOther)
	pay := fmt.Sprintf("/payments/%d", w2screensPaymentID(t, s, id))
	const waiting = "Waiting on an administrator to reverse its payments"

	// The Accounts Manager: the line, no hold, and the payment page.
	s.login(f.am.Email, amPassword)
	page := s.get(path)
	mustContain(t, "AM's request page", page, waiting)
	mustNotContain(t, "AM's request page", page, "Waiting on the Accounts Manager", `data-open="hold-sheet"`)
	resp := s.postForm(path+"/hold", url.Values{"reason": {"Which site is this for?"}})
	body := responseBody(t, resp)
	mustContain(t, "refused hold", strings.ToLower(body), "so it cannot be put on hold. an administrator reverses its payments")
	if w2screensOnHold(t, s, id) {
		t.Fatal("a refused hold put the request on hold")
	}
	payPage := s.get(pay)
	mustContain(t, "AM's payment page", payPage, waiting,
		"another Admin or Accounts Manager reverses it", "You recorded, reserved or checked a payment on this request, so someone else must reverse or correct it.")
	mustNotContain(t, "AM's payment page", payPage, `id="payment-fix"`, "They can also correct")
	review := s.get("/accounts-review")
	mustContain(t, "AM's review list", between(t, review, `id="review-disputed"`, "</section>"), num, "1 · not counted above")
	// The requester reads the same line.
	s.login(f.requester.Email, walkBRequesterPass)
	mustContain(t, "requester's request page", s.get(path), waiting)

	// The administrator: Home lists it, the payment page offers the reversal.
	s.loginAdmin()
	home := s.get("/")
	area := between(t, home, "Waiting on an administrator to reverse a payment</h2>", "</section>")
	mustContain(t, "admin's Home", area, `<span class="n">1</span>`, num, waiting, `href="/accounts-review#review-disputed"`)
	adminPay := s.get(pay)
	mustContain(t, "admin's payment page", adminPay, "you can reverse it below", `id="payment-fix"`)

	// Undo: the admin reverses it. It goes back to the approver, and neither
	// Home nor the review page lists it.
	requireStatus(t, s.postForm(pay+"/reverse", url.Values{"reason": {"Paid without approval"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, id); got != "pending" {
		t.Fatalf("status after the reversal = %q, want pending", got)
	}
	mustNotContain(t, "admin's Home after the reversal", s.get("/"), "Waiting on an administrator to reverse a payment")
	mustNotContain(t, "admin's request page after the reversal", s.get(path), waiting)
	s.login(f.am.Email, amPassword)
	mustNotContain(t, "AM's review list after the reversal", s.get("/accounts-review"), `id="review-disputed"`)
}

// N4: an approved request on hold, asked to be cancelled. The requester's
// cancel page and the approver's decision page and decline sheet say it goes
// back on hold; the decline does that, the notice agrees, and the request
// page waits on the requester again.
func TestW2screensDeclineSheetOfAHeldRequestSaysOnHold(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	walkASetReview(t, s, false)
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(902), "status": "approved", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(500000),
		"purpose": "Cable trays", "short_title": "Cable trays", "vendor_id": f.vendorID, "vendor_payee": "",
		"invoice_no": "INV-902", "requester_id": f.requester.ID, "manager_id": f.approverID,
		"approved_amount": int64(500000), "approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	if err := s.st.HoldRequest(s.ctx, f.acc, id, "Which site is this for?"); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/requests/%d", id)

	s.login(f.requester.Email, walkBRequesterPass)
	cancel := s.get(path + "/cancel")
	mustContain(t, "requester's cancel page", cancel, "If they decline, it returns to <b>On hold</b>, waiting on you to answer Accounts' question before it can be paid.")
	mustNotContain(t, "requester's cancel page", cancel, "Approved — awaiting payment")
	if err := s.st.RequestCancellation(s.ctx, f.requester, id, "No longer needed"); err != nil {
		t.Fatal(err)
	}

	s.login(walkBApproverEmail, walkBApproverPassword)
	page := s.get(path + "/cancellation")
	mustContain(t, "decline sheet", between(t, page, `id="decline-sheet"`, "</form>"),
		"The request returns to <b>On hold</b>, waiting on Sneha Pillai to answer Accounts' question before it can be paid.")
	mustContain(t, "decision page note", page, "Declining returns it to <b>On hold</b>, waiting on Sneha Pillai")
	mustNotContain(t, "decision page", page, "Approved — awaiting payment")
	foot := between(t, page, `id="decline-sheet"`, "</form>")
	mustContain(t, "decline button", foot, `type="submit">Decline (stays on hold)</button>`)
	mustNotContain(t, "decline button", foot, "Decline and unfreeze")
	requireStatus(t, s.postForm(path+"/cancellation", url.Values{"decision": {"decline"}, "note": {"Still needed"},
		"revision": {requestRevisionFromPage(t, page)}}), http.StatusSeeOther)

	// It did what the sheet said: approved and on hold again.
	if got := requestStatusApp(t, s, id); got != "approved" || !w2screensOnHold(t, s, id) {
		t.Fatalf("after the decline: status %q, on hold %v", got, w2screensOnHold(t, s, id))
	}
	var body string
	if err := s.st.DB().QueryRow(`SELECT body FROM notifications WHERE user_id=? AND request_id=? AND event=?`,
		f.requester.ID, id, notify.EventCancellationDeclined).Scan(&body); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "decline notice", body, "back on hold")
	s.loginAdmin()
	mustContain(t, "admin's request page", s.get(path), "Waiting on Sneha Pillai to clarify")

	// A request that was not held is unfrozen, and its button says so.
	plain := s.insertRequest(t, map[string]any{
		"number": requestNumber(904), "status": "approved", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(300000),
		"purpose": "Conduit", "short_title": "Conduit", "vendor_id": f.vendorID, "vendor_payee": "",
		"invoice_no": "INV-904", "requester_id": f.requester.ID, "manager_id": f.approverID,
		"approved_amount": int64(300000), "approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	if err := s.st.RequestCancellation(s.ctx, f.requester, plain, "Ordered twice"); err != nil {
		t.Fatal(err)
	}
	s.login(walkBApproverEmail, walkBApproverPassword)
	foot = between(t, s.get(fmt.Sprintf("/requests/%d/cancellation", plain)), `id="decline-sheet"`, "</form>")
	mustContain(t, "plain decline sheet", foot, "Approved — awaiting payment", `type="submit">Decline and unfreeze</button>`)
	mustNotContain(t, "plain decline sheet", foot, "stays on hold")
}

// N1 with Accounts review off: a disputed pay-out with money out sits in
// approved. Its waiting line names an administrator, the admin's Home and
// the AM's Accounts review page both list it from the one list, and the
// reversal empties both.
func TestW2screensDisputedPayOutListedWithReviewOff(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	walkASetReview(t, s, false)
	id := verbalGiverPayOut(t, f, 905, true)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='approved', processing_by=NULL, processing_at=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/requests/%d", id)
	num := requestNumber(905)
	s.login(walkBApproverEmail, walkBApproverPassword)
	requireStatus(t, s.postForm(path+"/dispute-verbal", url.Values{"note": {"Not me."}}), http.StatusSeeOther)
	const waiting = "Waiting on an administrator to reverse its payments"

	s.loginAdmin()
	area := between(t, s.get("/"), "Waiting on an administrator to reverse a payment</h2>", "</section>")
	mustContain(t, "admin's Home, review off", area, `<span class="n">1</span>`, num, waiting)
	s.login(f.am.Email, amPassword)
	review := s.get("/accounts-review")
	card := between(t, review, `id="review-disputed"`, "</section>")
	mustContain(t, "AM's review page, review off", card, num, "1 · not counted above", "whether Accounts review is on or off", "Approved")
	mustContain(t, "AM's request page", s.get(path), waiting)

	s.loginAdmin()
	pay := fmt.Sprintf("/payments/%d", w2screensPaymentID(t, s, id))
	requireStatus(t, s.postForm(pay+"/reverse", url.Values{"reason": {"Disputed"}}), http.StatusSeeOther)
	mustNotContain(t, "admin's Home after the reversal", s.get("/"), "Waiting on an administrator to reverse a payment")
	s.login(f.am.Email, amPassword)
	mustNotContain(t, "AM's review page after the reversal", s.get("/accounts-review"), `id="review-disputed"`)
}

// N5: with Accounts review on, the release page's option for work the
// Accounts Manager assigned says it goes back to Accounts review, as its
// banner does; releasing does that, and the AM's review list has it again.
func TestW2screensReleaseOptionFollowsTheOutcome(t *testing.T) {
	f := walkBAssigned(t)
	s := f.s
	s.login(f.acc.Email, accPassword)
	form := s.get(f.path("reservation"))
	option := between(t, form, `value="release"`, "</label>")
	mustContain(t, "release option", option, "Back to Accounts review, where the Accounts Manager assigns it again.")
	mustNotContain(t, "release option", option, "Back to Approved")
	mustContain(t, "release banner", form, "Releasing sends the request back to Accounts review")
	requireStatus(t, s.postForm(f.path("release"), url.Values{"reason": {"On leave"}, "confirm": {"on"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("status after release = %q", got)
	}
	s.login(f.am.Email, amPassword)
	mustContain(t, "AM's review list", s.get("/accounts-review"), fmt.Sprintf(`href="/requests/%d/accounts-review"`, f.id))
}

// N6: review off. A verbal pay-out reversed by the administrator goes back
// to the verbal tab. The administrator's row and confirm window show the
// store's refusal in place of the button, and a post is still refused;
// another accountant is offered it.
func TestW2screensReverserIsNotOfferedPayOnVerbal(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	walkASetReview(t, s, false)
	id := verbalGiverPayOut(t, f, 903, true)
	s.loginAdmin()
	pay := fmt.Sprintf("/payments/%d", w2screensPaymentID(t, s, id))
	requireStatus(t, s.postForm(pay+"/reverse", url.Values{"reason": {"Wrong amount"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, id); got != "pending" {
		t.Fatalf("status after the reversal = %q", got)
	}
	const refusal = "You reversed a payment on this request, so someone else must pay it again."
	payVerbal := fmt.Sprintf(`href="/requests/%d/pay-verbal"`, id)
	tab := s.get("/accounts-queue?tab=verbal")
	row := between(t, tab, requestNumber(903), "</div>\n  </div>")
	mustContain(t, "admin's verbal tab", row, refusal)
	mustNotContain(t, "admin's verbal tab", row, payVerbal)
	path := fmt.Sprintf("/requests/%d/pay-verbal", id)
	window := s.get(path)
	mustContain(t, "admin's confirm window", window, `id="pay-verbal-refused"`, refusal)
	mustNotContain(t, "admin's confirm window", window, `type="submit">Pay on verbal approval`, `name="checked"`)
	resp := s.postForm(path, url.Values{"checked": {"on"}, "revision": {requestRevisionFromPage(t, window)}})
	requireStatus(t, resp, http.StatusForbidden)
	mustContain(t, "refused post", responseBody(t, resp), refusal)
	if got := requestStatusApp(t, s, id); got != "pending" {
		t.Fatalf("status after a refused pay-out = %q", got)
	}

	// Lakshmi, who did not reverse it, is offered it.
	s.login(f.acc.Email, accPassword)
	mustContain(t, "Accounts' verbal tab", s.get("/accounts-queue?tab=verbal"), payVerbal)
	mustContain(t, "Accounts' confirm window", s.get(path), `type="submit">Pay on verbal approval`)
}
