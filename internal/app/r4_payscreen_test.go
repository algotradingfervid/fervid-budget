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

// Round 4, task PAYSCREEN, through the real HTTP app.

// payscreenRecentPaid is the "Recently paid by you" table on the payment
// picker.
func payscreenRecentPaid(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, "Recently paid by you")
	if start < 0 {
		t.Fatalf("no Recently paid by you section:\n%s", body)
	}
	section := body[start:]
	if end := strings.Index(section, "</table>"); end >= 0 {
		section = section[:end]
	}
	return section
}

// payscreenPay reserves request id as the signed-in user and records amount
// against it with the settlement given.
func payscreenPay(t *testing.T, s *appTestServer, id, headID int64, amount, settlement, reason, ref string) {
	t.Helper()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", id), url.Values{}), http.StatusSeeOther)
	requireStatus(t, s.postPayment(url.Values{"request_id": {strconvFormat(id)}, "head_id": {strconvFormat(headID)},
		"paid_on": {"2026-07-23"}, "amount": {amount}, "settlement": {settlement}, "partial_reason": {reason},
		"payment_mode": {"neft"}, "reference_no": {ref}}), http.StatusSeeOther)
}

// USR-01: "Recently paid by you" shows the request's real status: an
// installment leaves it approved with a balance owed, and a reversed payment
// says so. A fully settled request still reads Completed.
func TestPayscreenRecentPaidShowsTheRealStatus(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Recent")
	installment := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 100000)
	settled := s.seedApprovedRequest(2, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 100000)
	voided := s.seedApprovedRequest(3, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 100000)
	s.accountsR3LoginPayer()
	payscreenPay(t, s, installment, headID, "600.00", "installment", "", "UTR-PS-1")
	payscreenPay(t, s, settled, headID, "1000.00", "settled", "", "UTR-PS-2")
	payscreenPay(t, s, voided, headID, "1000.00", "settled", "", "UTR-PS-3")
	if _, err := s.st.DB().Exec(`UPDATE payments SET voided_at=CURRENT_TIMESTAMP WHERE request_id=?`, voided); err != nil {
		t.Fatal(err)
	}

	recent := payscreenRecentPaid(t, s.get("/payments/new"))
	rows := strings.Split(recent, "<tr>")
	row := func(number string) string {
		for _, r := range rows {
			if strings.Contains(r, number) {
				return r
			}
		}
		t.Fatalf("no row for %s in:\n%s", number, recent)
		return ""
	}
	inst := row(requestNumber(1))
	if strings.Contains(inst, "Completed") {
		t.Errorf("an installment that left ₹400 owed reads Completed:\n%s", inst)
	}
	mustContain(t, "installment row", inst, "Approved — awaiting payment", "₹400.00 still to pay")
	// Leak fix b-L08: a reversed payment reads "Reversed", the word every
	// other screen uses for it.
	mustContain(t, "reversed row", row(requestNumber(3)), `<span class="pill bad">Reversed</span>`)
	if strings.Contains(recent, "Payment voided") {
		t.Errorf("Recently paid by you still says \"Payment voided\":\n%s", recent)
	}
	// Control: a fully settled request still reads Completed.
	mustContain(t, "settled row", row(requestNumber(2)), `class="pill completed"`, "Completed")
}

// payscreenPartial plants a request in partial review: approved by the
// admin, part-paid by a colleague. The admin is signed in afterwards.
func payscreenPartial(t *testing.T, s *appTestServer, seq int) int64 {
	t.Helper()
	admin, headID := s.seedHead(fmt.Sprintf("Partial%d", seq))
	id := s.seedApprovedRequest(seq, s.accountsR3Raiser(), admin.ID, headID, 9500000)
	s.accountsR3LoginPayer()
	s.seedPartialReview(id, headID, "Vendor delivered 700 of the 1,000 copies.")
	s.loginAdmin()
	return id
}

// USR-02: a refused partial-review decision draws the partial-review screen
// again, in the app shell, with the sheet or form open, what was typed kept
// and the refusal as a sentence. Nothing changes.
func TestPayscreenPartialReviewRefusalsRedrawTheScreen(t *testing.T) {
	s := newAppTestServer(t)
	id := payscreenPartial(t, s, 1)
	long := "KEPTTEXT " + strings.Repeat("x", store.MaxReasonRunes)

	cases := []struct {
		name, path string
		form       url.Values
		sheet      string // the sheet drawn open, or "" for the inline form
		want       string
	}{
		{"blank concern", "raise-concern", url.Values{"comment": {"   "}}, "concern-sheet", "A concern comment is required"},
		{"long concern", "raise-concern", url.Values{"comment": {long}}, "concern-sheet", "Keep the concern within 2000 characters"},
		{"blank keep payable", "accept-partial", url.Values{"decision": {"continue"}, "note": {"  "}}, "", "Explain when the remaining balance should be paid"},
		{"long keep payable", "accept-partial", url.Values{"decision": {"continue"}, "note": {long}}, "", "Keep the note within 2000 characters"},
		{"long accept note", "accept-partial", url.Values{"note": {long}}, "close-sheet", "Keep the note within 2000 characters"},
	}
	for _, c := range cases {
		resp := s.postForm(fmt.Sprintf("/requests/%d/%s", id, c.path), c.form)
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400:\n%s", c.name, resp.StatusCode, body)
		}
		mustContain(t, c.name, body, `class="req-head"`, "History and conversation", c.want)
		if c.sheet != "" && !strings.Contains(body, `id="`+c.sheet+`" data-open-on-load`) {
			t.Errorf("%s: the %s is not drawn open:\n%s", c.name, c.sheet, body)
		}
		if strings.HasPrefix(c.form.Get("comment")+c.form.Get("note"), "KEPTTEXT") && !strings.Contains(body, "KEPTTEXT") {
			t.Errorf("%s: what was typed was lost", c.name)
		}
		if got := requestStatusApp(t, s, id); got != "partial_review" {
			t.Fatalf("%s: status = %q, want partial_review", c.name, got)
		}
	}

	// Positive control: the same decisions with proper text go through.
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/raise-concern", id), url.Values{"comment": {"Why was the balance withheld?"}}), http.StatusSeeOther)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/accept-partial", id), url.Values{"decision": {"continue"}, "note": {"Pay the rest next week"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, id); got != "approved" {
		t.Fatalf("status after keep payable = %q, want approved", got)
	}
}

// USR-06 and USR-07: settlement refusals are sentences, and the sheet offers
// only choices the server allows: no shortfall review and no installment line
// when the payment clears the balance.
func TestPayscreenSettlementSheetFollowsTheServer(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Sheet")
	id := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 500050)
	s.accountsR3LoginPayer()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", id), url.Values{}), http.StatusSeeOther)
	form := url.Values{"amount": {"5000.50"}, "paid_on": {"2026-07-25"}, "payment_mode": {"neft"}, "reference_no": {"UTR-PS-9"}}

	match := responseBody(t, s.postForm(fmt.Sprintf("/requests/%d/settlement-preview", id), form))
	mustContain(t, "matching sheet", match, `value="settled"`, "Confirm to close the request")
	for _, absent := range []string{`value="partial"`, "Ask manager to accept a shortfall", `value="installment"`, "Choose an installment"} {
		if strings.Contains(match, absent) {
			t.Errorf("a payment that clears the balance still offers %q", absent)
		}
	}

	refused := cloneForm(form)
	refused.Set("request_id", strconvFormat(id))
	refused.Set("head_id", strconvFormat(headID))
	refused.Set("settlement", "partial")
	refused.Set("partial_reason", "Retention")
	resp := s.postPayment(refused)
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	// The sheet's own banner, not only the shell's (which already used sentence).
	mustContain(t, "refused settlement", body, "<b>This payment clears the remaining balance; choose fully settled instead of shortfall review.</b>")

	// Control: a short payment still offers all three choices.
	short := cloneForm(form)
	short.Set("amount", "3000.00")
	shortSheet := responseBody(t, s.postForm(fmt.Sprintf("/requests/%d/settlement-preview", id), short))
	mustContain(t, "short sheet", shortSheet, `value="installment"`, `value="settled"`, `value="partial"`,
		"Choose an installment to keep the remaining approved balance payable", `maxlength="2000"`)
}

// USR-10: when the approver keeps a partial balance payable, the requester
// and Accounts are told it is payable again. The approver, who decided, is
// not.
func TestPayscreenKeepPayableTellsRequesterAndAccounts(t *testing.T) {
	s := newAppTestServer(t)
	id := payscreenPartial(t, s, 1)
	payer, err := s.st.UserByEmail(s.ctx, accountsR3PayerEmail)
	if err != nil {
		t.Fatal(err)
	}
	raiser := s.accountsR3Raiser()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/accept-partial", id), url.Values{"decision": {"continue"}, "note": {"Pay the rest next week"}}), http.StatusSeeOther)
	for who, uid := range map[string]int64{"requester": raiser, "accountant": payer.ID} {
		if n := noticeCount(t, s, uid, notify.EventBalancePayable, id); n != 1 {
			t.Errorf("the %s's balance-payable notices = %d, want 1", who, n)
		}
	}
	if n := noticeCount(t, s, s.admin().ID, notify.EventBalancePayable, id); n != 0 {
		t.Errorf("the approver who decided was told (%d rows)", n)
	}
	rows, err := s.st.ListNotifications(s.ctx, store.NotificationFilter{UserID: raiser, Scope: "all"})
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for _, n := range rows {
		if n.Event == notify.EventBalancePayable {
			text = n.Title + "\n" + n.Body
		}
	}
	mustContain(t, "balance-payable notice", text, requestNumber(1), "₹60,000.00", "₹95,000.00", "still payable")
}

// USR-10 with Accounts review on: the balance goes back to the Accounts
// Managers (accounts_review_needed), so the Accounts colleagues are not told
// it is theirs to pay; the requester still is.
func TestPayscreenKeepPayableUnderReviewSkipsTheAccountsGroup(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='partial_review' WHERE id=?`, f.id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id,settlement)
		VALUES(?,date('now'),4000000,'Sundaram Electricals Pvt Ltd','neft','UTR-PS-R',?,?,'partial')`, f.headID, f.acc.ID, f.id); err != nil {
		t.Fatal(err)
	}
	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/accept-partial", f.id), url.Values{"decision": {"continue"}, "note": {"Pay the rest next week"}}), http.StatusSeeOther)
	if n := noticeCount(t, s, f.requester.ID, notify.EventBalancePayable, f.id); n != 1 {
		t.Errorf("requester's balance-payable notices = %d, want 1", n)
	}
	if n := noticeCount(t, s, f.acc.ID, notify.EventBalancePayable, f.id); n != 0 {
		t.Errorf("an Accounts colleague was told of a balance still in review (%d rows)", n)
	}
	if n := noticeCount(t, s, f.am.ID, notify.EventAccountsReviewNeeded, f.id); n != 1 {
		t.Errorf("Accounts Manager's review notices = %d, want 1", n)
	}
}

// QUA-05 (ruling R4-9): the payment picker lists the request the reader can
// take ahead of older ones a colleague holds, and says how many more match.
func TestPayscreenPickerShowsTakeableFirstAndHowManyMore(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Picker")
	holder := s.seedColleague("acct2@example.test", "Second Accountant", "SecondPass123")
	for i := 1; i <= 25; i++ {
		id := s.seedApprovedRequest(i, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 100000)
		if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP, approved_at='2026-11-01 09:00:00' WHERE id=?`, holder.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	free := s.seedApprovedRequest(26, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 100000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET approved_at='2026-11-20 09:00:00' WHERE id=?`, free); err != nil {
		t.Fatal(err)
	}
	s.accountsR3LoginPayer()
	body := s.get("/payments/new")
	mustContain(t, "picker", body, fmt.Sprintf(`action="/requests/%d/record-payment"`, free), "<b>6 more</b>", "Search to narrow the list.")
	// Control: a search that fits on one page says nothing about more.
	narrow := s.get("/payments/new?q=" + requestNumber(26))
	mustContain(t, "narrow search", narrow, fmt.Sprintf(`action="/requests/%d/record-payment"`, free))
	mustNotContain(t, "narrow search", narrow, "Search to narrow the list.")
}

// DAT-03 on the partial-review screen: after the approval is reassigned, the
// concern banner still names who raised the concern, not the new approver.
func TestPayscreenConcernBannerNamesWhoRaisedIt(t *testing.T) {
	s := newAppTestServer(t)
	id := payscreenPartial(t, s, 1)
	admin := s.admin()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/raise-concern", id), url.Values{"comment": {"Why was the balance withheld?"}}), http.StatusSeeOther)
	path := fmt.Sprintf("/requests/%d/partial-review", id)
	// Positive control: before the reassignment.
	mustContain(t, "before reassignment", s.get(path), admin.Name+" raised a concern about this shortfall")
	kavita := seedSecondApprover(t, s)
	if err := s.st.ReassignRequest(s.ctx, admin, id, kavita, "On leave", false); err != nil {
		t.Fatal(err)
	}
	body := s.get(path)
	mustContain(t, "after reassignment", body, admin.Name+" raised a concern about this shortfall", "Kavita Rao then decides")
	mustNotContain(t, "after reassignment", body, "Kavita Rao raised a concern")
}
