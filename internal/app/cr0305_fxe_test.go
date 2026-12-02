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

// CR-03/05 FX-E: screens that treat an approved, unpaid request specially
// treat one waiting in Accounts review the same way. Each test has an
// 'approved' control beside the accounts_review case.

const (
	fxeRequesterPassword = "RequesterPass123"
	fxeApproverPassword  = "ApproverPass123"
)

// fxeApproved plants an approved twin of the fixture's request, routed to the
// same approver and raised by the same requester.
func (f reviewAppFixture) fxeApproved(t *testing.T, seq int) int64 {
	t.Helper()
	return f.s.seedApprovedRequest(seq, f.requester.ID, f.approverID, f.headID, 500000)
}

// The approver's Decided tab lists a request they approved that now waits in
// Accounts review.
func TestFxeApprovalsDecidedListsAccountsReview(t *testing.T) {
	f := newReviewAppFixture(t)
	decidedAuditRow(t, f.s, f.fxeApproved(t, 901), f.approverID, "approve")
	decidedAuditRow(t, f.s, f.id, f.approverID, "approve")
	f.s.login("kavita@example.test", fxeApproverPassword)
	page := f.s.get("/approvals?bucket=decided")
	mustContain(t, "decided tab", page, requestNumber(901), requestNumber(141))
}

// The requester's Open tab lists the request waiting in Accounts review.
func TestFxeRequestsOpenTabListsAccountsReview(t *testing.T) {
	f := newReviewAppFixture(t)
	f.fxeApproved(t, 901)
	f.s.login(f.requester.Email, fxeRequesterPassword)
	mustContain(t, "open tab", f.s.get("/requests?bucket=open"), requestNumber(901), requestNumber(141))
	mustNotContain(t, "closed tab", f.s.get("/requests?bucket=closed"), requestNumber(141))
}

// The requester sees the request locked: the locked banner, no edit or
// withdraw, and an edit attempt explains it is approved and locked.
func TestFxeRequesterSeesAccountsReviewLocked(t *testing.T) {
	f := newReviewAppFixture(t)
	approved := f.fxeApproved(t, 901)
	f.s.login(f.requester.Email, fxeRequesterPassword)
	for _, id := range []int64{approved, f.id} {
		page := f.s.get(fmt.Sprintf("/requests/%d", id))
		mustContain(t, "requester detail", page, "Approved requests are locked", fmt.Sprintf("/requests/%d/cancel", id))
		mustNotContain(t, "requester detail", page, fmt.Sprintf("/requests/%d/edit", id), fmt.Sprintf("/requests/%d/withdraw", id))
		resp := f.s.request(http.MethodGet, fmt.Sprintf("/requests/%d/edit", id), nil, "")
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, "edit refusal", responseBody(t, resp), "It is approved and locked")
	}
}

// The approver may cancel a request in Accounts review outright, as an
// approved one: the button, the cancellation screen's sheet and the POST.
func TestFxeApproverCancelsAccountsReviewOutright(t *testing.T) {
	f := newReviewAppFixture(t)
	approved := f.fxeApproved(t, 901)
	f.s.login("kavita@example.test", fxeApproverPassword)
	for _, id := range []int64{approved, f.id} {
		mustContain(t, "approver detail", f.s.get(fmt.Sprintf("/requests/%d", id)),
			fmt.Sprintf(`href="/requests/%d/cancellation">Cancel with reason`, id))
		page := f.s.get(fmt.Sprintf("/requests/%d/cancellation", id))
		mustContain(t, "cancellation screen", page, `data-open="outright-sheet"`, `id="outright-sheet"`)
		resp := f.s.postForm(fmt.Sprintf("/requests/%d/cancel", id), url.Values{
			"reason": {"Order withdrawn by the vendor"}, "revision": {requestRevisionFromPage(t, page)}})
		requireStatus(t, resp, http.StatusSeeOther)
		resp.Body.Close()
		if got := requestStatusApp(t, f.s, id); got != "cancelled" {
			t.Fatalf("request %d status after outright cancel = %q, want cancelled", id, got)
		}
	}
}

// Money paid on a verbal approval not yet recorded reads "Paid · approval to
// be recorded" while the balance waits in Accounts review, as while approved.
func TestFxePaidWaitPillInAccountsReview(t *testing.T) {
	for _, status := range []string{"approved", "accounts_review"} {
		req := store.Request{Status: status, PaidOnVerbal: true, PaidAmount: 100}
		if got := statusPill(req, 1); got.Class != "paidwait" {
			t.Errorf("%s: statusPill = %+v, want paidwait", status, got)
		}
	}
}

// The edit and cancel refusals explain an Accounts review request as approved.
func TestFxeStatusExplainAccountsReview(t *testing.T) {
	for _, status := range []string{"approved", "accounts_review"} {
		if got := reqStatusExplain(status); !strings.Contains(got, "approved and locked") {
			t.Errorf("reqStatusExplain(%s) = %q", status, got)
		}
	}
}

// A recoverable waiting in Accounts review reads "Approved but not yet paid".
func TestFxeRecoverableCopyForAccountsReview(t *testing.T) {
	for _, status := range []string{"approved", "accounts_review"} {
		s := newAppTestServer(t)
		_, h := s.seedHead("Fxe copy")
		id := seedRecoverable(t, s, h, "PR-FXE-"+status, "other", "Test counterparty", r4TextReturnDate, "", 500000)
		if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status=? WHERE id=?`, status, id); err != nil {
			t.Fatal(err)
		}
		s.loginAdmin()
		mustContain(t, status+" recoverable", s.get(fmt.Sprintf("/recoverables/%d", id)), "Approved but not yet paid.")
	}
}

// After an installment the receipt says the balance is still payable, whether
// it went back to 'approved' (switch off) or to Accounts review (switch on);
// under review it says the balance goes back to the Accounts Manager.
func TestFxeInstallmentReceiptWithAccountsReview(t *testing.T) {
	for _, on := range []bool{false, true} {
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
			"payment_mode": {"neft"}, "reference_no": {"UTR-FXE-I1"}, "settlement": {"installment"}, "submission_key": {key[1]}})
		requireStatus(t, resp, http.StatusSeeOther)
		resp.Body.Close()
		body := s.get(resp.Header.Get("Location"))
		what := fmt.Sprintf("receipt (switch on=%v)", on)
		want, unwanted := "The remaining balance stays on the same approval.", "The remaining balance goes back to the Accounts Manager for review."
		if on {
			want, unwanted = unwanted, want
		}
		mustContain(t, what, body, "Payment saved. The request is still payable for the remaining balance.", want)
		mustNotContain(t, what, body, unwanted)
	}
}

// The approver's cancellation screen says where a declined cancellation goes:
// back to Accounts review when it was asked from there, else today's copy
// (pre_cancel_status 'approved', or ” on rows from before the column).
func TestFxeCancellationDeclineCopyFollowsPreCancelStatus(t *testing.T) {
	f := newReviewAppFixture(t)
	f.s.login("kavita@example.test", fxeApproverPassword)
	approvedCopy := []string{"Declining returns it to <b>Approved — awaiting payment</b> and Accounts can proceed.", "The request returns to <b>Approved — awaiting payment</b> and Accounts can proceed."}
	reviewCopy := []string{"Declining returns it to <b>Accounts review</b> and the Accounts Manager can proceed.", "The request returns to <b>Accounts review</b> and the Accounts Manager can proceed."}
	for _, tc := range []struct {
		pre            string
		want, unwanted []string
	}{
		{"approved", approvedCopy, reviewCopy},
		{"", approvedCopy, reviewCopy},
		{"accounts_review", reviewCopy, approvedCopy},
	} {
		if _, err := f.s.st.DB().Exec(`UPDATE payment_requests SET status='cancellation_requested', pre_cancel_status=?, cancel_reason='Order dropped' WHERE id=?`, tc.pre, f.id); err != nil {
			t.Fatal(err)
		}
		page := f.s.get(fmt.Sprintf("/requests/%d/cancellation", f.id))
		mustContain(t, "pre_cancel_status="+tc.pre, page, tc.want...)
		mustNotContain(t, "pre_cancel_status="+tc.pre, page, tc.unwanted...)
	}
}
