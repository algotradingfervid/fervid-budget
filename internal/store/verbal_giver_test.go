package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Fix round 2, task "verbal": who gave a verbal approval is stored when it is
// given (V-req-01, decision 7), an edit of the budget forgets it (V-req-03,
// decision 8), its giver may dispute it (V-req-04, decision 9), the history
// says what changed (V-req-16), and a reversed verbal pay-out reads as one
// (V-pay-18).

// verbalGiverSetActive deactivates (or reactivates) user uid directly, as an
// administrator's Users screen leaves the row.
func verbalGiverSetActive(t *testing.T, s *Store, uid int64, active bool) {
	t.Helper()
	if _, err := s.DB().Exec(`UPDATE users SET active=? WHERE id=?`, boolInt(active), uid); err != nil {
		t.Fatal(err)
	}
}

// verbalGiverPaidOut is an urgent request the requester recorded a verbal
// approval on and p.accountant took on it through PayOnVerbalApproval.
func verbalGiverPaidOut(t *testing.T, s *Store, p verbalParty, seq int) int64 {
	t.Helper()
	id := advVerbalReady(t, s, p, seq, 500000)
	if err := s.PayOnVerbalApproval(t.Context(), p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	return id
}

// V-req-01: the giver is stored when the verbal approval is recorded and when
// Accounts pays on it, and reassigning the approval to record is refused
// while the giver is active, so the record never names somebody else.
func TestVerbalGiverIsStoredAndTheApprovalCannotMoveAway(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := advVerbalReady(t, s, p, 1, 900000)
	if _, err := s.MarkUrgent(ctx, p.requester, id, "Generator down", &VerbalApproval{How: "phone", On: localDay(0)}, true); err != nil {
		t.Fatal(err)
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.VerbalApproverID == nil || *r.VerbalApproverID != p.manager.ID || r.VerbalApproverName != p.manager.Name {
		t.Fatalf("after MarkUrgent the giver is %v %q, want %d", r.VerbalApproverID, r.VerbalApproverName, p.manager.ID)
	}
	if err := s.PayOnVerbalApproval(ctx, p.accountant, id, true, nil, r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatal(err)
	}
	err = s.ReassignRequest(ctx, p.accountant, id, p.other.ID, "Manav away", true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "only Manav Manager can record it. It cannot be reassigned") {
		t.Fatalf("reassigning a verbal pay-out = %v, want the giver-only refusal", err)
	}
	if r, _ = s.Request(ctx, id); r.ManagerID != p.manager.ID || r.VerbalGiverID() != p.manager.ID {
		t.Fatalf("a refused reassignment moved it: manager %d, giver %d", r.ManagerID, r.VerbalGiverID())
	}
	// Somebody else made approver behind the store's back still may not
	// record it: only the giver records (decision 7).
	if _, err := s.DB().Exec(`UPDATE payment_requests SET manager_id=? WHERE id=?`, p.other.ID, id); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordApproval(ctx, p.other, id, "", r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrForbidden) ||
		!strings.Contains(err.Error(), "Manav Manager gave the verbal approval") {
		t.Fatalf("recording another's verbal approval = %v, want ErrForbidden naming the giver", err)
	}
}

// V-req-01 migration: v59 back-fills the giver from the history, and a verbal
// pay-out whose approval an old reassignment moved goes back to its giver,
// with a history line; a B4 payment's giver is who approved it in the app.
func TestVerbalGiverMigrationBackFillsAndRestores(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	moved := verbalGiverPaidOut(t, s, p, 1)
	pendingVerbal := advVerbalReady(t, s, p, 2, 700000)
	b4 := plantVerbalPaid(t, s, p, 3, localDay(1))
	// The pre-v59 state: no giver stored, and the old reassignment had moved
	// the pay-out's approval to Omar; the B4 row was approved in the app by
	// Omar.
	if _, err := s.DB().Exec(`UPDATE payment_requests SET verbal_approver_id=NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET manager_id=? WHERE id=?`, p.other.ID, moved); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET approved_by=?, approval_recorded_at=approved_at WHERE id=?`, p.other.ID, b4); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`PRAGMA user_version = 56`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id, giver, manager int64
	}{{moved, p.manager.ID, p.manager.ID}, {pendingVerbal, p.manager.ID, p.manager.ID}, {b4, p.other.ID, p.manager.ID}} {
		r, err := s.Request(ctx, c.id)
		if err != nil {
			t.Fatal(err)
		}
		if r.VerbalApproverID == nil || *r.VerbalApproverID != c.giver || r.ManagerID != c.manager {
			t.Fatalf("request %d after v59: giver %v manager %d, want giver %d manager %d", c.id, r.VerbalApproverID, r.ManagerID, c.giver, c.manager)
		}
	}
	action, summary := lastAudit(t, s, moved)
	if action != "verbal_giver_restored" || !strings.Contains(summary, "went back to Manav Manager") || !strings.Contains(summary, "Omar Other") {
		t.Fatalf("history after the restore = %s %q", action, summary)
	}
	// Running it again changes nothing.
	if _, err := s.DB().Exec(`PRAGMA user_version = 56`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}
	var restores int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='verbal_giver_restored'`).Scan(&restores); err != nil || restores != 1 {
		t.Fatalf("restore rows after a re-run = %d, %v; want 1", restores, err)
	}
}

// Decision 8 (V-req-03): moving a phone-approved request to another project
// or head forgets the verbal approval, and the history says so; a change
// that keeps the budget keeps it.
func TestVerbalEditOfTheBudgetForgetsTheVerbalApproval(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*RequestInput, int64)
	}{
		{"head", func(in *RequestInput, other int64) { in.HeadID = other }},
		{"project and head", func(in *RequestInput, other int64) { in.ProjectID, in.HeadID = 0, other }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			s, requester, _, _, id := staleVerbalFixture(t)
			r, err := s.Request(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			var other int64
			if c.name == "head" {
				other, err = s.UpsertHead(ctx, 0, *r.ProjectID, "Machinery hire", "6", true, 2)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				other = seedHead(t, s, "Nashik Highway", "Machinery hire")
			}
			in := requestInputOf(r)
			c.edit(&in, other)
			if in.ProjectID == 0 {
				in.ProjectID = projectOfHead(t, s, other)
			}
			if err := s.UpdateRequest(ctx, requester, id, in); err != nil {
				t.Fatal(err)
			}
			assertNoVerbal(t, s, id)
			if _, summary := lastAudit(t, s, id); !strings.Contains(summary, "The verbal approval from") || !strings.Contains(summary, "no longer stands") {
				t.Fatalf("edit history = %q, want it to say the verbal approval no longer stands", summary)
			}
			thread, err := s.RequestThread(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			var fields []string
			for _, e := range thread {
				if e.Action == "update" {
					for _, ch := range e.Changes {
						fields = append(fields, ch.Field+"="+ch.Was+">"+ch.Now)
					}
				}
			}
			joined := strings.Join(fields, "; ")
			if !strings.Contains(joined, "head=") || !strings.Contains(joined, "verbal_approval=") || !strings.Contains(joined, ">"+verbalVoidedText) {
				t.Fatalf("history changes = %q, want the head and the voided verbal approval", joined)
			}
		})
	}
	t.Run("purpose only keeps it", func(t *testing.T) {
		ctx := context.Background()
		s, requester, _, _, id := staleVerbalFixture(t)
		r, err := s.Request(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		in := requestInputOf(r)
		in.Purpose = r.Purpose + " (with the site photo)"
		if err := s.UpdateRequest(ctx, requester, id, in); err != nil {
			t.Fatal(err)
		}
		if r, _ := s.Request(ctx, id); r.VerbalOn == "" {
			t.Fatal("an edit of the purpose forgot the verbal approval")
		}
	})
}

// V-req-16: the history names vendor, project and head changes.
func TestVerbalThreadDiffNamesVendorProjectAndHead(t *testing.T) {
	before := `{"Vendor":"Sahyadri Earthmovers","Project":"Pune Metro","Head":"Equipment hire","VerbalOn":"","Amount":5400000}`
	after := `{"Vendor":"Kulkarni Associates","Project":"Head Office","Head":"Professional fees","VerbalOn":"","Amount":5400000}`
	got := map[string]string{}
	for _, c := range diffRequestAudit(before, after) {
		got[c.Field] = c.Was + " → " + c.Now
	}
	for field, want := range map[string]string{
		"vendor":  "Sahyadri Earthmovers → Kulkarni Associates",
		"project": "Pune Metro → Head Office",
		"head":    "Equipment hire → Professional fees",
	} {
		if got[field] != want {
			t.Fatalf("change %s = %q, want %q (all: %v)", field, got[field], want, got)
		}
	}
	// A verbal approval that went says so; one kept says nothing.
	v := `{"VerbalOn":"2026-11-18","VerbalHow":"phone","VerbalApproverName":"Anita Desai","ManagerName":"Rajesh Iyer"}`
	gone := `{"VerbalOn":"","VerbalHow":"","VerbalApproverName":"","ManagerName":"Rajesh Iyer"}`
	changes := diffRequestAudit(v, gone)
	if len(changes) != 1 || changes[0].Field != "verbal_approval" || changes[0].Was != "Anita Desai, by phone, 18 Nov 2026" || changes[0].Now != verbalVoidedText {
		t.Fatalf("voided verbal approval changes = %+v", changes)
	}
	if changes := diffRequestAudit(v, v); len(changes) != 0 {
		t.Fatalf("a kept verbal approval reported %+v", changes)
	}
}

// Decision 9 (V-req-04): the giver marks the verbal approval disputed with a
// required note; it leaves their queue, nothing more is paid on it, and a
// release back to approval forgets it, the requester's record included.
func TestVerbalDisputeByTheGiver(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := verbalGiverPaidOut(t, s, p, 1)

	if err := s.DisputeVerbalApproval(ctx, p.manager, id, "   ", true); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), MsgDisputeNoteRequired) {
		t.Fatalf("a blank note = %v, want the note refusal", err)
	}
	if err := s.DisputeVerbalApproval(ctx, p.manager, id, "I was not called", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("without approval:approve = %v, want ErrForbidden", err)
	}
	for _, u := range []User{p.requester, p.accountant, p.other} {
		if err := s.DisputeVerbalApproval(ctx, u, id, "I was not called", true); !errors.Is(err, ErrForbidden) {
			t.Fatalf("%s disputing = %v, want ErrForbidden", u.Name, err)
		}
	}
	if err := s.DisputeVerbalApproval(ctx, p.manager, id, "I was not called‮ about this", true); err != nil {
		t.Fatal(err)
	}
	// Nothing was paid on it, so it is straight back with the giver as an
	// ordinary pending request (b-L02), without the verbal approval, and the
	// dispute stays on record in the bar (a-L02).
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "pending" || r.ProcessingBy != nil || r.ApprovedBy != nil || r.PaidOnVerbal || r.VerbalOn != "" || r.ApprovalToRecord() {
		t.Fatalf("after the dispute: status %s holder %v approved_by %v paid_on_verbal %v verbal %q", r.Status, r.ProcessingBy, r.ApprovedBy, r.PaidOnVerbal, r.VerbalOn)
	}
	if r.VerbalBarAt == nil || r.VerbalBarNote != "I was not called about this" || r.VerbalBarByName != p.manager.Name || r.VerbalPayable() {
		t.Fatalf("after the dispute: bar %v %q by %q payable %v", r.VerbalBarAt, r.VerbalBarNote, r.VerbalBarByName, r.VerbalPayable())
	}
	if action, summary := lastAudit(t, s, id); action != "dispute_verbal" || !strings.Contains(summary, "they say they did not approve it") || !strings.Contains(summary, "back with "+p.manager.Name) {
		t.Fatalf("history = %s %q", action, summary)
	}
	if waiting, err := s.RequestsAwaitingApprover(ctx, p.manager.ID); err != nil || waiting.Total != 1 {
		t.Fatalf("waiting on the giver for an ordinary approval: %v, %v; want 1", waiting, err)
	}
	if err := s.DisputeVerbalApproval(ctx, p.manager, id, "again", true); !errors.Is(err, ErrValidation) {
		t.Fatalf("a second dispute = %v, want ErrValidation", err)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); !errors.Is(err, ErrValidation) {
		t.Fatalf("recording a disputed approval = %v, want ErrValidation", err)
	}
	// Nobody may take it on a verbal approval again, not even one typed in
	// by another accountant (a-L02).
	err = s.PayOnVerbalApproval(ctx, p.accountant, id, true, &VerbalApproval{How: "phone", On: localDay(0)}, r2VerbalRevision(t, s, id), true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "can never be paid on a verbal approval") {
		t.Fatalf("paying on a new verbal approval after the dispute = %v, want the dispute refusal", err)
	}
}

// V-pay-18: a verbal pay-out whose only payment was reversed is read as
// reversed, not as paid.
func TestVerbalPaymentReversedFlag(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, localDay(1))
	if r, _ := s.Request(ctx, id); r.VerbalPaymentReversed {
		t.Fatal("a paid verbal pay-out reads as reversed")
	}
	if _, err := s.DB().Exec(`UPDATE payments SET voided_at=CURRENT_TIMESTAMP, voided_by=?, void_reason='wrong account' WHERE request_id=?`, p.accountant.ID, id); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Request(ctx, id); !r.VerbalPaymentReversed || r.PaidAmount != 0 {
		t.Fatalf("after the reversal: reversed %v paid %d", r.VerbalPaymentReversed, r.PaidAmount)
	}
}
