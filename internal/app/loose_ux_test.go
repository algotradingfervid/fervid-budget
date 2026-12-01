package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"testing"

	"fervidbudget/internal/money"
)

// reqj-F10: an Accounts Manager's own request is in their review list as
// waiting on someone else, not offered for review and refused on Approve.
func TestLooseOwnRequestInAccountsReviewIsNotWaitingOnYou(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET requester_id=? WHERE id=?`, f.am.ID, f.id); err != nil {
		t.Fatal(err)
	}
	s.login(f.am.Email, amPassword)
	list := html.UnescapeString(s.get("/accounts-review"))
	mustContain(t, "review list", list, requestNumber(141), "You raised or approved it · another Accounts Manager or an admin reviews it")
	mustNotContain(t, "review list", list, fmt.Sprintf(`<a class="btn small" href="/requests/%d/accounts-review">Review</a>`, f.id))
	page := html.UnescapeString(s.get(f.path("accounts-review")))
	mustContain(t, "review page", page, "You raised or approved this request, so another Accounts Manager or an admin must review it.",
		"Waiting on another Accounts Manager or an admin")
	mustNotContain(t, "review page", page, "Waiting on you", "data-approve-btn")
}

// reqj-F20: a stale approve after the requester lowered the amount says the
// request changed and pre-fills the new amount, not "you cannot approve more
// than was requested".
func TestLooseStaleApproveAfterALoweredAmountSaysItChanged(t *testing.T) {
	f := r2FlowSetup(t)
	f.in.Amount = 5400000
	id := f.raise(t)
	f.s.login("kavita@example.test", "ApproverPass123")
	seen := requestRevisionFromPage(t, f.s.get(fmt.Sprintf("/requests/%d", id)))
	in := f.in
	in.Amount = 4500000
	if err := f.s.st.UpdateRequest(f.s.ctx, f.requester, id, in); err != nil {
		t.Fatal(err)
	}
	resp := f.s.postForm(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"54,000.00"}, "note": {"ok"}, "revision": {seen}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	sheet := html.UnescapeString(r2FlowApproveSheet(t, body))
	mustContain(t, "stale approve sheet", sheet, `value="`+amountValue(4500000)+`"`,
		money.InWords(4500000), "The amount asked for changed since you opened this")
	mustNotContain(t, "stale approve", body, "cannot approve more than")
	if got, _ := f.s.st.Request(f.s.ctx, id); got.Status != "pending" {
		t.Fatalf("a stale approve changed the status to %q", got.Status)
	}
}

// reqj-F24: with urgency switched off, the edit form of an urgent request
// says it is urgent and stays so, rather than hiding it.
func TestLooseEditFormShowsUrgencyWhenSwitchedOff(t *testing.T) {
	p := newReqflowParty(t)
	s := p.s
	id := s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET urgent=1, urgency_reason='Crane breakdown' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`UPDATE app_settings SET value='disabled' WHERE key='urgency_mode'`); err != nil {
		t.Fatal(err)
	}
	p.asRita()
	form := html.UnescapeString(s.get(fmt.Sprintf("/requests/%d/edit", id)))
	mustContain(t, "edit form", form, "Marked urgent: Crane breakdown", "Urgent requests are switched off, so this cannot be changed here; it stays urgent.")
	mustNotContain(t, "edit form", form, `name="urgent"`, `name="urgent_shown"`)
}

// reqj-F29: someone who may not raise requests and opens New request (from a
// bookmark or a shared link) is told who can, not just "no permission".
func TestLooseNewRequestRefusalSaysWhoCanRaise(t *testing.T) {
	p := newReqflowParty(t)
	s := p.s
	for _, who := range []struct{ email, pass string }{{"kavita@example.test", "ApproverPass123"}, {"acc@example.test", p.accountsPass}} {
		s.login(who.email, who.pass)
		for _, c := range []struct{ method, path string }{{http.MethodGet, "/requests/new"}, {http.MethodGet, "/requests/new?type=vendor_invoice"}, {http.MethodPost, "/requests"}} {
			var resp *http.Response
			if c.method == http.MethodGet {
				resp = s.request(http.MethodGet, c.path, nil, "")
			} else {
				resp = s.postForm(c.path, url.Values{"type": {"reimbursement"}})
			}
			requireStatus(t, resp, http.StatusForbidden)
			mustContain(t, who.email+" "+c.path, html.UnescapeString(responseBody(t, resp)),
				"Raising requests needs the Requester role. Ask an administrator to add it to your account.")
		}
	}
}

// reqj-F36: resubmitting a returned legacy employee advance filed under a
// deposit category, from the returned screen as a browser posts it, refiles it
// as an Employee advance without the deposit's counterparty, as Save on the
// full edit form does; the notice on that screen says it pays the requester.
func TestLooseLegacyAdvanceResubmitDropsTheCounterparty(t *testing.T) {
	s := newAppTestServer(t)
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	approver := seedSecondApprover(t, s)
	id := seedLegacyDepositAsEmployeeAdvance(t, s, 902, requester, approver)
	if err := s.st.ReturnRequest(s.ctx, mustUser(t, s, approver), id, "please fix"); err != nil {
		t.Fatal(err)
	}
	s.login("rhea@example.test", "RheaPass12345")
	path := fmt.Sprintf("/requests/%d/edit", id)
	form := formkeepBrowserForm(t, s.get(fmt.Sprintf("/requests/%d", id)), path)
	form.Set("submit_action", "resubmit")
	resp := s.submitScreen(path, form)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	after, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != "pending" || after.RecoverableCategory != "employee_advance" || after.Counterparty != "" {
		t.Fatalf("after resubmit: status %q, category %q, counterparty %q; want pending, employee_advance, none",
			after.Status, after.RecoverableCategory, after.Counterparty)
	}
}
