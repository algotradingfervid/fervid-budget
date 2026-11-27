package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// markUrgentFixture is a pending request raised by Rhea Requester for Manav
// Manager, submitted now. It returns the store, both people and the id.
func markUrgentFixture(t *testing.T, extra requestRow) (*Store, User, User, int64) {
	t.Helper()
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	row := requestRow{
		"number": "PR-2026-000026", "status": "pending", "treatment": "budget", "type": "reimbursement",
		"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(18500000),
		"purpose": "Generator repair", "short_title": "Generator repair", "expense_date": "2026-07-01",
		"vendor_payee": "Rhea Requester", "requester_id": requester.ID, "manager_id": manager.ID,
		"submitted_at": sqlNow,
	}
	for k, v := range extra {
		row[k] = v
	}
	return s, requester, manager, insertRequestRow(t, s, row)
}

func localTodayForMark() string { return time.Now().Format("2006-01-02") }

func latestMarkAudit(t *testing.T, s *Store, id int64) AuditEntry {
	t.Helper()
	rows, err := s.Audit(t.Context(), "payment_request", id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("no audit row for the request")
	}
	return rows[0]
}

func TestMarkUrgentWithoutVerbalMakesARequestUrgent(t *testing.T) {
	ctx := context.Background()
	s, requester, _, id := markUrgentFixture(t, nil)

	wasUrgent, err := s.MarkUrgent(ctx, requester, id, "  Generator down, site stopped ", nil, true)
	if err != nil {
		t.Fatalf("MarkUrgent: %v", err)
	}
	if wasUrgent {
		t.Fatal("wasUrgent = true for a normal request")
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Urgent || r.UrgencyReason != "Generator down, site stopped" {
		t.Fatalf("urgent=%v reason=%q", r.Urgent, r.UrgencyReason)
	}
	if r.VerbalHow != "" || r.VerbalOn != "" || r.VerbalRecordedBy != nil {
		t.Fatalf("verbal fields written without a verbal approval: %q %q %v", r.VerbalHow, r.VerbalOn, r.VerbalRecordedBy)
	}
	a := latestMarkAudit(t, s, id)
	want := "Rhea Requester marked PR-2026-000026 urgent (was normal): Generator down, site stopped."
	if a.Action != "mark_urgent" || a.Summary != want {
		t.Fatalf("audit = %s %q, want mark_urgent %q", a.Action, a.Summary, want)
	}
	if a.BeforeJSON == "" || a.AfterJSON == "" {
		t.Fatal("audit row has no before/after snapshot")
	}
}

func TestMarkUrgentWithVerbalRecordsTheApproval(t *testing.T) {
	ctx := context.Background()
	s, requester, _, id := markUrgentFixture(t, nil)
	day := localTodayForMark()

	wasUrgent, err := s.MarkUrgent(ctx, requester, id, "Generator down", &VerbalApproval{How: "phone", On: day, Note: "  approved on call 10:40 "}, true)

	if err != nil {
		t.Fatalf("MarkUrgent: %v", err)
	}
	if wasUrgent {
		t.Fatal("wasUrgent = true for a normal request")
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Urgent || r.VerbalHow != "phone" || r.VerbalOn != day || r.VerbalNote != "approved on call 10:40" {
		t.Fatalf("saved %+v", r)
	}
	if r.VerbalRecordedBy == nil || *r.VerbalRecordedBy != requester.ID || r.VerbalRecordedByName != "Rhea Requester" {
		t.Fatalf("verbal_recorded_by = %v %q, want the requester", r.VerbalRecordedBy, r.VerbalRecordedByName)
	}
	if r.Status != "pending" || r.PaidOnVerbal || r.VerbalCheckedBy != nil {
		t.Fatalf("marking urgent changed more than it should: status=%s paid_on_verbal=%v checked=%v", r.Status, r.PaidOnVerbal, r.VerbalCheckedBy)
	}
	parsed, _ := time.Parse("2006-01-02", day)
	want := fmt.Sprintf("Rhea Requester marked PR-2026-000026 urgent (was normal): Generator down. Verbal approval from Manav Manager by phone, %s.", parsed.Format("2 Jan 2006"))
	if a := latestMarkAudit(t, s, id); a.Summary != want {
		t.Fatalf("summary = %q, want %q", a.Summary, want)
	}
}

func TestMarkUrgentOnAnUrgentRequestAddsTheVerbalApprovalLater(t *testing.T) {
	ctx := context.Background()
	s, requester, _, id := markUrgentFixture(t, requestRow{"urgent": 1, "urgency_reason": "Generator down"})

	wasUrgent, err := s.MarkUrgent(ctx, requester, id, "Generator down", &VerbalApproval{How: "in_person", On: localTodayForMark()}, true)
	if err != nil {
		t.Fatalf("MarkUrgent: %v", err)
	}
	if !wasUrgent {
		t.Fatal("wasUrgent = false for an urgent request")
	}
	a := latestMarkAudit(t, s, id)
	if strings.Contains(a.Summary, "(was normal)") || !strings.Contains(a.Summary, "(already urgent)") || !strings.Contains(a.Summary, "in person") {
		t.Fatalf("summary = %q", a.Summary)
	}
	// Correcting it writes a fresh audit row.
	if _, err := s.MarkUrgent(ctx, requester, id, "Generator down", &VerbalApproval{How: "message", On: localTodayForMark()}, true); err != nil {
		t.Fatalf("second MarkUrgent: %v", err)
	}
	r, _ := s.Request(ctx, id)
	if r.VerbalHow != "message" {
		t.Fatalf("correction not saved: %q", r.VerbalHow)
	}
	rows, _ := s.Audit(ctx, "payment_request", id, 10)
	if len(rows) != 2 {
		t.Fatalf("audit rows = %d, want 2", len(rows))
	}
}

func TestMarkUrgentChangesTheReasonOfAnUrgentRequest(t *testing.T) {
	ctx := context.Background()
	s, requester, _, id := markUrgentFixture(t, requestRow{"urgent": 1, "urgency_reason": "Generator down"})
	if _, err := s.MarkUrgent(ctx, requester, id, "Generator down, crane idle", nil, true); err != nil {
		t.Fatalf("MarkUrgent: %v", err)
	}
	r, _ := s.Request(ctx, id)
	if r.UrgencyReason != "Generator down, crane idle" {
		t.Fatalf("reason = %q", r.UrgencyReason)
	}
}

func TestMarkUrgentKeepsAnEarlierVerbalApprovalWhenNoneIsGiven(t *testing.T) {
	ctx := context.Background()
	s, requester, _, id := markUrgentFixture(t, nil)
	if _, err := s.MarkUrgent(ctx, requester, id, "Generator down", &VerbalApproval{How: "phone", On: localTodayForMark()}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkUrgent(ctx, requester, id, "Generator down, crane idle", nil, true); err != nil {
		t.Fatal(err)
	}
	r, _ := s.Request(ctx, id)
	if r.VerbalHow != "phone" || r.VerbalOn != localTodayForMark() {
		t.Fatalf("an update without a verbal approval wiped the recorded one: %q %q", r.VerbalHow, r.VerbalOn)
	}
}

func TestMarkUrgentRefusals(t *testing.T) {
	ctx := context.Background()
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	cases := []struct {
		name    string
		extra   requestRow
		setting string // urgency_mode
		actor   string // "requester" (default) or "manager"
		reason  string
		v       *VerbalApproval
		want    error
		says    string
	}{
		{name: "not the requester", actor: "manager", reason: "x", want: ErrForbidden},
		{name: "approved", extra: requestRow{"status": "approved"}, reason: "x", want: ErrValidation, says: "awaiting approval"},
		{name: "returned", extra: requestRow{"status": "returned"}, reason: "x", want: ErrValidation, says: "awaiting approval"},
		{name: "processing", extra: requestRow{"status": "processing"}, reason: "x", want: ErrValidation, says: "awaiting approval"},
		{name: "policy disabled", setting: "disabled", reason: "x", want: ErrValidation, says: "switched off"},
		{name: "reason required", reason: "   ", want: ErrUrgencyReasonRequired},
		{name: "already urgent, nothing new", extra: requestRow{"urgent": 1, "urgency_reason": "Generator down"}, reason: "Generator down", want: ErrValidation, says: "already urgent"},
		{name: "bad how", reason: "x", v: &VerbalApproval{How: "telepathy", On: localTodayForMark()}, want: ErrValidation, says: "how the verbal approval"},
		{name: "future date", reason: "x", v: &VerbalApproval{How: "phone", On: tomorrow}, want: ErrValidation, says: "future"},
		{name: "before submission", extra: requestRow{"submitted_at": "2026-01-10 09:00:00"}, reason: "x", v: &VerbalApproval{How: "phone", On: "2026-01-01"}, want: ErrValidation, says: "before the request was submitted"},
		{name: "note too long", reason: "x", v: &VerbalApproval{How: "phone", On: localTodayForMark(), Note: strings.Repeat("n", MaxVerbalNoteRunes+1)}, want: ErrValidation, says: "500"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, requester, manager, id := markUrgentFixture(t, tc.extra)
			if tc.setting != "" {
				setSetting(t, s, "urgency_mode", tc.setting)
			}
			actor := requester
			if tc.actor == "manager" {
				actor = manager
			}
			before, _ := s.Request(ctx, id)
			_, err := s.MarkUrgent(ctx, actor, id, tc.reason, tc.v, true)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.says != "" && !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("err = %q, want it to say %q", err, tc.says)
			}
			after, _ := s.Request(ctx, id)
			if after.Urgent != before.Urgent || after.VerbalHow != before.VerbalHow || after.UrgencyReason != before.UrgencyReason {
				t.Fatal("a refused MarkUrgent changed the request")
			}
			if rows, _ := s.Audit(ctx, "payment_request", id, 5); len(rows) != 0 {
				t.Fatalf("a refused MarkUrgent wrote %d audit rows", len(rows))
			}
		})
	}
}

func TestMarkUrgentUnknownRequestIsNotFound(t *testing.T) {
	s, requester, _, _ := markUrgentFixture(t, nil)
	if _, err := s.MarkUrgent(context.Background(), requester, 9999, "x", nil, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestMarkUrgentFreePolicyAllowsNoReason(t *testing.T) {
	s, requester, _, id := markUrgentFixture(t, nil)
	setSetting(t, s, "urgency_mode", "free")
	if _, err := s.MarkUrgent(context.Background(), requester, id, "", nil, true); err != nil {
		t.Fatalf("MarkUrgent with no reason under the free policy: %v", err)
	}
	if a := latestMarkAudit(t, s, id); a.Summary != "Rhea Requester marked PR-2026-000026 urgent (was normal)." {
		t.Fatalf("summary = %q", a.Summary)
	}
}

// The day bounds are the server's local days, not UTC's: in a zone ahead of
// UTC, a request submitted "now" was submitted on the local today, and a
// verbal approval dated the local today is neither in the future nor before
// the submission, even while UTC is still on yesterday.
func TestMarkUrgentDayBoundsAreLocalDays(t *testing.T) {
	utcNow := time.Now().UTC()
	secondsIntoDay := utcNow.Hour()*3600 + utcNow.Minute()*60 + utcNow.Second()
	offset := (24*3600 - secondsIntoDay) + 3600 // an hour past local midnight
	restore := time.Local
	time.Local = time.FixedZone("AheadOfUTC", offset)
	defer func() { time.Local = restore }()

	localToday := time.Now().Format("2006-01-02")
	utcToday := time.Now().UTC().Format("2006-01-02")
	if localToday == utcToday {
		t.Fatalf("the zone did not put local ahead of UTC: both %q", localToday)
	}

	s, requester, _, id := markUrgentFixture(t, nil)
	// UTC's today is the local yesterday: before the (local) submission day.
	if _, err := s.MarkUrgent(context.Background(), requester, id, "x", &VerbalApproval{How: "phone", On: utcToday}, true); err == nil ||
		!strings.Contains(err.Error(), "before the request was submitted") {
		t.Fatalf("UTC's day (local yesterday) was not refused as before submission: %v", err)
	}
	if _, err := s.MarkUrgent(context.Background(), requester, id, "x", &VerbalApproval{How: "phone", On: localToday}, true); err != nil {
		t.Fatalf("the local today (%s) was refused while UTC was on %s: %v", localToday, utcToday, err)
	}
}

// MarkUrgent's guarded UPDATE repeats the status it read, so a request that
// left pending (say, withdrawn in another tab) is never marked.
func TestMarkUrgentAfterWithdrawIsRefused(t *testing.T) {
	ctx := context.Background()
	s, requester, _, id := markUrgentFixture(t, nil)
	if err := s.WithdrawRequest(ctx, requester, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkUrgent(ctx, requester, id, "x", nil, true); !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want a validation refusal", err)
	}
}
