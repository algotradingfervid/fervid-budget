package store

import (
	"context"
	"strings"
	"testing"
)

// staleVerbalFixture is a pending urgent request with a verbal approval the
// requester recorded, plus a second approver to reassign or route it to.
func staleVerbalFixture(t *testing.T) (*Store, User, User, User, int64) {
	t.Helper()
	s, requester, manager, id := markUrgentFixture(t, requestRow{
		"urgent": 1, "urgency_reason": "Generator down",
	})
	if _, err := s.DB().Exec(`UPDATE payment_requests SET verbal_how='phone', verbal_on=date('now','localtime'), verbal_note='on call', verbal_recorded_by=? WHERE id=?`, requester.ID, id); err != nil {
		t.Fatal(err)
	}
	other := seedUser(t, s, "other-approver@example.com", "Olga Other", "admin")
	return s, requester, manager, other, id
}

// assertNoVerbal checks the verbal approval is gone and the newest audit row
// carries the clearing in its Before/After snapshots.
func assertNoVerbal(t *testing.T, s *Store, id int64) {
	t.Helper()
	r, err := s.Request(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if r.VerbalHow != "" || r.VerbalOn != "" || r.VerbalNote != "" || r.VerbalRecordedBy != nil {
		t.Fatalf("verbal approval kept: how=%q on=%q note=%q by=%v", r.VerbalHow, r.VerbalOn, r.VerbalNote, r.VerbalRecordedBy)
	}
	a := latestMarkAudit(t, s, id)
	if !strings.Contains(a.BeforeJSON, `"VerbalHow":"phone"`) || !strings.Contains(a.AfterJSON, `"VerbalHow":""`) {
		t.Fatalf("audit %s does not record the cleared verbal approval:\nbefore %s\nafter %s", a.Action, a.BeforeJSON, a.AfterJSON)
	}
}

func TestApprovalToRecordIsFalseWhenCancelled(t *testing.T) {
	r := Request{PaidOnVerbal: true, Status: "processing"}
	if !r.ApprovalToRecord() {
		t.Fatal("processing: ApprovalToRecord() = false, want true")
	}
	r.Status = "cancelled"
	if r.ApprovalToRecord() {
		t.Fatal("cancelled: ApprovalToRecord() = true, want false")
	}
}

func TestReturnClearsTheVerbalApproval(t *testing.T) {
	s, _, manager, _, id := staleVerbalFixture(t)
	if err := s.ReturnRequest(context.Background(), manager, id, "Fix the invoice"); err != nil {
		t.Fatal(err)
	}
	assertNoVerbal(t, s, id)
}

func TestReassignWhilePendingClearsTheVerbalApproval(t *testing.T) {
	s, _, manager, other, id := staleVerbalFixture(t)
	if err := s.ReassignRequest(context.Background(), manager, id, other.ID, "On leave", false); err != nil {
		t.Fatal(err)
	}
	assertNoVerbal(t, s, id)
}

func TestEditClearsTheVerbalApprovalWhenApproverAmountOrUrgencyChange(t *testing.T) {
	cases := map[string]func(in *RequestInput, other User){
		"approver": func(in *RequestInput, other User) { in.ManagerID = other.ID },
		"amount":   func(in *RequestInput, _ User) { in.Amount += 100 },
		"urgent off": func(in *RequestInput, _ User) {
			in.Urgent, in.UrgencyReason = false, ""
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s, requester, _, other, id := staleVerbalFixture(t)
			r, err := s.Request(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			in := requestInputOf(r)
			change(&in, other)
			if err := s.UpdateRequest(context.Background(), requester, id, in); err != nil {
				t.Fatal(err)
			}
			assertNoVerbal(t, s, id)
		})
	}
}

func TestEditKeepsTheVerbalApprovalForOtherChanges(t *testing.T) {
	s, requester, _, _, id := staleVerbalFixture(t)
	r, err := s.Request(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	in := requestInputOf(r)
	in.Purpose = "Generator alternator repair"
	if err := s.UpdateRequest(context.Background(), requester, id, in); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.Request(context.Background(), id); after.VerbalHow != "phone" || after.VerbalOn == "" {
		t.Fatalf("an unrelated edit dropped the verbal approval: %+v", after)
	}
}
