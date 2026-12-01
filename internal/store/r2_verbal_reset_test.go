package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// Round-2 VERBAL review fixes: one home for forgetting a verbal approval,
// RecordApproval bound to a revision, and the revision pinned to the verbal
// and payee fields.

// r2VerbalColumns are every payment_requests column that holds a verbal
// approval or a pay-out on one (migration v21).
var r2VerbalColumns = []string{"verbal_how", "verbal_on", "verbal_note", "verbal_recorded_by", "verbal_checked_by", "paid_on_verbal", "approval_recorded_at",
	"verbal_approver_id", "verbal_disputed_at", "verbal_dispute_note"} // v59

// r2VerbalLeftovers names the verbal columns of request id that still hold
// something.
func r2VerbalLeftovers(t *testing.T, s *Store, id int64) []string {
	t.Helper()
	var left []string
	for _, col := range r2VerbalColumns {
		var set bool
		if err := s.DB().QueryRow(`SELECT COALESCE(`+col+`,'') NOT IN ('',0) FROM payment_requests WHERE id=?`, id).Scan(&set); err != nil {
			t.Fatal(err)
		}
		if set {
			left = append(left, col)
		}
	}
	return left
}

// r2VerbalEverything is a verbal approval Accounts entered, checked and paid
// on, with the approver's approval recorded: every verbal column set.
func r2VerbalEverything(f *reviewFixture) requestRow {
	return requestRow{"urgent": 1, "urgency_reason": "Crane hire today", "verbal_how": "phone", "verbal_on": localDay(1),
		"verbal_note": "OK on call", "verbal_recorded_by": f.acc1.ID, "verbal_checked_by": f.acc1.ID, "paid_on_verbal": 1, "approval_recorded_at": sqlNow}
}

// The reviewer's path: an AM pay-out whose approval was recorded, released
// back to review and sent back, keeps nothing of it. The requester then
// raises the amount and Accounts pays on a new verbal approval: the approver
// must be asked to record it again.
func TestR2VerbalSendBackAfterARecordedApprovalForgetsIt(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := r2VerbalVendorRequest(t, f, 980, seedVendorNamed(t, f.s, "Alpha Traders"))
	if err := f.s.PayOnVerbalAndAssign(ctx, f.am, id, true, nil, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RecordApproval(ctx, f.manager, id, "", f.revision(t, id), true); err != nil {
		t.Fatal(err)
	}
	if back, err := f.s.ReleaseRequest(ctx, f.acc1, id, "bank details wrong", true, false); err != nil || back {
		t.Fatalf("release = %v, %v; want back to Accounts review", back, err)
	}
	if got := requestStatus(t, f.s, id); got != "accounts_review" {
		t.Fatalf("after release status = %q", got)
	}
	if err := f.s.AccountsSendBack(ctx, f.am, id, "Approver must look at the bank change", f.revision(t, id), 0, true); err != nil {
		t.Fatal(err)
	}
	if left := r2VerbalLeftovers(t, f.s, id); len(left) != 0 {
		t.Fatalf("after send back these verbal columns still hold values: %v", left)
	}
	r, err := f.s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	in := requestInputOf(r)
	in.Amount = 90000000
	if err := f.s.UpdateRequest(ctx, f.requester, id, in); err != nil {
		t.Fatal(err)
	}
	f.enable(t, false)
	if err := f.s.PayOnVerbalApproval(ctx, f.acc1, id, true, &VerbalApproval{How: "phone", On: localDay(0)}, f.revision(t, id), true); err != nil {
		t.Fatal(err)
	}
	after, err := f.s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !after.PaidOnVerbal || after.ApprovalRecordedAt != nil || !after.ApprovalToRecord() {
		t.Fatalf("new pay-out: paid_on_verbal=%v recorded_at=%v; the approver must be asked again", after.PaidOnVerbal, after.ApprovalRecordedAt)
	}
}

// Every path that drops a verbal approval clears every verbal column.
func TestR2VerbalEveryResetPathClearsEveryVerbalColumn(t *testing.T) {
	pending := func(f *reviewFixture) requestRow {
		row := r2VerbalEverything(f)
		row["status"], row["approved_amount"], row["approved_by"], row["approved_at"] = "pending", nil, nil, nil
		return row
	}
	paths := []struct {
		name  string
		row   func(f *reviewFixture) requestRow
		reset func(t *testing.T, f *reviewFixture, id int64) error
	}{
		{"accounts send back", r2VerbalEverything, func(t *testing.T, f *reviewFixture, id int64) error {
			return f.s.AccountsSendBack(t.Context(), f.am, id, "Approver must look again", f.revision(t, id), 0, true)
		}},
		{"approver returns it", pending, func(t *testing.T, f *reviewFixture, id int64) error {
			return f.s.ReturnRequest(t.Context(), f.manager, id, "Fix the invoice")
		}},
		{"approver reassigns it", pending, func(t *testing.T, f *reviewFixture, id int64) error {
			return f.s.ReassignRequest(t.Context(), f.manager, id, f.admin.ID, "On leave", false)
		}},
		{"edit changes the amount", pending, func(t *testing.T, f *reviewFixture, id int64) error {
			r, err := f.s.Request(t.Context(), id)
			if err != nil {
				return err
			}
			in := requestInputOf(r)
			in.Amount += 100
			return f.s.UpdateRequest(t.Context(), f.requester, id, in)
		}},
		{"release of an unpaid verbal reservation", func(f *reviewFixture) requestRow {
			row := r2VerbalEverything(f)
			row["status"], row["processing_by"], row["processing_at"] = "processing", f.acc1.ID, sqlNow
			// A recorded approval keeps the request with Accounts on release,
			// so only an unrecorded one goes back to pending.
			row["approval_recorded_at"] = nil
			return row
		}, func(t *testing.T, f *reviewFixture, id int64) error {
			_, err := f.s.ReleaseRequest(t.Context(), f.acc1, id, "wrong bank", true, false)
			return err
		}},
	}
	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			f := newReviewFixture(t)
			row := requestRow{"vendor_id": seedVendorNamed(t, f.s, "Alpha Traders"), "vendor_payee": "", "invoice_no": "INV-77", "invoice_date": "2026-07-01"}
			for k, v := range p.row(f) {
				row[k] = v
			}
			id := f.inReview(t, row)
			if left := r2VerbalLeftovers(t, f.s, id); len(left) == 0 {
				t.Fatal("the planted row holds no verbal values")
			}
			if err := p.reset(t, f, id); err != nil {
				t.Fatal(err)
			}
			if left := r2VerbalLeftovers(t, f.s, id); len(left) != 0 {
				t.Fatalf("these verbal columns still hold values: %v", left)
			}
		})
	}
	// Release keeps a verbal approval the requester recorded (R1-9) and
	// forgets the pay-out on it.
	t.Run("release keeps the requester's own record", func(t *testing.T) {
		f := newReviewFixture(t)
		row := r2VerbalEverything(f)
		row["status"], row["processing_by"], row["processing_at"], row["approval_recorded_at"] = "processing", f.acc1.ID, sqlNow, nil
		row["verbal_recorded_by"] = f.requester.ID
		id := f.inReview(t, row)
		if _, err := f.s.ReleaseRequest(t.Context(), f.acc1, id, "wrong bank", true, false); err != nil {
			t.Fatal(err)
		}
		want := []string{"verbal_how", "verbal_on", "verbal_note", "verbal_recorded_by"}
		if left := r2VerbalLeftovers(t, f.s, id); !slices.Equal(left, want) {
			t.Fatalf("after release these hold values: %v, want only %v", left, want)
		}
	})
}

// The revision covers the verbal approval and the payee, so wave-2 changes to
// what it hashes cannot drop them unnoticed (ruling R2-5 relies on it).
func TestR2VerbalRevisionMovesOnVerbalAndPayeeChanges(t *testing.T) {
	ctx := context.Background()
	s, requester, _, _, id := staleVerbalFixture(t)
	before := r2VerbalRevision(t, s, id)
	if _, err := s.MarkUrgent(ctx, requester, id, "Generator down", &VerbalApproval{How: "in_person", On: localTodayForMark()}, true); err != nil {
		t.Fatal(err)
	}
	if r2VerbalRevision(t, s, id) == before {
		t.Fatal("a MarkUrgent verbal change left the revision as it was")
	}
	// Each field on its own, with no audit row written: the row itself must
	// move the revision.
	for _, set := range []string{"verbal_how='message'", "verbal_on='2026-01-02'", "verbal_note='other note'", "verbal_recorded_by=NULL",
		"vendor_payee='Someone Else Ltd'", "amount=amount+1", "urgent=0", "paid_on_verbal=1", "approval_recorded_at=CURRENT_TIMESTAMP"} {
		was := r2VerbalRevision(t, s, id)
		if _, err := s.DB().Exec(`UPDATE payment_requests SET `+set+` WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
		if r2VerbalRevision(t, s, id) == was {
			t.Errorf("SET %s left the revision as it was", set)
		}
	}
}

// RecordApproval is bound to the revision the approver's sheet showed.
func TestR2VerbalRecordApprovalIsBoundToTheRevision(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := r2VerbalVendorRequest(t, f, 981, seedVendorNamed(t, f.s, "Alpha Traders"))
	if err := f.s.PayOnVerbalAndAssign(ctx, f.am, id, true, nil, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	shown := f.revision(t, id)
	if err := f.s.RecordApproval(ctx, f.manager, id, "", "", true); !errors.Is(err, ErrValidation) {
		t.Fatalf("blank revision: err = %v, want ErrValidation", err)
	}
	// Accounts changes the note to the assignee after the approver opened the sheet.
	if _, err := f.s.DB().Exec(`UPDATE payment_requests SET assign_note='pay today' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	err := f.s.RecordApproval(ctx, f.manager, id, "", shown, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("stale revision: err = %v, want a changed-request refusal", err)
	}
	if r, _ := f.s.Request(ctx, id); r.ApprovalRecordedAt != nil {
		t.Fatal("a refused record stamped the approval")
	}
	// Positive control.
	if err := f.s.RecordApproval(ctx, f.manager, id, "", f.revision(t, id), true); err != nil {
		t.Fatalf("current revision: %v", err)
	}
	if r, _ := f.s.Request(ctx, id); r.ApprovalRecordedAt == nil {
		t.Fatal("approval not recorded")
	}
}
