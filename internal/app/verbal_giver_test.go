package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/notify"
)

// Fix round 2, task "verbal", through the real HTTP app: decisions 7–9,
// V-req-01, 04, 09 and V-pay-18.

// verbalGiverPayOut plants, on the review fixture, a request Accounts took
// on the approver's verbal approval: processing, held by the Accounts
// colleague, with one payment unless paid is false.
func verbalGiverPayOut(t *testing.T, f reviewAppFixture, seq int, paid bool) int64 {
	t.Helper()
	id := f.s.insertRequest(t, map[string]any{
		"number": requestNumber(seq), "status": "processing", "treatment": "budget", "type": "reimbursement",
		"project_id": projectOf(t, f.s, f.headID), "head_id": f.headID, "amount": int64(900000),
		"purpose": "Crane hire", "short_title": "Crane hire", "expense_date": "2026-07-01", "vendor_payee": "Sahyadri Cranes",
		"requester_id": f.requester.ID, "manager_id": f.approverID, "urgent": 1, "urgency_reason": "Crane today",
		"approved_amount": int64(900000), "approved_by": f.approverID, "approved_at": sqlNow,
		"processing_by": f.acc.ID, "processing_at": sqlNow, "submitted_at": sqlNow,
		"verbal_how": "phone", "verbal_on": time.Now().Format("2006-01-02"), "verbal_note": "on call",
		"verbal_recorded_by": f.requester.ID, "verbal_checked_by": f.acc.ID, "paid_on_verbal": 1, "verbal_approver_id": f.approverID,
	})
	if paid {
		if _, err := f.s.st.DB().ExecContext(f.s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'partial')`,
			f.headID, time.Now().Format("2006-01-02"), int64(400000), "Sahyadri Cranes", f.acc.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// Decision 7 (V-req-01): reassigning the approval of a verbal pay-out is
// refused with a sentence naming the giver, and nothing moves.
func TestVerbalGiverReassignIsRefusedWithASentence(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 501, true)
	other := s.seedManager("rajesh@example.test", "Rajesh Iyer", "ApproverPass123")
	s.loginAdmin()
	path := fmt.Sprintf("/requests/%d", id)
	mustNotContain(t, "administrator's page", s.get(path), `data-open="reassign-approver-sheet"`)
	resp := s.postForm(path+"/reassign-approver", url.Values{"manager_id": {fmt.Sprint(other.ID)}, "reason": {"Kavita away"}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refusal", body, "Kavita Rao gave the verbal approval this request was paid on, so only Kavita Rao can record it. It cannot be reassigned.")
	if r, _ := s.st.Request(s.ctx, id); r.ManagerID != f.approverID {
		t.Fatalf("a refused reassignment moved the approval to %s", r.ManagerName)
	}
}

// Decision 9 (V-req-04): the giver says "I did not approve this" with a
// required note; the request shows the dispute, Accounts, the Accounts
// Managers and the administrators are told, and the CSV carries it.
func TestVerbalGiverDisputeFromTheRequestPage(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 502, true)
	path := fmt.Sprintf("/requests/%d", id)
	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(path)
	mustContain(t, "giver's page", page, `id="dispute-verbal-sheet"`, `action="/requests/`+fmt.Sprint(id)+`/dispute-verbal"`)

	// A blank note redraws the page with the sheet open and the refusal.
	resp := s.postForm(path+"/dispute-verbal", url.Values{"note": {"  "}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "blank note", responseBody(t, resp), "Say what happened, so Accounts can follow it up.", `id="dispute-verbal-sheet" data-open-on-load`)

	resp = s.postForm(path+"/dispute-verbal", url.Values{"note": {"Nobody called me about this crane."}})
	requireStatus(t, resp, http.StatusSeeOther)
	after := s.get(path)
	mustContain(t, "page after the dispute", after, "Verbal approval disputed",
		"Kavita Rao says they did not give the verbal approval this request was paid on", "Nobody called me about this crane.")
	mustNotContain(t, "page after the dispute", after, `data-open="record-approval-sheet"`, "Waiting on you to record your approval")

	admin := s.admin()
	for _, who := range []struct {
		name string
		id   int64
		want int
	}{{"Accounts colleague", f.acc.ID, 1}, {"Accounts Manager", f.am.ID, 1}, {"administrator", admin.ID, 1}, {"the giver", f.approverID, 0}, {"requester", f.requester.ID, 0}} {
		if n := noticeCount(t, s, who.id, notify.EventVerbalDisputed, id); n != who.want {
			t.Errorf("%s's dispute notices = %d, want %d", who.name, n, who.want)
		}
	}

	s.loginAdmin()
	csv := strings.TrimPrefix(s.get("/requests/export.csv?bucket=all"), "\ufeff")
	mustContain(t, "CSV", csv, "Verbal approval disputed,Dispute note", "Nobody called me about this crane.", ",Disputed,")
	mustContain(t, "request list", s.get("/requests?bucket=all"), "Verbal approval disputed")
}

// V-req-09: withdrawing a request that has a verbal approval tells those who
// may pay on it; one without a verbal approval tells only the approver.
func TestVerbalGiverWithdrawTellsThoseWhoMayPay(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	withVerbal := noticeUrgentPending(t, f, 503, true)
	without := noticeUrgentPending(t, f, 504, false)
	// Recording it told the Accounts Managers, who may pay it, that they may
	// (a-L06: the do-not-pay notice goes to those told).
	lfVerbalToldMayPay(t, s, withVerbal, f.am.ID)
	s.login("sneha@example.test", "RequesterPass123")
	for _, id := range []int64{withVerbal, without} {
		requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/withdraw", id), url.Values{}), http.StatusSeeOther)
	}
	// Accounts review is on: the Accounts Managers may pay on a verbal
	// approval, a plain Accounts colleague may not (store.VerbalPayers).
	if n := noticeCount(t, s, f.am.ID, notify.EventVerbalWithdrawn, withVerbal); n != 1 {
		t.Errorf("Accounts Manager's withdrawn-verbal notices = %d, want 1", n)
	}
	if n := noticeCount(t, s, f.acc.ID, notify.EventVerbalWithdrawn, withVerbal); n != 0 {
		t.Errorf("a colleague who may not pay it was told (%d)", n)
	}
	if n := noticeCount(t, s, f.am.ID, notify.EventVerbalWithdrawn, without); n != 0 {
		t.Errorf("a withdrawn request with no verbal approval told Accounts (%d)", n)
	}
	if n := noticeCount(t, s, f.approverID, notify.EventRequestWithdrawn, withVerbal); n != 1 {
		t.Errorf("approver's withdrawn notices = %d, want 1", n)
	}
}

// V-pay-18: once a verbal pay-out's only payment is reversed, nothing says it
// was paid or is being paid.
func TestVerbalGiverReversedPayOutWording(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 505, true)
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE payments SET voided_at=CURRENT_TIMESTAMP, voided_by=?, void_reason='wrong account' WHERE request_id=?`, f.acc.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE payment_requests SET status='approved', processing_by=NULL, processing_at=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "giver's page", page, "Verbal approval given; payment reversed", "Verbal approval given · payment reversed")
	mustNotContain(t, "giver's page", page, "Paid on verbal approval", "Accounts is paying this")
	mustContain(t, "to approve", s.get("/approvals?bucket=to-approve"), "Verbal approval given; payment reversed.")
}
