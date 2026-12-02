package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// V-req-06: "2e5" is one slip from "205", so the request form refuses
// scientific notation and a leading "+" instead of saving ₹2,00,000.
func TestReqflowRequestAmountRefusesScientificNotation(t *testing.T) {
	p := newR2ReqinParty(t)
	for _, typed := range []string{"2e5", "1e-2", "+500"} {
		form := p.form()
		form.Set("amount", typed)
		resp := p.s.postForm("/requests", form)
		requireStatus(t, resp, http.StatusBadRequest)
		body := html.UnescapeString(responseBody(t, resp))
		mustContain(t, typed, body, "Enter the amount you are requesting: invalid amount")
	}
	if n := p.requestCount(t); n != 0 {
		t.Fatalf("a refused amount saved %d requests", n)
	}
	form := p.form()
	form.Set("amount", "2,05,000")
	requireStatus(t, p.s.postForm("/requests", form), http.StatusSeeOther)
}

// V-bud-16: the Budgets box reads amounts with the same rule as every other
// money field, and says why it refused one in a sentence.
func TestReqflowBudgetsBoxUsesTheOneAmountRule(t *testing.T) {
	s := newAppTestServer(t)
	actor, head := s.seedHead("ReqflowBudget")
	if err := draftSetBudget(s.st, s.ctx, actor, head, "2026-04", 50000); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	for typed, want := range map[string]string{
		"1e6":           "Enter the budget in rupees using digits, for example 25,00,000 or 2500000.50.",
		"+500":          "Enter the budget in rupees using digits, for example 25,00,000 or 2500000.50.",
		"-1":            "A budget can't be negative. Type 0 for no budget.",
		"25,00,000.555": "Use no more than two decimal places; the amount has not been rounded.",
		"2,5,0":         "Check the commas. Write the amount like 25,00,000 or 2500000.",
	} {
		resp := s.postForm("/budgets", url.Values{"month": {"2026-04"}, fmt.Sprintf("budget_%d", head): {typed}})
		requireStatus(t, resp, http.StatusBadRequest)
		body := html.UnescapeString(responseBody(t, resp))
		if !strings.Contains(body, "Not saved. "+want) {
			t.Errorf("%q: want field message %q", typed, want)
		}
		if b, err := s.st.Budget(s.ctx, head, "2026-04"); err != nil || b.Amount != 50000 {
			t.Fatalf("%q changed the budget: %+v %v", typed, b, err)
		}
	}
	for typed, paise := range map[string]int64{"25,00,000": 250000000, "2,500,000.50": 250000050, "₹ 1,000": 100000} {
		resp := s.postForm("/budgets", url.Values{"month": {"2026-04"}, fmt.Sprintf("budget_%d", head): {typed}})
		requireStatus(t, resp, http.StatusSeeOther)
		if b, err := s.st.Budget(s.ctx, head, "2026-04"); err != nil || b.Amount != paise {
			t.Fatalf("%q saved %+v %v, want %d", typed, b, err, paise)
		}
	}
}

// V-req-07: Back after Submit restores the typed form with a new one-time
// key. Submitting it again shows the form with the first request named and
// raises nothing, until the requester ticks "This is a separate request".
func TestReqflowBackThenSubmitDoesNotRaiseASecondRequest(t *testing.T) {
	p := newR2ReqinParty(t)
	form := p.form()
	form.Set("submission_key", "reqflow-form-key-1-aaaaaaaaaaaa")
	first := p.s.postForm("/requests", form)
	requireStatus(t, first, http.StatusSeeOther)
	firstID := r2ReqinIDFrom(t, first.Header.Get("Location"))
	// The same form posted again (a double press) lands on the first request.
	again := p.s.postForm("/requests", form)
	requireStatus(t, again, http.StatusSeeOther)
	if got := again.Header.Get("Location"); got != fmt.Sprintf("/requests/%d/submitted?again=1", firstID) {
		t.Fatalf("double press went to %q", got)
	}
	// Back: the page reloads with a new key and the typed values restored.
	form.Set("submission_key", "reqflow-form-key-2-aaaaaaaaaaaa")
	resp := p.s.postForm("/requests", form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "repeat", body, "You already raised this request as", fmt.Sprintf(`href="/requests/%d"`, firstID),
		`name="repeat_confirmed"`, "This is a separate request")
	if n := p.requestCount(t); n != 1 {
		t.Fatalf("Back then Submit made %d requests, want 1", n)
	}
	form.Set("repeat_confirmed", "1")
	requireStatus(t, p.s.postForm("/requests", form), http.StatusSeeOther)
	if n := p.requestCount(t); n != 2 {
		t.Fatalf("a confirmed second request: %d requests, want 2", n)
	}
}
