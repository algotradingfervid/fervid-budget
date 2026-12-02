package store

import (
	"errors"
	"strings"
	"testing"
)

// fix2VerbalUser reads a seeded user by email.
func fix2VerbalUser(t *testing.T, s *Store, email string) User {
	t.Helper()
	var id int64
	if err := s.DB().QueryRow(`SELECT id FROM users WHERE email=?`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	u, err := s.UserByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// fix2VerbalRequest reads request id.
func fix2VerbalRequest(t *testing.T, s *Store, id int64) Request {
	t.Helper()
	r, err := s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// r2a-L02 / r2a-L06 / r2d-L02 (user decision 2): when the "do not pay"
// follow-up goes out because urgency was switched off, the verbal approval
// is forgotten, the reason is in the history, and switching urgency back on
// does not make it payable on a verbal approval again: not in the verbal tab,
// not in the Accounts Manager's review list or badge, refused on pay-verbal
// and on recording a new verbal approval.
func TestFix2VerbalLapseIsForgottenAndStaysLapsed(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 500000)

	// While the approval stands nothing happens.
	if stamped, err := s.LapseVerbalApproval(ctx, p.other, id); err != nil || stamped {
		t.Fatalf("lapse of a standing verbal approval = %v, %v; want nothing", stamped, err)
	}
	lfVerbalSetting(t, s, "urgency_mode", "disabled")
	if stamped, err := s.LapseVerbalApproval(ctx, p.other, id); err != nil || !stamped {
		t.Fatalf("lapse after urgency off = %v, %v; want stamped", stamped, err)
	}
	r := fix2VerbalRequest(t, s, id)
	if r.VerbalOn != "" || r.VerbalHow != "" || r.VerbalLapsedAt == nil || !strings.Contains(r.VerbalLapseReason, "switched off") {
		t.Fatalf("after the lapse: verbal %q/%q lapsed %v reason %q", r.VerbalHow, r.VerbalOn, r.VerbalLapsedAt, r.VerbalLapseReason)
	}
	if got := lastAuditSummary(t, s, id, "verbal_lapsed"); !strings.Contains(got, "switched off in Configuration") || !strings.Contains(got, "Manav Manager") {
		t.Fatalf("history row = %q, want the giver and the real reason", got)
	}
	// A second follow-up changes nothing.
	if stamped, err := s.LapseVerbalApproval(ctx, p.other, id); err != nil || stamped {
		t.Fatalf("second lapse = %v, %v; want nothing", stamped, err)
	}

	// Undo the cause.
	lfVerbalSetting(t, s, "urgency_mode", "reason")
	r = fix2VerbalRequest(t, s, id)
	if r.VerbalPayable() || VerbalStands(r) {
		t.Fatal("the request is payable on a verbal approval again after urgency came back on")
	}
	if block := r.VerbalPayBlock(); !strings.Contains(block, "can never be paid on a verbal approval") || !strings.Contains(block, "switched off") {
		t.Fatalf("VerbalPayBlock = %q", block)
	}
	if listed, n := lfVerbalTab(t, s, p.other, id); listed || n != 0 {
		t.Fatalf("verbal tab after undo: listed %v count %d", listed, n)
	}
	lfVerbalSetting(t, s, SettingAccountsReview, "1")
	if n, err := s.AccountsReviewBadge(ctx, p.other.ID, ScopeAll); err != nil || n != 0 {
		t.Fatalf("AM review badge after undo = %d, %v; want 0", n, err)
	}
	lfVerbalSetting(t, s, SettingAccountsReview, "0")
	today := localDay(0)
	err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, &VerbalApproval{How: "phone", On: today}, r2VerbalRevision(t, s, id), true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "can never be paid on a verbal approval") {
		t.Fatalf("pay-verbal after undo = %v, want the lapse sentence", err)
	}
	if _, err := s.MarkUrgent(ctx, p.requester, id, "Generator down", &VerbalApproval{How: "phone", On: today}, true); !errors.Is(err, ErrValidation) ||
		!strings.Contains(err.Error(), "can never be paid on a verbal approval") {
		t.Fatalf("recording a new verbal approval after the lapse = %v, want refused", err)
	}
	if got := requestStatus(t, s, id); got != "pending" {
		t.Fatalf("status = %q, want pending", got)
	}
}

// r2d-L02: an approver who is deactivated, then reactivated. The lapse names
// the deactivation, and reactivation does not bring the verbal approval back.
func TestFix2VerbalLapseAfterDeactivationNamesItAndStays(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 500000)
	if _, err := s.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, p.manager.ID); err != nil {
		t.Fatal(err)
	}
	if stamped, err := s.LapseVerbalApproval(ctx, p.other, id); err != nil || !stamped {
		t.Fatalf("lapse after deactivation = %v, %v", stamped, err)
	}
	if got := lastAuditSummary(t, s, id, "verbal_lapsed"); !strings.Contains(got, "Manav Manager's account was deactivated") {
		t.Fatalf("history row = %q", got)
	}
	if _, err := s.DB().Exec(`UPDATE users SET active=1 WHERE id=?`, p.manager.ID); err != nil {
		t.Fatal(err)
	}
	if r := fix2VerbalRequest(t, s, id); r.VerbalPayable() {
		t.Fatal("payable on a verbal approval again after reactivation")
	}
	if listed, _ := lfVerbalTab(t, s, p.other, id); listed {
		t.Fatal("back in the verbal tab after reactivation")
	}
}

// r2a-L01 (user decision 1): the copy of a disputed request carries the
// dispute bar, from the bar or from a dispute still standing on the source:
// never verbal-payable, no new verbal approval, and its history says why.
func TestFix2VerbalReraiseCarriesTheDisputeBar(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  requestRow
	}{
		{"bar", requestRow{"verbal_bar_at": sqlNow, "verbal_bar_note": "Nobody called me."}},
		{"standing dispute", requestRow{"verbal_disputed_at": sqlNow, "verbal_dispute_note": "Nobody called me."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := newTestStore(t)
			p := seedVerbalParty(t, s)
			extra := requestRow{"status": "rejected", "decision_reason": "Not approved", "short_title": "Generator repair", "type": "reimbursement", "expense_date": localDay(5)}
			for k, v := range tc.row {
				extra[k] = v
			}
			if _, ok := extra["verbal_bar_at"]; ok {
				extra["verbal_bar_by"] = p.manager.ID
			} else {
				extra["verbal_approver_id"] = p.manager.ID
			}
			src := seedUrgentPending(t, s, 1, p.requester.ID, p.manager.ID, p.headID, extra)
			copyID, _, err := s.ReraiseRequest(ctx, p.requester, src, 0, "")
			if err != nil {
				t.Fatal(err)
			}
			c := fix2VerbalRequest(t, s, copyID)
			if c.VerbalBarAt == nil || c.VerbalBarNote != "Nobody called me." || c.VerbalBarByName != "Manav Manager" {
				t.Fatalf("copy's bar: at %v by %q note %q", c.VerbalBarAt, c.VerbalBarByName, c.VerbalBarNote)
			}
			if !c.Urgent || c.VerbalPayable() {
				t.Fatalf("copy urgent %v, verbal-payable %v; want urgent and not payable", c.Urgent, c.VerbalPayable())
			}
			if listed, n := lfVerbalTab(t, s, p.other, copyID); listed || n != 0 {
				t.Fatalf("copy in the verbal tab: listed %v count %d", listed, n)
			}
			if d := c.VerbalDispute(); d.At == nil {
				t.Fatal("the copy's page would not show the dispute")
			}
			if _, err := s.MarkUrgent(ctx, p.requester, copyID, "Still urgent", &VerbalApproval{How: "phone", On: localDay(0)}, true); !errors.Is(err, ErrValidation) ||
				!strings.Contains(err.Error(), "disputed a verbal approval") {
				t.Fatalf("new verbal approval on the copy = %v, want the bar's sentence", err)
			}
			err = s.PayOnVerbalApproval(ctx, p.accountant, copyID, true, &VerbalApproval{How: "phone", On: localDay(0)}, r2VerbalRevision(t, s, copyID), true)
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("pay-verbal on the copy = %v, want refused", err)
			}
			if got := lastAuditSummary(t, s, copyID, "reraise"); !strings.Contains(got, "can never be paid on a verbal approval either") {
				t.Fatalf("re-raise history = %q", got)
			}
		})
	}
}

// br1-B02: with urgency switched off, a payment is not recorded as "paid
// earlier on a verbal approval"; the store refuses with the verbal rule's
// sentence and nothing is paid.
func TestFix2VerbalPaidEarlierIsRefusedWhileUrgencyIsOff(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	acc, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, mgrID, headID, 500000, 500000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET urgent=1, submitted_at=datetime('now','-5 days') WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(ctx, acc, id); err != nil {
		t.Fatal(err)
	}
	lfVerbalSetting(t, s, "urgency_mode", "disabled")
	in := PaymentInput{PaidOn: localDay(3), Amount: 500000, PaymentMode: "neft", ReferenceNo: "UTR-F2V",
		Verbal: &VerbalApproval{How: "phone", On: localDay(3)}, VerbalAuthorized: true}
	_, err := s.RecordPaymentForRequest(ctx, acc, id, in, "settled", "", nil)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "switched off") {
		t.Fatalf("paid earlier with urgency off = %v, want the urgency sentence", err)
	}
	var paid, payments int
	if err := s.DB().QueryRow(`SELECT paid_on_verbal, (SELECT COUNT(*) FROM payments WHERE request_id=?) FROM payment_requests WHERE id=?`, id, id).Scan(&paid, &payments); err != nil {
		t.Fatal(err)
	}
	if paid != 0 || payments != 0 {
		t.Fatalf("paid_on_verbal %d, payments %d; want nothing saved", paid, payments)
	}
}

// br1-U1: whoever reversed a payment on a verbal pay-out is refused Pay on
// verbal approval before the request is taken, so no reservation is left.
func TestFix2VerbalReverserIsRefusedBeforeTakingIt(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := lfVerbalPaidAndReversed(t, s, p, 1)
	rev := fix2VerbalUser(t, s, "reverser@example.com")
	err := s.PayOnVerbalApproval(ctx, rev, id, true, nil, r2VerbalRevision(t, s, id), true)
	if !errors.Is(err, ErrPayAfterReversing) {
		t.Fatalf("reverser paying on the verbal approval = %v, want ErrPayAfterReversing", err)
	}
	if by := requestProcessingBy(t, s, id); by != nil {
		t.Fatalf("the reverser holds the request (processing_by=%d)", *by)
	}
	if got := requestStatus(t, s, id); got != "pending" {
		t.Fatalf("status = %q, want pending", got)
	}
	// Still in the verbal tab for everyone else.
	if listed, _ := lfVerbalTab(t, s, p.other, id); !listed {
		t.Fatal("the request left the verbal tab")
	}
}

// r2b-L02: a request in review with money paid on a verbal approval its giver
// disputed does not wait for the Accounts Manager: it is out of the list's
// Total and the badge (which agree), listed apart as disputed, and approve
// and send-back refuse with the way out.
func TestFix2VerbalDisputedReviewIsListedApart(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := verbalGiverPaidOut(t, s, p, 1)
	if _, err := s.RecordPaymentForRequest(ctx, p.accountant, id, advPay(localDay(0), 200000), "partial", "first installment", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='accounts_review', processing_by=NULL, verbal_disputed_at=CURRENT_TIMESTAMP, verbal_dispute_note='Not me' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	lfVerbalSetting(t, s, SettingAccountsReview, "1")
	if !fix2VerbalRequest(t, s, id).DisputedNeedsReversal() {
		t.Fatal("DisputedNeedsReversal is false")
	}
	page, err := s.AccountsReviewList(ctx, AccountsReviewOptions{ViewerID: p.other.ID, Scope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	badge, err := s.AccountsReviewBadge(ctx, p.other.ID, ScopeAll)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 || badge != page.Total || len(page.Requests) != 0 {
		t.Fatalf("waiting: total %d badge %d rows %d; want 0, equal", page.Total, badge, len(page.Requests))
	}
	if page.DisputedTotal != 1 || len(page.Disputed) != 1 || page.Disputed[0].ID != id {
		t.Fatalf("disputed list: total %d rows %v", page.DisputedTotal, page.Disputed)
	}
	rev := r2VerbalRevision(t, s, id)
	err = s.AccountsSendBack(ctx, p.other, id, "Please check this again", rev, 0, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "An administrator reverses its payments") {
		t.Fatalf("send back = %v, want the way out", err)
	}
	err = s.AccountsApprove(ctx, p.other, id, AccountsDecision{AssigneeID: p.accountant.ID, Revision: rev}, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "An administrator reverses its payments") {
		t.Fatalf("approve = %v, want the way out", err)
	}
	// With review off it is not left in the review list either.
	lfVerbalSetting(t, s, SettingAccountsReview, "0")
	if n, err := s.AccountsReviewBadge(ctx, p.other.ID, ScopeAll); err != nil || n != 0 {
		t.Fatalf("badge with review off = %d, %v", n, err)
	}
}
