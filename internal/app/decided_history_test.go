package app

import (
	"encoding/csv"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// The approver's Decided tab is their history: every request they approved
// (a recorded or verbal approval too), rejected, returned or cancelled as
// approver, whatever its status now, unless it is waiting on them again. The
// tab's count, its cards and its CSV export are one store filter, so they
// agree after every move a request makes once decided.


var decidedTabCount = regexp.MustCompile(`Decided <span class="n">(\d+)</span>`)

// decidedCheck signs in as email with password and checks the Decided tab: its count equals
// its cards and its CSV rows, and number is listed in all three iff want. It
// also checks number is on the To approve tab iff waiting.
func decidedCheck(t *testing.T, s *appTestServer, email, password, number string, want, waiting bool) {
	t.Helper()
	s.login(email, password)
	page := s.get("/approvals?bucket=decided")
	m := decidedTabCount.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no Decided count on the page")
	}
	count, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	cards := strings.Count(page, `class="req-card`)
	body := strings.TrimPrefix(s.get("/requests/export.csv?approvals=decided"), "\ufeff")
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if cards != count || len(rows)-1 != count {
		t.Errorf("Decided tab says %d, shows %d cards, exports %d rows", count, cards, len(rows)-1)
	}
	if got := strings.Contains(page, number); got != want {
		t.Errorf("%s on the Decided tab = %v, want %v", number, got, want)
	}
	if got := strings.Contains(body, number); got != want {
		t.Errorf("%s in the Decided export = %v, want %v", number, got, want)
	}
	if got := strings.Contains(s.get("/approvals?bucket=to-approve"), number); got != waiting {
		t.Errorf("%s on the To approve tab = %v, want %v", number, got, waiting)
	}
}

// decidedRevision is the request's current revision, as a form carries it.
func decidedRevision(t *testing.T, s *appTestServer, id int64) string {
	t.Helper()
	req, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.st.RequestEditRevision(s.ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

// decidedParty is Kavita Rao (approver), a requester, an accountant and a
// head, with Accounts review off.
type decidedParty struct {
	s         *appTestServer
	admin     store.User
	kavita    store.User
	acc       store.User
	requester store.User
	headID    int64
}

func newDecidedParty(t *testing.T) decidedParty {
	t.Helper()
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Decided")
	requester := s.seedRequester("decided.raiser@example.test", "Meera Das", "RequesterPass123")
	kavita := mustUser(t, s, seedSecondApprover(t, s))
	acc := s.seedRoleUser("decided.acc@example.test", "Lakshmi Iyer", "AccountsPass123", "Accounts")
	return decidedParty{s: s, admin: admin, kavita: kavita, acc: acc, requester: requester, headID: headID}
}

// approved raises request seq to Kavita and has her approve it.
func (p decidedParty) approved(t *testing.T, seq int) int64 {
	t.Helper()
	id := p.s.seedPendingRequest(seq, p.requester.ID, p.kavita.ID, p.headID, 500000)
	if err := p.s.st.ApproveRequest(p.s.ctx, p.kavita, id, 500000, ""); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestDecidedListsARequestAccountsTook(t *testing.T) {
	p := newDecidedParty(t)
	id := p.approved(t, 801)
	if err := p.s.st.ReserveRequest(p.s.ctx, p.acc, id); err != nil {
		t.Fatal(err)
	}
	decidedCheck(t, p.s, "kavita@example.test", "ApproverPass123", requestNumber(801), true, false)
}

func TestDecidedListsARequestAccountsPaid(t *testing.T) {
	p := newDecidedParty(t)
	id := p.approved(t, 802)
	if err := p.s.st.ReserveRequest(p.s.ctx, p.acc, id); err != nil {
		t.Fatal(err)
	}
	pay := store.PaymentInput{PaidOn: time.Now().Format(time.DateOnly), Amount: 500000, PaymentMode: "neft", ReferenceNo: "UTR-801"}
	if _, err := p.s.st.RecordPaymentForRequest(p.s.ctx, p.acc, id, pay, "settled", "", nil); err != nil {
		t.Fatal(err)
	}
	if req, err := p.s.st.Request(p.s.ctx, id); err != nil || req.Status != "completed" {
		t.Fatalf("status = %q, %v; want completed", req.Status, err)
	}
	decidedCheck(t, p.s, "kavita@example.test", "ApproverPass123", requestNumber(802), true, false)
}

func TestDecidedListsARequestReturnedToItsRequester(t *testing.T) {
	p := newDecidedParty(t)
	id := p.s.seedPendingRequest(803, p.requester.ID, p.kavita.ID, p.headID, 500000)
	if err := p.s.st.ReturnRequest(p.s.ctx, p.kavita, id, "Attach the receipt."); err != nil {
		t.Fatal(err)
	}
	decidedCheck(t, p.s, "kavita@example.test", "ApproverPass123", requestNumber(803), true, false)
}

// A rejection lists for whoever rejected it, and for an earlier approver the
// request was taken from: Kavita approved it, Accounts sent it back, it was
// reassigned to Rakesh, and he rejected it.
func TestDecidedListsARejectionAndTheEarlierApprover(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	kavita := mustUser(t, s, f.approverID)
	rakesh := mustUser(t, s, seedThirdApprover(t, s))
	plain := s.seedPendingRequest(804, f.requester.ID, kavita.ID, f.headID, 500000)
	if err := s.st.RejectRequest(s.ctx, kavita, plain, "Not budgeted this quarter."); err != nil {
		t.Fatal(err)
	}
	id := s.seedPendingRequest(805, f.requester.ID, kavita.ID, f.headID, 500000)
	if err := s.st.ApproveRequest(s.ctx, kavita, id, 500000, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.st.AccountsSendBack(s.ctx, f.am, id, "Attach the signed invoice please.", decidedRevision(t, s, id), 0, true); err != nil {
		t.Fatal(err)
	}
	if err := s.st.ReassignRequest(s.ctx, s.admin(), id, rakesh.ID, "Kavita is on leave", true); err != nil {
		t.Fatal(err)
	}
	if err := s.st.RejectRequest(s.ctx, rakesh, id, "Duplicate of an earlier bill."); err != nil {
		t.Fatal(err)
	}
	decidedCheck(t, s, "kavita@example.test", "ApproverPass123", requestNumber(804), true, false)
	decidedCheck(t, s, "kavita@example.test", "ApproverPass123", requestNumber(805), true, false)
	decidedCheck(t, s, "rakesh@example.test", "ApproverPass456", requestNumber(805), true, false)
}

func TestDecidedListsARequestAccountsReviewApproved(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	kavita := mustUser(t, s, f.approverID)
	id := s.seedPendingRequest(806, f.requester.ID, kavita.ID, f.headID, 500000)
	if err := s.st.ApproveRequest(s.ctx, kavita, id, 500000, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.st.AccountsApprove(s.ctx, f.am, id, store.AccountsDecision{AssigneeID: f.acc.ID, Revision: decidedRevision(t, s, id)}, true); err != nil {
		t.Fatal(err)
	}
	decidedCheck(t, s, "kavita@example.test", "ApproverPass123", requestNumber(806), true, false)
}

// A send-back to the same approver waits on them again: To approve, not
// Decided. Reassigned to someone else, it is back in their history.
func TestDecidedAfterAccountsReviewSendsBack(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	kavita := mustUser(t, s, f.approverID)
	rakesh := seedThirdApprover(t, s)
	id := s.seedPendingRequest(807, f.requester.ID, kavita.ID, f.headID, 500000)
	if err := s.st.ApproveRequest(s.ctx, kavita, id, 500000, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.st.AccountsSendBack(s.ctx, f.am, id, "Attach the signed invoice please.", decidedRevision(t, s, id), 0, true); err != nil {
		t.Fatal(err)
	}
	decidedCheck(t, s, "kavita@example.test", "ApproverPass123", requestNumber(807), false, true)
	if err := s.st.ReassignRequest(s.ctx, s.admin(), id, rakesh, "Kavita is on leave", true); err != nil {
		t.Fatal(err)
	}
	decidedCheck(t, s, "kavita@example.test", "ApproverPass123", requestNumber(807), true, false)
}

// A verbal pay-out waits on the approver to record it; once recorded it is
// decided, though the request is completed.
func TestDecidedListsARecordedVerbalApproval(t *testing.T) {
	s := newAppTestServer(t)
	id, _, approverID := verbalRecordFixture(t, s, 808, "2026-11-18")
	decidedCheck(t, s, "kavita@example.test", "ApproverPass123", requestNumber(808), false, true)
	if err := s.st.RecordApproval(s.ctx, mustUser(t, s, approverID), id, "", decidedRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	decidedCheck(t, s, "kavita@example.test", "ApproverPass123", requestNumber(808), true, false)
}

// A request routed to the viewer that they never decided is not in their
// history, whatever its status.
func TestDecidedLeavesOutWhatTheViewerNeverDecided(t *testing.T) {
	p := newDecidedParty(t)
	p.s.seedApprovedRequest(809, p.requester.ID, p.kavita.ID, p.headID, 500000)
	decidedCheck(t, p.s, "kavita@example.test", "ApproverPass123", requestNumber(809), false, false)
}

// decidedAuditRow records that actorID decided request id (action), as the
// real decision does, for a fixture planted straight into the table: the
// Decided tab reads who decided a request from its history.
func decidedAuditRow(t *testing.T, s *appTestServer, id, actorID int64, action string) {
	t.Helper()
	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO audit_log(actor_id,actor_name,action,entity_type,entity_id,summary)
		VALUES(?,'Fixture',?,'payment_request',?,'Fixture decision')`, actorID, action, id); err != nil {
		t.Fatal(err)
	}
}
