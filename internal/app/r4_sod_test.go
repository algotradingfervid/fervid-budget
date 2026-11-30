package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// Round 4, task SOD, through the real routes: the approval reassignment
// leaves out whoever handled the payment (ruling R4-1, DAT-01), refuses them
// on the same screen, and lands on Approvals with a notice (ACC-03); and the
// person who raised a recoverable is not offered its recovery form (ACC-01).

// DAT-01: Farah (Manager and Accounts) paid the request short. Its approver
// is not offered her as a new approver, a forged POST naming her is refused in
// the reopened sheet with the reason kept, and handing it to anyone else works.
func TestSODReassignPickerLeavesOutThePayerAndRefusesThemInTheSheet(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Separation")
	rita := s.seedRequester("rita@example.test", "Rita Requester", "RitaPass12345")
	mona := s.seedManager("mona@example.test", "Mona Manager", "MonaPass12345")
	max := s.seedManager("max@example.test", "Max Manager", "MaxPass12345")
	farah := s.seedManager("farah@example.test", "Farah Finance", "FarahPass12345")
	if err := s.st.SetUserRoles(s.ctx, s.admin(), farah.ID, []int64{s.roleID(t, "Manager"), s.roleID(t, "Accounts")}); err != nil {
		t.Fatal(err)
	}
	reqID := s.seedApprovedRequest(41, rita.ID, mona.ID, headID, 9500000)
	s.login("farah@example.test", "FarahPass12345")
	s.seedPartialReview(reqID, headID, "Vendor short-shipped")

	s.login("mona@example.test", "MonaPass12345")
	body := s.get(fmt.Sprintf("/requests/%d", reqID))
	if !strings.Contains(body, "reassign-approver-sheet") {
		t.Fatalf("the approver is not offered the reassign control:\n%s", body)
	}
	if strings.Contains(body, fmt.Sprintf(`<option value="%d"`, farah.ID)) {
		t.Fatal("the reassign picker offers the accountant who paid the request")
	}
	if !strings.Contains(body, fmt.Sprintf(`<option value="%d"`, max.ID)) {
		t.Fatal("the reassign picker leaves out an approver who never touched the payment")
	}

	resp := s.reassignForm(reqID, farah.ID, "Away next week")
	requireStatus(t, resp, http.StatusBadRequest)
	body = responseBody(t, resp)
	mustContain(t, "refused reassignment", body,
		"That person recorded, reserved or checked a payment on this request",
		`id="reassign-approver-sheet" data-open-on-load`, ">Away next week</textarea>")
	if got := s.managerOf(reqID); got != mona.ID {
		t.Fatalf("a refused reassignment moved the approval to %d", got)
	}

	resp = s.reassignForm(reqID, max.ID, "Away next week")
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != fmt.Sprintf("/approvals?reassigned=%d", reqID) {
		t.Fatalf("after reassigning, Location = %q", loc)
	}
	_ = responseBody(t, resp)
	if got := s.managerOf(reqID); got != max.ID {
		t.Fatalf("manager after reassignment = %d, want %d", got, max.ID)
	}
}

// ACC-03: an approver whose request scope is "assigned" no longer sees a
// request once they hand it on, so they land on Approvals with a notice
// naming where it went. Nobody else reads that notice from the URL.
func TestSODAssignedScopeApproverLandsOnApprovalsWithANotice(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Assigned")
	rita := s.seedRequester("rita@example.test", "Rita Requester", "RitaPass12345")
	mona := s.seedManager("mona@example.test", "Mona Manager", "MonaPass12345")
	grants := []store.Grant{{Resource: "request", Action: "view"}, {Resource: "request", Action: "comment"},
		{Resource: "approval", Action: "approve"}, {Resource: "approval", Action: "return"},
		{Resource: "approval", Action: "reject"}, {Resource: "approval", Action: "reassign"}}
	scopes := []store.ScopeGrant{{Resource: "request", Scope: "assigned"}}
	asha := s.seedProbeUser("asha@example.test", "Asha Assigned", "AshaPass12345", "Assigned approver", grants, scopes)
	s.seedProbeUser("omar@example.test", "Omar Other", "OmarPass12345", "Other assigned approver", grants, scopes)
	reqID := s.seedPendingRequest(42, rita.ID, asha.ID, headID, 90000)
	req, err := s.st.Request(s.ctx, reqID)
	if err != nil {
		t.Fatal(err)
	}

	s.login("asha@example.test", "AshaPass12345")
	resp := s.reassignForm(reqID, mona.ID, "I am on leave next week")
	requireStatus(t, resp, http.StatusSeeOther)
	loc := resp.Header.Get("Location")
	_ = responseBody(t, resp)
	if loc != fmt.Sprintf("/approvals?reassigned=%d", reqID) {
		t.Fatalf("after reassigning, Location = %q, want Approvals", loc)
	}
	resp = s.request(http.MethodGet, loc, nil, "")
	requireStatus(t, resp, http.StatusOK)
	mustContain(t, "Approvals after the reassignment", responseBody(t, resp), req.Number+" is now with Mona Manager for approval.")

	// Omar neither sees the request nor reassigned it.
	s.login("omar@example.test", "OmarPass12345")
	if body := s.get(loc); strings.Contains(body, req.Number) || strings.Contains(body, "is now with") {
		t.Fatalf("someone who did not reassign it reads the notice:\n%s", body)
	}

	// Mona approves it into Accounts review, loses the approver role, and the
	// Accounts Manager sends it back to Max. Asha's notice would now name
	// Max, whom she never chose, so it is not shown.
	admin := s.admin()
	if err := s.st.SetAppSetting(s.ctx, admin, store.SettingAccountsReview, "1"); err != nil {
		t.Fatal(err)
	}
	rev := func() string {
		r, err := s.st.Request(s.ctx, reqID)
		if err != nil {
			t.Fatal(err)
		}
		v, err := s.st.RequestEditRevision(s.ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if err := s.st.ApproveRequestAtRevision(s.ctx, mona, reqID, 90000, "", rev()); err != nil {
		t.Fatal(err)
	}
	max := s.seedManager("max@example.test", "Max Manager", "MaxPass12345")
	am := s.seedRoleUser("am@example.test", "Arjun AM", "ArjunPass12345", "Accounts Manager")
	s.assignRole(mona.ID, "Requester")
	if err := s.st.AccountsSendBack(s.ctx, am, reqID, "Attach the signed bill, please", rev(), max.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := s.managerOf(reqID); got != max.ID {
		t.Fatalf("after the send-back the approver is %d, want Max %d", got, max.ID)
	}
	s.login("asha@example.test", "AshaPass12345")
	resp = s.request(http.MethodGet, loc, nil, "")
	requireStatus(t, resp, http.StatusOK)
	if body := responseBody(t, resp); strings.Contains(body, "is now with") {
		t.Fatalf("the notice names an approver the reader never chose:\n%s", body)
	}
}

// R4-1: Close: the balance will not be paid is not offered to the accountant
// who recorded a payment on the request, and is offered to another.
func TestSODCloseBalanceIsNotOfferedToThePayer(t *testing.T) {
	s, _, id := accountsR3PartlyPaid(t)
	payer := s.seedRoleUser("sod-payer@example.test", "Pia Payer", "PayerPass12345", "Accounts")
	s.seedRoleUser("sod-other@example.test", "Omkar Other", "OtherPass12345", "Accounts")
	if _, err := s.st.DB().Exec(`UPDATE payments SET entered_by=? WHERE request_id=?`, payer.ID, id); err != nil {
		t.Fatal(err)
	}
	s.login("sod-payer@example.test", "PayerPass12345")
	mustNotContain(t, "the payer's request page", s.get(fmt.Sprintf("/requests/%d", id)), "Close: the balance will not be paid")
	s.login("sod-other@example.test", "OtherPass12345")
	mustContain(t, "another accountant's request page", s.get(fmt.Sprintf("/requests/%d", id)), "Close: the balance will not be paid")
}

// R4-1: a recovery forged by the person who raised the recoverable is
// refused with a sentence, though they are shown no form.
func TestSODRecoveryRefusalIsShownWithoutTheForm(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Own advance")
	anita := s.seedRoleUser("anita@example.test", "Anita AcctMgr", "AnitaPass12345", "Accounts Manager")
	id := seedRecoverable(t, s, headID, "PR-REC-OWN2", "icd", "Anita AcctMgr", "2026-06-30", "2026-02-01", 700000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET requester_id=? WHERE id=?`, anita.ID, id); err != nil {
		t.Fatal(err)
	}
	s.login("anita@example.test", "AnitaPass12345")
	resp := s.postForm(fmt.Sprintf("/recoverables/%d/events", id), url.Values{"kind": {"expense"}, "amount": {"7000"},
		"occurred_on": {"2026-02-02"}, "reference": {"self-certified"}, "note": {"spent it all on the site"}, "token": {"sod-own-recovery-token-2"}})
	requireStatus(t, resp, http.StatusUnprocessableEntity)
	body := responseBody(t, resp)
	mustContain(t, "refused recovery by its raiser", body, "Recovery was not saved", "You raised this request, so someone else must record its recoveries.")
	mustNotContain(t, "refused recovery by its raiser", body, `id="record-recovery"`)
}

// ACC-01: the person who raised a recoverable may not record its recovery,
// so the form is not offered to them; a colleague still gets it.
func TestSODRecoveryFormIsNotOfferedToThePersonWhoRaisedIt(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Own advance")
	anita := s.seedRoleUser("anita@example.test", "Anita AcctMgr", "AnitaPass12345", "Accounts Manager")
	id := seedRecoverable(t, s, headID, "PR-REC-OWN", "icd", "Anita AcctMgr", "2026-06-30", "2026-02-01", 700000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET requester_id=? WHERE id=?`, anita.ID, id); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/recoverables/%d", id)
	s.login("anita@example.test", "AnitaPass12345")
	if body := s.get(path); strings.Contains(body, `id="record-recovery"`) {
		t.Fatal("the person who raised the recoverable is offered the recovery form")
	}
	fields := url.Values{"kind": {"expense"}, "amount": {"7000"}, "occurred_on": {"2026-02-02"}, "reference": {"self-certified"},
		"note": {"spent it all on the site"}, "token": {"sod-own-recovery-token"}}
	resp := s.postForm(path+"/events", fields)
	requireStatus(t, resp, http.StatusUnprocessableEntity)
	_ = responseBody(t, resp)
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM recovery_events WHERE request_id=?`, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a refused recovery left %d events (%v)", n, err)
	}

	s.loginAdmin()
	body := s.get(path)
	mustContain(t, "a colleague's view", body, `id="record-recovery"`, `maxlength="4000" required`)
	fields.Set("token", "sod-colleague-recovery-token")
	requireStatus(t, s.postForm(path+"/events", fields), http.StatusSeeOther)
}
