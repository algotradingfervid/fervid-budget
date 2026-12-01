package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// Round 5, task SOD5: separation of duties on the screens (ruling R5-1).

func sod5Review(t *testing.T, s *appTestServer, on bool) {
	t.Helper()
	if err := s.st.SetAccountsReviewEnabled(s.ctx, s.admin(), on); err != nil {
		t.Fatal(err)
	}
}

// ACC-01: the Accounts Manager who raised a request is not offered "Release
// hold" on it, and a posted unhold or reassign is refused on the request's
// page with a sentence. Another accountant is offered the button.
func TestSOD5RaiserIsNotOfferedTheHoldOrTheReservation(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("SOD5")
	am := s.seedRoleUser("am@example.test", "Anita AccMgr", "AnitaPass12345", "Accounts Manager")
	acc := s.seedRoleUser("acc@example.test", "Arun Accounts", "ArunPass12345", "Accounts")
	clerk := s.seedRoleUser("clerk@example.test", "Cleo Accounts", "CleoPass12345", "Accounts")
	held := s.seedApprovedRequest(1, am.ID, admin.ID, headID, 2500000)
	if err := s.st.HoldRequest(s.ctx, acc, held, "Send the GST invoice before we pay"); err != nil {
		t.Fatal(err)
	}
	reserved := s.seedApprovedRequest(2, am.ID, admin.ID, headID, 2500000)
	if err := s.st.ReserveRequest(s.ctx, acc, reserved); err != nil {
		t.Fatal(err)
	}

	s.login("am@example.test", "AnitaPass12345")
	page := s.get(fmt.Sprintf("/requests/%d", held))
	if strings.Contains(page, fmt.Sprintf(`action="/requests/%d/unhold"`, held)) {
		t.Fatal("the requester is offered Release hold on their own request")
	}
	resp := s.postForm(fmt.Sprintf("/requests/%d/unhold", held), url.Values{})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "You raised or approved this request, so someone else in Accounts must") ||
		!strings.Contains(body, "<h1") {
		t.Fatalf("the requester's unhold = %d; body lacks the sentence on the request page", resp.StatusCode)
	}
	if r, _ := s.st.Request(s.ctx, held); !r.OnHold {
		t.Fatal("a refused unhold lifted the hold")
	}
	if got := s.get(fmt.Sprintf("/requests/%d/reservation", reserved)); strings.Contains(got, `name="to_user_id"`) {
		t.Fatal("the requester is offered the reassign picker")
	}
	resp = s.postForm(fmt.Sprintf("/requests/%d/reassign", reserved), url.Values{"to_user_id": {strconvFormat(clerk.ID)},
		"confirm": {"on"}, "reason": {"Cleo will pay this one today"}})
	body = responseBody(t, resp)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "You raised or approved this request, so someone else must choose who pays it.") {
		t.Fatalf("the requester's reassign = %d; body lacks the sentence", resp.StatusCode)
	}
	if r, _ := s.st.Request(s.ctx, reserved); r.ProcessingBy == nil || *r.ProcessingBy != acc.ID {
		t.Fatalf("a refused reassign moved the reservation to %v", r.ProcessingBy)
	}

	// Positive control: another accountant releases the hold.
	s.login("clerk@example.test", "CleoPass12345")
	if !strings.Contains(s.get(fmt.Sprintf("/requests/%d", held)), fmt.Sprintf(`action="/requests/%d/unhold"`, held)) {
		t.Fatal("a colleague is not offered Release hold")
	}
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/unhold", held), url.Values{}), http.StatusSeeOther)
}

// DAT-01: the payment form offers "Paid earlier on verbal approval" only to
// whoever may pay on a verbal approval now: not a plain accountant while
// Accounts review is on.
func TestSOD5PaymentFormOffersPaidEarlierUnderTheVerbalRule(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("SOD5")
	raiser := s.seedRequester("rita@example.test", "Rita Requester", "RitaPass12345")
	acc := s.seedRoleUser("acc@example.test", "Arun Accounts", "ArunPass12345", "Accounts")
	urgent := func(seq int) int64 {
		id := s.seedApprovedRequest(seq, raiser.ID, admin.ID, headID, 2500000)
		if _, err := s.st.DB().Exec(`UPDATE payment_requests SET urgent=1, urgency_reason='Generator down' WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
		if err := s.st.ReserveRequest(s.ctx, acc, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	off := urgent(1)
	on := urgent(2)
	s.seedRoleUser("am@example.test", "Anita AccMgr", "AnitaPass12345", "Accounts Manager") // review needs one
	s.login("acc@example.test", "ArunPass12345")
	if !strings.Contains(s.get(fmt.Sprintf("/payments/new?request=%d", off)), `name="verbal_paid_earlier"`) {
		t.Fatal("with review off the accountant is not offered Paid earlier on verbal approval")
	}
	sod5Review(t, s, true)
	if strings.Contains(s.get(fmt.Sprintf("/payments/new?request=%d", on)), `name="verbal_paid_earlier"`) {
		t.Fatal("with review on a plain accountant is offered Paid earlier on verbal approval")
	}
	// A crafted post is refused, and the money is not labelled as a verbal pay-out.
	today := time.Now().Format("2006-01-02")
	resp := s.postPayment(url.Values{"request_id": {strconvFormat(on)}, "head_id": {strconvFormat(headID)}, "paid_on": {today},
		"amount": {"25000.00"}, "settlement": {"settled"}, "reference_no": {"UTR-B4"},
		"verbal_paid_earlier": {"on"}, "verbal_how": {"phone"}, "verbal_on": {today}})
	body := responseBody(t, resp)
	if resp.StatusCode == http.StatusSeeOther || !strings.Contains(body, "only an Accounts Manager may pay on a verbal approval") {
		t.Fatalf("crafted B4 post = %d; want the verbal-pay refusal", resp.StatusCode)
	}
	if r, _ := s.st.Request(s.ctx, on); r.PaidOnVerbal || r.Status != "processing" {
		t.Fatalf("after a refused B4 post: paid_on_verbal=%v status=%s", r.PaidOnVerbal, r.Status)
	}
}

// DAT-03: the request page names who wrote the balance off, and the Accounts
// review list names who approved, not the current approver.
func TestSOD5ScreensNameWhoDecided(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("SOD5")
	raiser := s.seedRequester("rita@example.test", "Rita Requester", "RitaPass12345")
	payer := s.seedRoleUser("acc@example.test", "Arun Accounts", "ArunPass12345", "Accounts")
	closer := s.seedRoleUser("asha@example.test", "Asha Accounts", "AshaPass12345", "Accounts")
	id := s.seedApprovedRequest(1, raiser.ID, admin.ID, headID, 10000000)
	if err := s.st.ReserveRequest(s.ctx, payer, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.RecordPaymentForRequest(s.ctx, payer, id, store.PaymentInput{PaidOn: time.Now().Format("2006-01-02"), Amount: 4000000,
		PaymentMode: "neft", ReferenceNo: "UTR-I"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.st.CloseBalance(s.ctx, closer, id, "vendor cancelled the rest of the order"); err != nil {
		t.Fatal(err)
	}
	s.login("rita@example.test", "RitaPass12345")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	// A closed balance says so, not "shortfall accepted" (V-pay-19).
	if !strings.Contains(page, "Balance written off · balance closed by Asha Accounts") ||
		strings.Contains(page, "closed by "+admin.Name) {
		t.Fatal("the request page does not credit the person who closed the balance")
	}

	// The review list after the approval moved to someone else.
	s.seedRoleUser("am@example.test", "Anita AccMgr", "AnitaPass12345", "Accounts Manager")
	sod5Review(t, s, true)
	kavita := seedSecondApprover(t, s)
	rev := s.insertRequest(t, map[string]any{
		"number": requestNumber(2), "status": "accounts_review", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, headID), "head_id": headID, "amount": int64(2500000),
		"purpose": "Office rent", "short_title": "Office rent", "vendor_payee": "Acme Landlord",
		"requester_id": raiser.ID, "manager_id": kavita,
		"approved_amount": int64(2500000), "approved_by": admin.ID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	s.login("am@example.test", "AnitaPass12345")
	for _, path := range []string{"/accounts-review", fmt.Sprintf("/requests/%d/accounts-review", rev)} {
		got := s.get(path)
		if !strings.Contains(strings.ToLower(got), "approved by "+strings.ToLower(admin.Name)) || strings.Contains(got, "pproved by Kavita Rao") {
			t.Fatalf("%s does not name who approved (%s)", path, admin.Name)
		}
	}
}

// R5-1: an Accounts reader who raised or approved a held request is told a
// colleague must lift it; everyone else keeps "Only Accounts can take this
// off hold." (positive control: the plain requester).
func TestSOD5HoldNoteTellsTheAccountsRaiserWhy(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("SOD5")
	s.seedRoleUser("am@example.test", "Anita AccMgr", "AnitaPass12345", "Accounts Manager")
	am, err := s.st.UserByEmail(s.ctx, "am@example.test")
	if err != nil {
		t.Fatal(err)
	}
	rita := s.seedRequester("rita@example.test", "Rita Requester", "RitaPass12345")
	acc := s.seedRoleUser("acc@example.test", "Arun Accounts", "ArunPass12345", "Accounts")
	own := s.seedApprovedRequest(1, am.ID, admin.ID, headID, 2500000)
	other := s.seedApprovedRequest(2, rita.ID, admin.ID, headID, 2500000)
	for _, id := range []int64{own, other} {
		if err := s.st.HoldRequest(s.ctx, acc, id, "Send the GST invoice"); err != nil {
			t.Fatal(err)
		}
	}
	const why = "Another Accounts colleague must take this off hold, because you raised or approved it."
	const plain = "Only Accounts can take this off hold."
	s.login("am@example.test", "AnitaPass12345")
	page := s.get(fmt.Sprintf("/requests/%d", own))
	if !strings.Contains(page, why) || strings.Contains(page, plain) {
		t.Fatal("the Accounts Manager who raised it is not told a colleague must lift the hold")
	}
	s.login("rita@example.test", "RitaPass12345")
	page = s.get(fmt.Sprintf("/requests/%d", other))
	if !strings.Contains(page, plain) || strings.Contains(page, why) {
		t.Fatal("the requester no longer reads Only Accounts can take this off hold.")
	}
}

// Review MAJOR 1 and MINOR 2: an administrator who raised a request may not
// release Accounts' reservation on it or put it on hold. A crafted POST is
// answered on the request's page with the sentence (403), not on the error
// page. Positive controls: the holder releases their own reservation, and a
// colleague holds the request.
func TestSOD5RaiserReleaseAndHoldAreRefusedOnTheRequestPage(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("SOD5")
	acc := s.seedRoleUser("acc@example.test", "Arun Accounts", "ArunPass12345", "Accounts")
	approver := s.accountsR3Approver()
	reserved := s.seedApprovedRequest(1, admin.ID, approver, headID, 2500000)
	open := s.seedApprovedRequest(2, admin.ID, approver, headID, 2500000)
	if err := s.st.ReserveRequest(s.ctx, acc, reserved); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	onPage := func(resp *http.Response, sentence string) {
		t.Helper()
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, sentence) || !strings.Contains(body, "rh-no") {
			t.Fatalf("status %d; want 403 with %q on the request page", resp.StatusCode, sentence)
		}
	}
	onPage(s.postForm(fmt.Sprintf("/requests/%d/release", reserved), url.Values{"reason": {"Back to the pool"}, "confirm": {"on"}}),
		"You raised or approved this request, so someone else must release its reservation.")
	if r, _ := s.st.Request(s.ctx, reserved); r.Status != "processing" || r.ProcessingBy == nil || *r.ProcessingBy != acc.ID {
		t.Fatalf("a refused release moved the reservation: %s %v", r.Status, r.ProcessingBy)
	}
	onPage(s.postForm(fmt.Sprintf("/requests/%d/hold", open), url.Values{"reason": {"Pause it"}}),
		"You raised or approved this request, so someone else in Accounts must put it on hold or lift its hold.")
	if r, _ := s.st.Request(s.ctx, open); r.OnHold {
		t.Fatal("a refused hold put the request on hold")
	}

	s.login("acc@example.test", "ArunPass12345")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/hold", open), url.Values{"reason": {"Which PO?"}}), http.StatusSeeOther)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/release", reserved), url.Values{"reason": {"Wrong bank details"}, "confirm": {"on"}}), http.StatusSeeOther)
}

// Re-review MINOR 1: the queue's Processing tab offers Reassign only on
// requests the reader neither raised nor approved. Positive control: the
// administrator still sees it on a colleague's request.
func TestSOD5QueueHidesReassignFromTheRaiser(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("SOD5")
	acc := s.seedRoleUser("acc@example.test", "Arun Accounts", "ArunPass12345", "Accounts")
	mine := s.seedApprovedRequest(1, admin.ID, s.accountsR3Approver(), headID, 2500000)
	theirs := s.seedApprovedRequest(2, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 2500000)
	for _, id := range []int64{mine, theirs} {
		if err := s.st.ReserveRequest(s.ctx, acc, id); err != nil {
			t.Fatal(err)
		}
	}
	s.loginAdmin()
	page := s.get("/accounts-queue?tab=processing")
	link := func(id int64) string { return fmt.Sprintf(`href="/requests/%d/reservation">Reassign</a>`, id) }
	if strings.Contains(page, link(mine)) {
		t.Fatal("the queue offers Reassign on a request the reader raised")
	}
	if !strings.Contains(page, link(theirs)) {
		t.Fatal("the queue no longer offers Reassign on a colleague's request")
	}
}
