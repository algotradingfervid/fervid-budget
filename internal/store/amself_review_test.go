package store

import (
	"errors"
	"strings"
	"testing"
)

// AM self-review: the separation-of-duties exception for Accounts review. A
// user who is both a Manager and an Accounts Manager approves an Accounts
// staff member's request and may then review it, with a reason, only while
// the exception is switched on.

type amselfWorld struct {
	*sod5World
	mam User // Manager + Accounts Manager: approves the Accounts team's requests
}

func amselfSetup(t *testing.T, exception bool) *amselfWorld {
	t.Helper()
	w := &amselfWorld{sod5World: sod5Setup(t)}
	w.mam = sodUser(t, w.s, "mam@x.t", "Mohan MgrAM", "Manager", "Accounts Manager")
	w.sod5Review(t, true)
	amselfException(t, w.s, w.admin, exception)
	return w
}

func amselfException(t *testing.T, s *Store, admin User, on bool) {
	t.Helper()
	if err := s.SetSelfReviewException(t.Context(), admin, on); err != nil {
		t.Fatal(err)
	}
}

// amselfInReview is a request raised by acc2 (Accounts staff), approved by
// mam, now waiting in Accounts review.
func (w *amselfWorld) amselfInReview(t *testing.T) int64 {
	t.Helper()
	id := w.sod5Approved(t, w.acc2, w.mam, false)
	if r := sod5Request(t, w.s, id); r.Status != "accounts_review" {
		t.Fatalf("fixture: status %s, want accounts_review", r.Status)
	}
	return id
}

func (w *amselfWorld) amselfDecision(t *testing.T, id int64, reason string) AccountsDecision {
	t.Helper()
	return AccountsDecision{AssigneeID: w.y.ID, Revision: w.rev(t, id), SelfReviewReason: reason}
}

const amselfReason = "Only Accounts Manager on duty this week; Lakshmi is on leave."

func amselfLastAudit(t *testing.T, s *Store, id int64, action string) AuditEntry {
	t.Helper()
	events, err := s.RequestEvents(t.Context(), id, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Action == action {
			return e
		}
	}
	t.Fatalf("no %s audit entry on request %d", action, id)
	return AuditEntry{}
}

func TestAMSelfSettingDefaultsOffAndIsAudited(t *testing.T) {
	s := newTestStore(t)
	if on, err := s.SelfReviewExceptionEnabled(t.Context()); err != nil || on {
		t.Fatalf("exception on a fresh database = %v, %v; want off", on, err)
	}
	if v, _ := s.AppSetting(t.Context(), SettingSelfReviewException); v != "0" {
		t.Fatalf("seeded value = %q, want \"0\"", v)
	}
	admin := sodUser(t, s, "admin@x.t", "Ajay Admin", "Admin")
	amselfException(t, s, admin, true)
	if on, _ := s.SelfReviewExceptionEnabled(t.Context()); !on {
		t.Fatal("switching it on did not stick")
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='app_setting' AND summary LIKE '%separation-of-duties exception%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit rows for the switch = %d, %v; want 1", n, err)
	}
	amselfException(t, s, admin, true) // no change, no row
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='app_setting' AND summary LIKE '%separation-of-duties exception%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit rows after a no-change save = %d, %v; want 1", n, err)
	}
}

func TestAMSelfOffRefusesAsBefore(t *testing.T) {
	w := amselfSetup(t, false)
	id := w.amselfInReview(t)
	if err := w.s.AccountsApprove(t.Context(), w.mam, id, w.amselfDecision(t, id, amselfReason), true); !errors.Is(err, ErrOwnReview) {
		t.Fatalf("approver reviews with the exception off = %v, want ErrOwnReview", err)
	}
	if _, err := w.s.AccountsSendBackAs(t.Context(), w.mam, id, "Attach the invoice please.", w.rev(t, id), 0, amselfReason, true); !errors.Is(err, ErrOwnReview) {
		t.Fatalf("approver sends back with the exception off = %v, want ErrOwnReview", err)
	}
	if r := sod5Request(t, w.s, id); r.Status != "accounts_review" || r.SelfReviewBy != nil {
		t.Fatalf("a refused review changed the request: status %s, self review %v", r.Status, r.SelfReviewBy)
	}
}

func TestAMSelfOnWithReasonApprovesAndRecords(t *testing.T) {
	w := amselfSetup(t, true)
	id := w.amselfInReview(t)
	// Format characters are cleaned; joiners stay.
	if err := w.s.AccountsApprove(t.Context(), w.mam, id, w.amselfDecision(t, id, "  "+amselfReason+"‮\n"), true); err != nil {
		t.Fatalf("approver reviews with the exception on and a reason: %v", err)
	}
	r := sod5Request(t, w.s, id)
	if r.Status != "processing" || r.SelfReviewBy == nil || *r.SelfReviewBy != w.mam.ID || r.SelfReviewByName != w.mam.Name {
		t.Fatalf("status %s, self review by %v %q; want processing by %d", r.Status, r.SelfReviewBy, r.SelfReviewByName, w.mam.ID)
	}
	if r.SelfReviewReason != amselfReason || r.SelfReviewAt == nil {
		t.Fatalf("reason %q at %v; want %q and a time", r.SelfReviewReason, r.SelfReviewAt, amselfReason)
	}
	if r.SelfReviewTold {
		t.Fatal("told is set before any notice was queued")
	}
	e := amselfLastAudit(t, w.s, id, "accounts_approve")
	if !strings.Contains(e.Summary, "separation-of-duties exception") || !strings.Contains(e.Summary, amselfReason) {
		t.Fatalf("audit summary %q does not name the exception and the reason", e.Summary)
	}
	if err := w.s.MarkSelfReviewTold(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if !sod5Request(t, w.s, id).SelfReviewTold {
		t.Fatal("MarkSelfReviewTold did not flip told")
	}
}

func TestAMSelfOnRefusesBlankOrShortReason(t *testing.T) {
	w := amselfSetup(t, true)
	id := w.amselfInReview(t)
	for _, reason := range []string{"", "   ", "​‍‌ㅤ", "too short"} {
		err := w.s.AccountsApprove(t.Context(), w.mam, id, w.amselfDecision(t, id, reason), true)
		if !errors.Is(err, ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(MsgSelfReviewReason)) {
			t.Fatalf("reason %q = %v, want the reason refusal", reason, err)
		}
		if _, err := w.s.AccountsSendBackAs(t.Context(), w.mam, id, "Attach the invoice please.", w.rev(t, id), 0, reason, true); !errors.Is(err, ErrValidation) {
			t.Fatalf("send-back with reason %q = %v, want the reason refusal", reason, err)
		}
	}
	if r := sod5Request(t, w.s, id); r.Status != "accounts_review" {
		t.Fatalf("a refused review moved it to %s", r.Status)
	}
}

func TestAMSelfRaisedBySelfIsRefusedEvenWhenOn(t *testing.T) {
	w := amselfSetup(t, true)
	id := w.sod5Approved(t, w.mam, w.mgr, false)
	if err := w.s.AccountsApprove(t.Context(), w.mam, id, w.amselfDecision(t, id, amselfReason), true); !errors.Is(err, ErrOwnReview) {
		t.Fatalf("the requester reviews their own request with the exception on = %v, want ErrOwnReview", err)
	}
	if _, err := w.s.AccountsSendBackAs(t.Context(), w.mam, id, "Attach the invoice please.", w.rev(t, id), 0, amselfReason, true); !errors.Is(err, ErrOwnReview) {
		t.Fatalf("the requester sends back their own request with the exception on = %v, want ErrOwnReview", err)
	}
}

func TestAMSelfReviewerCannotAssignThemselvesToPay(t *testing.T) {
	w := amselfSetup(t, true)
	id := w.amselfInReview(t)
	d := w.amselfDecision(t, id, amselfReason)
	d.AssigneeID = w.mam.ID
	err := w.s.AccountsApprove(t.Context(), w.mam, id, d, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "raised or approved this request") {
		t.Fatalf("self-reviewer assigns themselves to pay = %v, want the raised-or-approved refusal", err)
	}
	if r := sod5Request(t, w.s, id); r.Status != "accounts_review" || r.SelfReviewBy != nil {
		t.Fatalf("refused approval changed it: %s, %v", r.Status, r.SelfReviewBy)
	}
}

func TestAMSelfFlagClearsWhenItGoesBackForReview(t *testing.T) {
	w := amselfSetup(t, true)
	ctx := t.Context()
	id := w.amselfInReview(t)
	if err := w.s.AccountsApprove(ctx, w.mam, id, w.amselfDecision(t, id, amselfReason), true); err != nil {
		t.Fatal(err)
	}
	// The assignee hands it back: it waits for a new Accounts review.
	if _, err := w.s.ReleaseRequest(ctx, w.y, id, "Cannot reach the vendor", true, true); err != nil {
		t.Fatal(err)
	}
	r := sod5Request(t, w.s, id)
	if r.Status != "accounts_review" || r.SelfReviewBy != nil || r.SelfReviewReason != "" || r.SelfReviewAt != nil {
		t.Fatalf("after release: status %s, self review %v %q %v; want cleared", r.Status, r.SelfReviewBy, r.SelfReviewReason, r.SelfReviewAt)
	}
	// Sent back under the exception: the history says so, nothing is kept.
	used, err := w.s.AccountsSendBackAs(ctx, w.mam, id, "Get the corrected invoice first.", w.rev(t, id), 0, amselfReason, true)
	if err != nil || !used {
		t.Fatalf("send-back under the exception = %v, used %v", err, used)
	}
	if e := amselfLastAudit(t, w.s, id, "accounts_return"); !strings.Contains(e.Summary, amselfReason) {
		t.Fatalf("send-back history %q lacks the reason", e.Summary)
	}
	if r := sod5Request(t, w.s, id); r.Status != "pending" || r.SelfReviewBy != nil {
		t.Fatalf("after send-back: %s, %v", r.Status, r.SelfReviewBy)
	}
	// Re-approved, then reviewed by someone who never approved it: no flag.
	if err := w.s.ApproveRequestAtRevision(ctx, w.mam, id, 10000000, "", w.rev(t, id)); err != nil {
		t.Fatal(err)
	}
	if err := w.s.AccountsApprove(ctx, w.admin2, id, w.amselfDecision(t, id, ""), true); err != nil {
		t.Fatal(err)
	}
	if r := sod5Request(t, w.s, id); r.SelfReviewBy != nil || r.SelfReviewReason != "" {
		t.Fatalf("an ordinary review kept the exception: %v %q", r.SelfReviewBy, r.SelfReviewReason)
	}
	// An ordinary review overwrites stale columns rather than keeping them.
	id2 := w.amselfInReview(t)
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET self_review_by=?, self_review_reason='stale' WHERE id=?`, w.mam.ID, id2); err != nil {
		t.Fatal(err)
	}
	if err := w.s.AccountsApprove(ctx, w.admin2, id2, w.amselfDecision(t, id2, ""), true); err != nil {
		t.Fatal(err)
	}
	if r := sod5Request(t, w.s, id2); r.SelfReviewBy != nil || r.SelfReviewReason != "" {
		t.Fatalf("an ordinary review kept stale exception columns: %v %q", r.SelfReviewBy, r.SelfReviewReason)
	}
}

func TestAMSelfReraiseDoesNotCarryIt(t *testing.T) {
	w := amselfSetup(t, true)
	ctx := t.Context()
	id := w.sod5Raise(t, w.acc2, w.mam, false)
	if err := w.s.RejectRequest(ctx, w.mam, id, "Wrong head, raise it again"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET self_review_by=?, self_review_at=CURRENT_TIMESTAMP, self_review_reason=? WHERE id=?`, w.mam.ID, amselfReason, id); err != nil {
		t.Fatal(err)
	}
	copyID, _, err := w.s.ReraiseRequest(ctx, w.acc2, id, w.mam.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if r := sod5Request(t, w.s, copyID); r.SelfReviewBy != nil || r.SelfReviewReason != "" || r.SelfReviewAt != nil {
		t.Fatalf("the re-raised copy carries the exception: %v %q %v", r.SelfReviewBy, r.SelfReviewReason, r.SelfReviewAt)
	}
}

func TestAMSelfPastApproverIsTreatedTheSame(t *testing.T) {
	w := amselfSetup(t, false)
	ctx := t.Context()
	id := w.amselfInReview(t)
	// The approval moved to Manoj afterwards.
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET manager_id=?, approved_by=? WHERE id=?`, w.mgr.ID, w.mgr.ID, id); err != nil {
		t.Fatal(err)
	}
	if err := w.s.AccountsApprove(ctx, w.mam, id, w.amselfDecision(t, id, amselfReason), true); !errors.Is(err, ErrOwnReview) {
		t.Fatalf("past approver, exception off = %v, want ErrOwnReview", err)
	}
	amselfException(t, w.s, w.admin, true)
	if err := w.s.AccountsApprove(ctx, w.mam, id, w.amselfDecision(t, id, "short"), true); !errors.Is(err, ErrValidation) {
		t.Fatalf("past approver, exception on, short reason = %v, want the reason refusal", err)
	}
	if err := w.s.AccountsApprove(ctx, w.mam, id, w.amselfDecision(t, id, amselfReason), true); err != nil {
		t.Fatalf("past approver, exception on, with a reason: %v", err)
	}
	if r := sod5Request(t, w.s, id); r.SelfReviewBy == nil || *r.SelfReviewBy != w.mam.ID {
		t.Fatalf("past approver's review not recorded as the exception: %v", r.SelfReviewBy)
	}
}
