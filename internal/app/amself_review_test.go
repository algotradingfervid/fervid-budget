package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"testing"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// AM self-review: the separation-of-duties exception on the Accounts review
// form, the Configuration switch and the request page.

// amselfApprover makes uid the request's approver, so the Accounts Manager is
// refused only because they approved it.
func amselfApprover(t *testing.T, f reviewAppFixture, uid int64) {
	t.Helper()
	if _, err := f.s.st.DB().Exec(`UPDATE payment_requests SET manager_id=?, approved_by=? WHERE id=?`, uid, uid, f.id); err != nil {
		t.Fatal(err)
	}
}

func amselfSwitch(t *testing.T, f reviewAppFixture, on bool) {
	t.Helper()
	if err := f.s.st.SetSelfReviewException(f.s.ctx, f.s.admin(), on); err != nil {
		t.Fatal(err)
	}
}

func amselfApproveForm(f reviewAppFixture, revision, reason string) url.Values {
	return url.Values{"deductions": {"deduct"}, "ded_kind": {"tds"}, "ded_section": {"194C"}, "ded_rate": {"2"}, "ded_amount": {"2,000"}, "ded_note": {""},
		"assignee_id": {fmt.Sprint(f.acc.ID)}, "note": {"Pay before Friday"}, "revision": {revision}, "self_review_reason": {reason}}
}

func TestAMSelfReviewFormOffKeepsTheRefusal(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	amselfApprover(t, f, f.am.ID)
	s.login(f.am.Email, amPassword)
	page := html.UnescapeString(s.get(f.path("accounts-review")))
	mustContain(t, "review page, exception off", page, "You raised or approved this request, so another Accounts Manager or an admin must review it.")
	mustNotContain(t, "review page, exception off", page, `name="self_review_reason"`, "data-approve-btn", "self-exception-hint")
	resp := s.postForm(f.path("accounts-approve"), amselfApproveForm(f, requestRevisionFromPage(t, page), "Only Accounts Manager on duty this week."))
	if resp.StatusCode < 400 {
		t.Fatalf("approve with the exception off answered %d", resp.StatusCode)
	}
	resp.Body.Close()
	if r, _ := s.st.Request(s.ctx, f.id); r.Status != "accounts_review" {
		t.Fatalf("refused approve moved it to %s", r.Status)
	}
	// Someone who may edit Configuration is told it can be switched on.
	admin := s.admin()
	amselfApprover(t, f, admin.ID)
	s.loginAdmin()
	mustContain(t, "admin review page", html.UnescapeString(s.get(f.path("accounts-review"))), "self-exception-hint", `href="/configuration#accounts-review"`)
}

func TestAMSelfReviewFormOnRefusedRedrawKeepsValuesThenApproves(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	amselfApprover(t, f, f.am.ID)
	amselfSwitch(t, f, true)
	s.login(f.am.Email, amPassword)
	list := html.UnescapeString(s.get("/accounts-review"))
	mustContain(t, "review list", list, fmt.Sprintf(`href="/requests/%d/accounts-review">Review</a>`, f.id))
	page := html.UnescapeString(s.get(f.path("accounts-review")))
	mustContain(t, "review page, exception on", page, `name="self_review_reason"`, "Reason for reviewing a request you approved", "data-approve-btn", "Waiting on you")
	mustNotContain(t, "review page, exception on", page, "so another Accounts Manager or an admin must review it.")
	rev := requestRevisionFromPage(t, page)

	resp := s.postForm(f.path("accounts-approve"), amselfApproveForm(f, rev, "short"))
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "refused redraw", body, store.MsgSelfReviewReason, `value="short"`, `id="self-review-reason-error"`,
		fmt.Sprintf(`value="%d" data-first="Lakshmi" checked`, f.acc.ID), "Pay before Friday", `value="194C"`, `value="2,000"`, "₹98,000.00")
	if r, _ := s.st.Request(s.ctx, f.id); r.Status != "accounts_review" || r.SelfReviewBy != nil {
		t.Fatalf("refused approve changed it: %s, %v", r.Status, r.SelfReviewBy)
	}

	reason := "Only Accounts Manager on duty this week."
	resp = s.postForm(f.path("accounts-approve"), amselfApproveForm(f, rev, reason))
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	r, err := s.st.Request(s.ctx, f.id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "processing" || r.SelfReviewBy == nil || *r.SelfReviewBy != f.am.ID || r.SelfReviewReason != reason {
		t.Fatalf("after approve: %s, %v, %q", r.Status, r.SelfReviewBy, r.SelfReviewReason)
	}
	if !r.SelfReviewTold {
		t.Fatal("the exception notice was not marked told after it was queued")
	}
	count := func(uid int64) int {
		var n int
		if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=?`, uid, notify.EventAccountsReviewException).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(s.admin().ID); n != 1 {
		t.Fatalf("admin exception notices = %d, want 1", n)
	}
	if n := count(f.am.ID); n != 0 {
		t.Fatalf("the actor got %d exception notices, want 0", n)
	}
	detail := html.UnescapeString(s.get(fmt.Sprintf("/requests/%d", f.id)))
	mustContain(t, "request page", detail, "Reviewed by the person who approved it — reason: “"+reason+"”", "Reviewed by its approver")
}

func TestAMSelfReviewSendBackRefusalKeepsComment(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	amselfApprover(t, f, f.am.ID)
	amselfSwitch(t, f, true)
	s.login(f.am.Email, amPassword)
	page := html.UnescapeString(s.get(f.path("accounts-review")))
	mustContain(t, "send-back sheet", page, `id="sb-self-reason"`)
	resp := s.postForm(f.path("accounts-send-back"), url.Values{"comment": {"Attach the signed invoice."}, "revision": {requestRevisionFromPage(t, page)}, "self_review_reason": {" "}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "refused send-back", body, "Attach the signed invoice.", `id="sb-self-reason-error"`, store.MsgSelfReviewReason, "data-open-on-load")
	if r, _ := s.st.Request(s.ctx, f.id); r.Status != "accounts_review" {
		t.Fatalf("refused send-back moved it to %s", r.Status)
	}
}

func TestAMSelfConfigurationSwitch(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	resp := s.postForm("/configuration/accounts-review-exception", url.Values{"enabled": {"on"}})
	requireStatus(t, resp, http.StatusForbidden)
	resp.Body.Close()
	s.loginAdmin()
	mustContain(t, "configuration", html.UnescapeString(s.get("/configuration")),
		`action="/configuration/accounts-review-exception"`, "Let an Accounts Manager review a request they approved (a reason is required, and admins are told)")
	resp = s.postForm("/configuration/accounts-review-exception", url.Values{"enabled": {"on"}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if on, err := s.st.SelfReviewExceptionEnabled(s.ctx); err != nil || !on {
		t.Fatalf("switch = %v, %v; want on", on, err)
	}
}
