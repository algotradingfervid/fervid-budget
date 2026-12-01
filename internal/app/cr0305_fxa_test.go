package app

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// CR-03/05 review workflow rules on the HTTP side (rulings R4, R7, R8).

// R8: with Accounts review on, the verbal pay-out happens on the review page,
// so both pay-verbal routes send the reader there and change nothing. With
// it off, the confirm window still opens.
func TestFxaPayVerbalGoesToReviewWhenOn(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(142), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(18500000),
		"purpose": "Generator repair", "short_title": "Generator repair", "vendor_payee": "Shakti Power Systems",
		"requester_id": f.requester.ID, "manager_id": f.approverID, "urgent": 1, "urgency_reason": "Generator down",
		"submitted_at": sqlNow, "verbal_how": "phone", "verbal_on": time.Now().Format("2006-01-02"),
		"verbal_note": "approved on call", "verbal_recorded_by": f.requester.ID,
	})
	path := fmt.Sprintf("/requests/%d/pay-verbal", id)
	review := fmt.Sprintf("/requests/%d/accounts-review", id)
	s.login(f.am.Email, amPassword)
	for _, resp := range []*http.Response{
		s.request(http.MethodGet, path, nil, ""),
		s.postForm(path, url.Values{"checked": {"on"}}),
	} {
		requireStatus(t, resp, http.StatusSeeOther)
		if got := resp.Header.Get("Location"); got != review {
			t.Fatalf("%s redirected to %q, want %q", resp.Request.Method, got, review)
		}
		resp.Body.Close()
	}
	if got := requestStatusApp(t, s, id); got != "pending" {
		t.Fatalf("status after the redirect = %q, want pending", got)
	}
	// Control: switch off, the confirm window opens.
	if err := s.st.SetAppSetting(s.ctx, s.admin(), store.SettingAccountsReview, "0"); err != nil {
		t.Fatal(err)
	}
	resp := s.request(http.MethodGet, path, nil, "")
	requireStatus(t, resp, http.StatusOK)
	resp.Body.Close()
}

// R7: once a payment exists the deductions are locked, so the review panel
// must not pre-fill a vendor TDS line, and approving with no deductions is
// accepted. Before the payment the suggestion is there (control).
func TestFxaLockedReviewHasNoVendorSuggestion(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	mustContain(t, "unlocked review", s.get(f.path("accounts-review")), "Suggested from the vendor master", `value="194C"`)
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id,settlement)
		VALUES(?,date('now'),4000000,'Sundaram','neft','UTR-FXA',?,?,'partial')`, f.headID, f.acc.ID, f.id); err != nil {
		t.Fatal(err)
	}
	page := s.get(f.path("accounts-review"))
	mustNotContain(t, "locked review", page, "Suggested from the vendor master", `value="194C"`)
	resp := s.postForm(f.path("accounts-approve"), url.Values{
		"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)},
		"deductions": {"none"}, "ded_kind": {"tds"}, "ded_section": {""}, "ded_rate": {""}, "ded_amount": {""}, "ded_note": {""},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := requestStatusApp(t, s, f.id); got != "processing" {
		t.Fatalf("status = %q, want processing", got)
	}
}

// R4: reservation:assign alone lets a person hand on work the Accounts
// Manager assigned, but not a request someone took for themselves.
func TestFxaReassignWithAssignGrantOnly(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	other := s.seedRoleUser("arun@example.test", "Arun Shah", accPassword, "Accounts")
	req, err := s.st.Request(s.ctx, f.id)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.st.RequestEditRevision(s.ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.AccountsApprove(s.ctx, f.am, f.id, store.AccountsDecision{AssigneeID: f.acc.ID, Revision: rev}, true); err != nil {
		t.Fatal(err)
	}
	self := seedApprovedFor(t, s, f, 143)
	if err := s.st.ReserveRequest(s.ctx, f.acc, self); err != nil {
		t.Fatal(err)
	}
	s.seedProbeUser("assigner@example.test", "Asha Assigner", "AssignerPass123", "Assigner only",
		[]store.Grant{{Resource: "reservation", Action: "assign"}},
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}})
	s.login("assigner@example.test", "AssignerPass123")
	form := url.Values{"to_user_id": {fmt.Sprint(other.ID)}, "reason": {"Lakshmi is on leave"}, "confirm": {"on"}}

	resp := s.request(http.MethodGet, f.path("reservation"), nil, "")
	requireStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	resp = s.postForm(f.path("reassign"), form)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got, _ := s.st.Request(s.ctx, f.id); got.ProcessingBy == nil || *got.ProcessingBy != other.ID {
		t.Fatalf("holder after reassign = %v, want %d", got.ProcessingBy, other.ID)
	}
	resp = s.postForm(fmt.Sprintf("/requests/%d/reassign", self), form)
	requireStatus(t, resp, http.StatusForbidden)
	resp.Body.Close()
}

// R4 opened POST /requests/{id}/reassign to reservation:assign as well as
// reservation:reassign, but a caller holding neither is still refused at the
// permission gate, before the CSRF check: with no token they read the
// permission refusal, not "form session expired", and with a token the same
// one. A holder of either grant gets past the gate to the CSRF check.
func TestFxaReassignRouteGateRefusesHoldersOfNeither(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := seedApprovedFor(t, s, f, 144)
	if err := s.st.ReserveRequest(s.ctx, f.acc, id); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/requests/%d/reassign", id)
	const gate = "You do not have permission to perform this action."
	noToken := func() *http.Response {
		return s.request(http.MethodPost, path, strings.NewReader("to_user_id=1"), "application/x-www-form-urlencoded")
	}
	s.login(f.acc.Email, accPassword) // the system Accounts role holds neither grant
	resp := noToken()
	requireStatus(t, resp, http.StatusForbidden)
	mustContain(t, "no token, neither grant", responseBody(t, resp), gate)
	resp = s.postForm(path, url.Values{"to_user_id": {"1"}})
	requireStatus(t, resp, http.StatusForbidden)
	mustContain(t, "token, neither grant", responseBody(t, resp), gate)
	// Control: the Accounts Manager holds both, passes the gate and is stopped
	// by the CSRF check instead.
	s.login(f.am.Email, amPassword)
	resp = noToken()
	requireStatus(t, resp, http.StatusForbidden)
	body := responseBody(t, resp)
	mustContain(t, "holder, no token", body, "Your form session expired.")
	mustNotContain(t, "holder, no token", body, gate)
}

// An installment with Accounts review on sends the balance back to the
// Accounts Managers, who are told (accounts_review_needed); the plain
// Accounts group is not. With the switch off nobody gets that event.
func TestFxaInstallmentBackToReviewNotifiesAccountsManagers(t *testing.T) {
	for _, on := range []bool{true, false} {
		f := newReviewAppFixture(t)
		s := f.s
		req, err := s.st.Request(s.ctx, f.id)
		if err != nil {
			t.Fatal(err)
		}
		rev, err := s.st.RequestEditRevision(s.ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.st.AccountsApprove(s.ctx, f.am, f.id, store.AccountsDecision{AssigneeID: f.acc.ID, Revision: rev}, true); err != nil {
			t.Fatal(err)
		}
		if !on {
			if err := s.st.SetAppSetting(s.ctx, s.admin(), store.SettingAccountsReview, "0"); err != nil {
				t.Fatal(err)
			}
		}
		s.login(f.acc.Email, accPassword)
		entry := s.get(fmt.Sprintf("/payments/new?request=%d", f.id))
		key := regexp.MustCompile(`name="submission_key" value="([^"]+)"`).FindStringSubmatch(entry)
		if len(key) != 2 {
			t.Fatal("payment entry has no submission key")
		}
		resp := s.postPayment(url.Values{"request_id": {fmt.Sprint(f.id)}, "amount": {"40000"}, "paid_on": {time.Now().Format("2006-01-02")},
			"payment_mode": {"neft"}, "reference_no": {"UTR-FXA-I1"}, "settlement": {"installment"}, "submission_key": {key[1]}})
		requireStatus(t, resp, http.StatusSeeOther)
		resp.Body.Close()
		want, wantAM := "approved", 0
		if on {
			want, wantAM = "accounts_review", 1
		}
		if got := requestStatusApp(t, s, f.id); got != want {
			t.Fatalf("switch on=%v: status %q, want %q", on, got, want)
		}
		// The balance comes back in its own words (V-pay-20), not as a
		// second "approved — needs Accounts review".
		if n := countEvent(t, s, f.am.ID, "accounts_review_balance"); n != wantAM {
			t.Errorf("switch on=%v: Accounts Manager got %d accounts_review_balance, want %d: %v", on, n, wantAM, notificationTitles(t, s, f.am.ID))
		}
		if n := countEvent(t, s, f.acc.ID, "accounts_review_balance"); n != 0 {
			t.Errorf("switch on=%v: plain Accounts got %d accounts_review_balance, want 0", on, n)
		}
	}
}

// R4: the approve-and-assign handler resolves reservation:assign itself and
// refuses before the store's transaction. The message is the handler-flag
// refusal, not the in-transaction one, so the test fails if the handler
// stops passing the grant.
func TestFxaApproveHandlerNeedsAssignGrant(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	roleID, err := s.st.CreateRole(s.ctx, s.admin(), "Reviewer", "reviews but may not assign")
	if err != nil {
		t.Fatal(err)
	}
	var amRole int64
	if err := s.st.DB().QueryRow(`SELECT id FROM roles WHERE name='Accounts Manager'`).Scan(&amRole); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`INSERT INTO role_permissions(role_id,resource,action) SELECT ?, resource, action FROM role_permissions
		WHERE role_id=? AND NOT (resource='reservation' AND action='assign')`, roleID, amRole); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`INSERT INTO role_data_scope SELECT ?, resource, scope FROM role_data_scope WHERE role_id=?`, roleID, amRole); err != nil {
		t.Fatal(err)
	}
	reviewer := s.seedRoleUser("rita@example.test", "Rita Reviewer", amPassword, "Reviewer")
	s.login(reviewer.Email, amPassword)
	body := responseBody(t, s.postForm(f.path("accounts-approve"), f.approveForm(t, "2,000")))
	mustContain(t, "handler refusal", body, "Approving for payment needs the Accounts review and Reservations: assign permissions")
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("status = %q, want accounts_review", got)
	}
	// Control: the Accounts Manager role holds the grant.
	s.login(f.am.Email, amPassword)
	resp := s.postForm(f.path("accounts-approve"), f.approveForm(t, "2,000"))
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
}

// seedApprovedFor plants an approved request in f's project, approved before
// Accounts review existed.
func seedApprovedFor(t *testing.T, s *appTestServer, f reviewAppFixture, n int) int64 {
	t.Helper()
	return s.insertRequest(t, map[string]any{
		"number": requestNumber(n), "status": "approved", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(500000),
		"purpose": "Cable trays", "short_title": "Cable trays", "vendor_payee": "Sundaram Electricals",
		"requester_id": f.requester.ID, "manager_id": f.approverID,
		"approved_amount": int64(500000), "approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
}
