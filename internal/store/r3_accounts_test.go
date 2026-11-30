package store

import (
	"errors"
	"strings"
	"testing"
)

// Round 3, task ACCOUNTS: closing a partly paid request (DAT-01, R3-3), no
// paying your own request (ACC-02, R3-5), a release forgets the verbal
// pay-out (DAT-07) and holds with Accounts review on (USR-01, R3-10).

// accountsR3PartlyPaid plants a request approved for ₹1,00,000 in status
// with a live ₹40,000 installment on it.
func accountsR3PartlyPaid(t *testing.T, f *reviewFixture, status string) int64 {
	t.Helper()
	id := f.inReview(t, requestRow{"status": status})
	f.fxaPayment(t, id, 4000000, false)
	return id
}

// accountsR3Approved counts the approved, unclaimed queue over the whole
// table: how many requests and the balance they leave to pay.
func accountsR3Approved(t *testing.T, f *reviewFixture) (int, int64) {
	t.Helper()
	set, err := f.s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: ScopeAll, ViewerID: f.admin.ID, Status: "approved"})
	if err != nil {
		t.Fatal(err)
	}
	return set.Counts.Approved, set.Counts.ApprovedAmount
}

func TestAccountsR3CloseBalanceClosesAPartlyPaidRequest(t *testing.T) {
	f := newReviewFixture(t)
	id := accountsR3PartlyPaid(t, f, "approved")
	if n, amt := accountsR3Approved(t, f); n != 1 || amt != 6000000 {
		t.Fatalf("before closing the queue holds %d requests and %d paise, want 1 and 6000000", n, amt)
	}
	if err := f.s.CloseBalance(t.Context(), f.manager, id, "Vendor cancelled the rest of the order"); err != nil {
		t.Fatalf("the approver closes the balance: %v", err)
	}
	r, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "completed_partial" || r.PaidAmount != 4000000 {
		t.Fatalf("closed request is %s with %d paid, want completed_partial with 4000000", r.Status, r.PaidAmount)
	}
	var payments int
	if err := f.s.DB().QueryRow(`SELECT COUNT(*) FROM payments WHERE request_id=?`, id).Scan(&payments); err != nil {
		t.Fatal(err)
	}
	if payments != 1 {
		t.Fatalf("closing wrote %d payments, want the one installment only", payments)
	}
	if n, amt := accountsR3Approved(t, f); n != 0 || amt != 0 {
		t.Fatalf("after closing the queue holds %d requests and %d paise, want none", n, amt)
	}
	var summary string
	if err := f.s.DB().QueryRow(`SELECT summary FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='close_balance'`, id).Scan(&summary); err != nil {
		t.Fatalf("no close_balance audit row: %v", err)
	}
	if !strings.Contains(summary, "₹60,000.00 not paid") || !strings.Contains(summary, "Vendor cancelled") {
		t.Fatalf("audit summary %q does not name the balance and the reason", summary)
	}
}

// With Accounts review on, the balance waits in Accounts review, and Accounts
// holding payment:settle closes it there.
func TestAccountsR3CloseBalanceInAccountsReviewByAccounts(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := accountsR3PartlyPaid(t, f, "accounts_review")
	if err := f.s.CloseBalance(t.Context(), f.am, id, "Order closed short by the vendor"); err != nil {
		t.Fatalf("the Accounts Manager closes the balance: %v", err)
	}
	if got := requestStatus(t, f.s, id); got != "completed_partial" {
		t.Fatalf("status = %s, want completed_partial", got)
	}
	page, err := f.s.AccountsReviewList(t.Context(), AccountsReviewOptions{ViewerID: f.am.ID, Scope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 || page.Unpaid != 0 {
		t.Fatalf("Accounts review still lists %d requests and %d paise", page.Total, page.Unpaid)
	}
}

func TestAccountsR3CloseBalanceRefusals(t *testing.T) {
	f := newReviewFixture(t)
	partly := accountsR3PartlyPaid(t, f, "approved")
	unpaid := f.inReview(t, requestRow{"status": "approved"})
	taken := accountsR3PartlyPaid(t, f, "processing")
	if _, err := f.s.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, f.acc1.ID, taken); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		actor  User
		id     int64
		reason string
		want   error
	}{
		{"a reason under 10 characters", f.manager, partly, "  cancel  ", ErrValidation},
		{"a reason over the limit", f.manager, partly, strings.Repeat("x", MaxReasonRunes+1), ErrValidation},
		{"another manager, neither its approver nor in Accounts", withRole(t, f.s, f.admin, "mona@example.com", "Mona Manager", "Manager"), partly, "Vendor cancelled the rest", ErrForbidden},
		{"nothing paid yet", f.manager, unpaid, "Vendor cancelled the rest", ErrValidation},
		{"someone is paying it", f.manager, taken, "Vendor cancelled the rest", ErrValidation},
		// Ruling R4-1: acc1 recorded its payment (fxaPayment).
		{"the accountant who paid part of it", f.acc1, partly, "Vendor cancelled the rest", ErrDecideOwnPayment},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := f.s.CloseBalance(t.Context(), c.actor, c.id, c.reason); !errors.Is(err, c.want) {
				t.Fatalf("CloseBalance = %v, want %v", err, c.want)
			}
		})
	}
	if got := requestStatus(t, f.s, partly); got != "approved" {
		t.Fatalf("a refused close moved the request to %s", got)
	}
	// Positive control: Accounts with payment:settle, other than the payer
	// (ruling R4-1), may close it.
	if err := f.s.CloseBalance(t.Context(), f.acc2, partly, "Vendor cancelled the rest"); err != nil {
		t.Fatalf("Accounts closes the balance: %v", err)
	}
}

// ACC-02: neither the requester nor the approver may take a request.
func TestAccountsR3ReserveRefusesTheRequesterAndTheApprover(t *testing.T) {
	f := newReviewFixture(t)
	id := f.inReview(t, requestRow{"status": "approved", "requester_id": f.acc1.ID, "manager_id": f.acc2.ID, "approved_by": f.acc2.ID})
	if err := f.s.ReserveRequest(t.Context(), f.acc1, id); !errors.Is(err, ErrPayOwnRaised) {
		t.Fatalf("requester reserves: %v, want ErrPayOwnRaised", err)
	}
	if err := f.s.ReserveRequest(t.Context(), f.acc2, id); !errors.Is(err, ErrPayOwnApproved) {
		t.Fatalf("approver reserves: %v, want ErrPayOwnApproved", err)
	}
	if got := requestStatus(t, f.s, id); got != "approved" {
		t.Fatalf("a refused reserve moved the request to %s", got)
	}
	if err := f.s.ReserveRequest(t.Context(), f.am, id); err != nil {
		t.Fatalf("a colleague reserves: %v", err)
	}
}

// ACC-02: nobody records the payment of a request they raised or approved,
// even if a reservation reached them before the rule (checked in the
// transaction).
func TestAccountsR3RecordPaymentRefusesTheRequesterAndTheApprover(t *testing.T) {
	f := newReviewFixture(t)
	pay := PaymentInput{PaidOn: localDay(0), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-R3"}
	for _, c := range []struct {
		name string
		row  requestRow
		want error
	}{
		{"requester", requestRow{"requester_id": f.acc1.ID}, ErrPayOwnRaised},
		{"approver", requestRow{"manager_id": f.acc1.ID, "approved_by": f.acc1.ID}, ErrPayOwnApproved},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.row["status"], c.row["processing_by"], c.row["processing_at"] = "processing", f.acc1.ID, sqlNow
			id := f.inReview(t, c.row)
			if _, err := f.s.RecordPaymentForRequest(t.Context(), f.acc1, id, pay, "settled", "", nil); !errors.Is(err, c.want) {
				t.Fatalf("RecordPaymentForRequest = %v, want %v", err, c.want)
			}
		})
	}
	id := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow})
	if _, err := f.s.RecordPaymentForRequest(t.Context(), f.acc1, id, pay, "settled", "", nil); err != nil {
		t.Fatalf("a colleague pays: %v", err)
	}
}

// ACC-02: the Accounts Manager cannot assign a request to the person who
// raised or approved it, and the refusal names them.
func TestAccountsR3AssignRefusesTheRequesterAndTheApprover(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, requestRow{"requester_id": f.acc1.ID, "manager_id": f.acc2.ID, "approved_by": f.acc2.ID})
	for _, who := range []User{f.acc1, f.acc2} {
		err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: who.ID, Revision: f.revision(t, id)}, true)
		if !errors.Is(err, ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(who.Name+" raised or approved this request")) {
			t.Fatalf("assign to %s = %v, want the raised-or-approved refusal", who.Name, err)
		}
	}
	other := withRole(t, f.s, f.admin, "third@example.com", "Tara Third", "Accounts")
	if err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: other.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatalf("assign to a colleague: %v", err)
	}
	// And the reservation cannot then be handed to either of them.
	for _, who := range []User{f.acc1, f.acc2} {
		if err := f.s.ReassignReservation(t.Context(), f.am, id, who.ID, "cover for leave", false, true); !errors.Is(err, ErrValidation) {
			t.Fatalf("reassign to %s = %v, want refused", who.Name, err)
		}
	}
}

// DAT-07: a verbal reservation whose approval was recorded before anything
// was paid, then released, forgets the verbal pay-out, so the later ordinary
// payment is not reported as paid on a verbal approval.
func TestAccountsR3ReleaseForgetsTheVerbalPayout(t *testing.T) {
	f := newReviewFixture(t)
	id := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow,
		"urgent": 1, "urgency_reason": "Generator down", "paid_on_verbal": 1, "verbal_checked_by": f.acc1.ID,
		"verbal_how": "phone", "verbal_on": localDay(0), "verbal_recorded_by": f.requester.ID, "approval_recorded_at": sqlNow})
	back, err := f.s.ReleaseRequest(t.Context(), f.acc1, id, "Bank holiday, not paying today", true, false)
	if err != nil || back {
		t.Fatalf("release = %v (back to pending %v), want released to approved", err, back)
	}
	r, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "approved" || r.PaidOnVerbal || r.VerbalCheckedBy != nil || r.ApprovalRecordedAt != nil ||
		r.VerbalHow != "" || r.VerbalOn != "" || r.VerbalRecordedBy != nil {
		t.Fatalf("released request keeps its verbal pay-out: %+v", r)
	}
	if err := f.s.ReserveRequest(t.Context(), f.acc2, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RecordPaymentForRequest(t.Context(), f.acc2, id, PaymentInput{PaidOn: localDay(0), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-D7"}, "settled", "", nil); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.ListPaymentsPage(t.Context(), PaymentListOptions{Scope: ScopeAll, RequestScope: ScopeAll, ViewerID: f.admin.ID, PaidOnVerbal: true})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 {
		t.Fatalf("the ledger lists %d payments as paid on a verbal approval, want none", page.Total)
	}
}

// DAT-07 positive control: money already paid on the verbal approval keeps
// the flag through a release.
func TestAccountsR3ReleaseKeepsAVerbalPayoutThatWasPaid(t *testing.T) {
	f := newReviewFixture(t)
	id := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow,
		"urgent": 1, "urgency_reason": "Generator down", "paid_on_verbal": 1, "verbal_checked_by": f.acc1.ID,
		"verbal_how": "phone", "verbal_on": localDay(0), "verbal_recorded_by": f.acc1.ID, "approval_recorded_at": sqlNow})
	f.fxaPayment(t, id, 4000000, false)
	if _, err := f.s.ReleaseRequest(t.Context(), f.acc1, id, "Rest next week", true, false); err != nil {
		t.Fatal(err)
	}
	r, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !r.PaidOnVerbal || r.VerbalOn == "" {
		t.Fatalf("a part-paid verbal pay-out lost its flag on release: %+v", r)
	}
}

// USR-01: with Accounts review on, the assignee holds a processing request
// and the Accounts Manager one in review; a held request is neither paid nor
// approved for payment until the hold is lifted, and shows in the hold tab.
func TestAccountsR3HoldsWithAccountsReviewOn(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	assigned := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow, "assigned_by": f.am.ID})
	inReview := f.inReview(t, nil)

	if err := f.s.HoldRequest(t.Context(), f.acc2, assigned, "Need the GST invoice"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another accountant holds someone else's assigned request: %v, want ErrForbidden", err)
	}
	if err := f.s.HoldRequest(t.Context(), f.acc1, inReview, "Need the GST invoice"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("an accountant holds a request in review: %v, want ErrForbidden", err)
	}
	if err := f.s.HoldRequest(t.Context(), f.acc1, assigned, "Need the GST invoice"); err != nil {
		t.Fatalf("the assignee holds it: %v", err)
	}
	if err := f.s.HoldRequest(t.Context(), f.am, inReview, "Which bank account?"); err != nil {
		t.Fatalf("the Accounts Manager holds one in review: %v", err)
	}
	set, err := f.s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: ScopeAll, ViewerID: f.acc1.ID, Status: "hold"})
	if err != nil {
		t.Fatal(err)
	}
	if set.Counts.Hold != 2 || set.Total != 2 {
		t.Fatalf("hold tab counts %d and lists %d, want 2 and 2", set.Counts.Hold, set.Total)
	}

	pay := PaymentInput{PaidOn: localDay(0), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-H1"}
	if _, err := f.s.RecordPaymentForRequest(t.Context(), f.acc1, assigned, pay, "settled", "", nil); !errors.Is(err, ErrPayHeld) {
		t.Fatalf("paying a held request = %v, want ErrPayHeld", err)
	}
	err = f.s.AccountsApprove(t.Context(), f.am, inReview, AccountsDecision{AssigneeID: f.acc2.ID, Revision: f.revision(t, inReview)}, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), "on hold") {
		t.Fatalf("approving a held request for payment = %v, want refused", err)
	}

	// The same reply-and-unhold flow as with review off, lifted by whoever
	// placed each hold (MayUnhold).
	if err := f.s.UnholdRequest(t.Context(), f.acc1, assigned); err != nil {
		t.Fatal(err)
	}
	if err := f.s.UnholdRequest(t.Context(), f.am, inReview); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RecordPaymentForRequest(t.Context(), f.acc1, assigned, pay, "settled", "", nil); err != nil {
		t.Fatalf("paying after the hold is lifted: %v", err)
	}
	if err := f.s.AccountsApprove(t.Context(), f.am, inReview, AccountsDecision{AssigneeID: f.acc2.ID, Revision: f.revision(t, inReview)}, true); err != nil {
		t.Fatalf("approving after the hold is lifted: %v", err)
	}
}

// USR-01 boundary: with review off nothing changes, an approved request is
// held as before and a reservation is not.
func TestAccountsR3HoldsWithAccountsReviewOff(t *testing.T) {
	f := newReviewFixture(t)
	approved := f.inReview(t, requestRow{"status": "approved"})
	reserved := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow})
	if err := f.s.HoldRequest(t.Context(), f.acc1, reserved, "Need the GST invoice"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("holding a reservation with review off = %v, want ErrForbidden", err)
	}
	if err := f.s.HoldRequest(t.Context(), f.acc1, approved, "Need the GST invoice"); err != nil {
		t.Fatalf("holding an approved request: %v", err)
	}
	if err := f.s.HoldRequest(t.Context(), f.acc1, approved, "Again"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("holding it twice = %v, want ErrForbidden", err)
	}
}

// USR-01: a hold placed in Accounts review survives a declined cancellation
// and goes when the request is sent back to its approver.
func TestAccountsR3HoldInReviewFollowsTheRequest(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, nil)
	if err := f.s.HoldRequest(t.Context(), f.am, id, "Which bank account?"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RequestCancellation(t.Context(), f.requester, id, "Not needed any more"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DecideCancellation(t.Context(), f.manager, id, false, "Still needed for the site"); err != nil {
		t.Fatal(err)
	}
	r, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "accounts_review" || !r.OnHold || r.HoldReason != "Which bank account?" {
		t.Fatalf("after a declined cancellation: %s on_hold=%v %q, want accounts_review and held", r.Status, r.OnHold, r.HoldReason)
	}
	if err := f.s.AccountsSendBack(t.Context(), f.am, id, "Please attach the GST invoice", f.revision(t, id), 0, true); err != nil {
		t.Fatal(err)
	}
	if r, err = f.s.Request(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if r.Status != "pending" || r.OnHold || r.HoldReason != "" {
		t.Fatalf("after a send-back: %s on_hold=%v %q, want pending and not held", r.Status, r.OnHold, r.HoldReason)
	}
}
