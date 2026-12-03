package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// v21's seven payment_requests columns, exactly as the CR-01 spec names them:
// {declared type, NOT NULL, default}.
var verbalColumns = map[string]struct {
	ctype   string
	notNull bool
	dflt    string // "" means no default
}{
	"verbal_how":           {"TEXT", true, "''"},
	"verbal_on":            {"TEXT", false, ""},
	"verbal_note":          {"TEXT", true, "''"},
	"verbal_recorded_by":   {"INTEGER", false, ""},
	"verbal_checked_by":    {"INTEGER", false, ""},
	"paid_on_verbal":       {"INTEGER", true, "0"},
	"approval_recorded_at": {"TIMESTAMP", false, ""},
}

func TestMigrationV21AddsTheVerbalApprovalColumns(t *testing.T) {
	s := newTestStore(t)
	rows, err := s.DB().Query(`PRAGMA table_info(payment_requests)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt *string
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		want, ok := verbalColumns[name]
		if !ok {
			continue
		}
		seen[name] = true
		gotDefault := ""
		if dflt != nil {
			gotDefault = *dflt
		}
		if ctype != want.ctype || (notnull == 1) != want.notNull || gotDefault != want.dflt {
			t.Fatalf("column %s = %s notnull=%d default=%q, want %s notnull=%v default=%q",
				name, ctype, notnull, gotDefault, want.ctype, want.notNull, want.dflt)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(verbalColumns) {
		t.Fatalf("found verbal columns %v, want all %d", seen, len(verbalColumns))
	}
}

// systemRoleID returns the id of a seeded system role by name.
func systemRoleID(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	var id int64
	if err := s.DB().QueryRow(`SELECT id FROM roles WHERE is_system=1 AND lower(name)=lower(?)`, name).Scan(&id); err != nil {
		t.Fatalf("system role %q: %v", name, err)
	}
	return id
}

func TestMigrationV21GrantsPayVerbalToAccountsAndAdmin(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	payVerbal := Grant{"payment", "pay_verbal"}
	if !ValidGrant(payVerbal.Resource, payVerbal.Action) {
		t.Fatal("payment:pay_verbal is not in the permission vocabulary")
	}
	for _, role := range []string{"Accounts", "Admin"} {
		grants, _, err := s.RolePermissions(ctx, systemRoleID(t, s, role))
		if err != nil {
			t.Fatal(err)
		}
		if !hasGrant(grants, payVerbal) {
			t.Fatalf("fresh %s role lacks payment:pay_verbal", role)
		}
	}
	for _, role := range []string{"Requester", "Manager"} {
		grants, _, err := s.RolePermissions(ctx, systemRoleID(t, s, role))
		if err != nil {
			t.Fatal(err)
		}
		if hasGrant(grants, payVerbal) {
			t.Fatalf("%s role was given payment:pay_verbal", role)
		}
	}
}

// v21 on an installed v20 database: the grants and the two rules are absent,
// an administrator has edited the Accounts role. Re-running restores what v21
// owns and leaves everything else alone, and a further re-run changes nothing.
func TestMigrationV21UpgradesAnInstalledDatabaseIdempotently(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	accounts := systemRoleID(t, s, "Accounts")
	admin := systemRoleID(t, s, "Admin")

	if _, err := s.DB().Exec(`DELETE FROM role_permissions WHERE resource='payment' AND action='pay_verbal'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`DELETE FROM role_permissions WHERE role_id=? AND resource='payment' AND action='void'`, accounts); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`DELETE FROM notification_settings WHERE event IN ('request_verbal_approval','approval_to_record')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`PRAGMA user_version = 20`); err != nil {
		t.Fatal(err)
	}
	for run := 0; run < 2; run++ {
		if err := migrate(s.DB()); err != nil {
			t.Fatalf("migrate run %d: %v", run, err)
		}
		if _, err := s.DB().Exec(`PRAGMA user_version = 20`); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}

	for _, roleID := range []int64{accounts, admin} {
		grants, _, err := s.RolePermissions(ctx, roleID)
		if err != nil {
			t.Fatal(err)
		}
		if !hasGrant(grants, Grant{"payment", "pay_verbal"}) {
			t.Fatalf("role %d lacks payment:pay_verbal after v21", roleID)
		}
		if roleID == accounts && hasGrant(grants, Grant{"payment", "void"}) {
			t.Fatal("v21 reset the administrator's removal of payment:void from Accounts")
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM role_permissions WHERE resource='payment' AND action='pay_verbal'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("pay_verbal grant rows = %d, want 2 (Accounts, Admin)", n)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM notification_settings WHERE event IN ('request_verbal_approval','approval_to_record')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("verbal notification rows = %d, want 2", n)
	}
}

func TestMigrationV21SeedsTheTwoVerbalApprovalRules(t *testing.T) {
	s := newTestStore(t)
	var maxEarlier int
	if err := s.DB().QueryRow(`SELECT MAX(sort_order) FROM notification_settings
		WHERE event NOT IN ('request_verbal_approval','approval_to_record',
		  'accounts_review_needed','request_assigned','request_sent_back','reminder_accounts_review','request_hold_answered','reminder_approval_to_record','payment_balance_closed','payment_balance_payable','payment_reversed','vendor_bank_changed','verbal_approval_disputed','request_withdrawn_verbal',
		  'payment_installment_paid','accounts_review_balance','payment_reversed_accounts',
		  'request_comment','approval_moved_away','approval_reassigned_requester','verbal_approval_lapsed',
		  'payment_reversed_review','reservation_moved_away','accounts_review_exception_used')`).Scan(&maxEarlier); err != nil {
		t.Fatal(err)
	}
	if maxEarlier != 23 {
		t.Fatalf("highest sort_order before v21 = %d, want 23 (v11's last)", maxEarlier)
	}
	want := []struct {
		event, label, audience string
		flags                  [3]bool // requester, manager, accounts
		order                  int
	}{
		{"request_verbal_approval", "Verbal approval recorded", "Approver + Accounts group", [3]bool{false, true, true}, 24},
		{"approval_to_record", "Paid on verbal approval — approval to record", "Approver + requester", [3]bool{true, true, false}, 25},
	}
	for _, w := range want {
		var label, audience, subject, body string
		var email, req, mgr, acct, order int
		if err := s.DB().QueryRow(`SELECT label,audience,email_enabled,include_requester,include_manager,include_accounts,subject_template,body_template,sort_order
			FROM notification_settings WHERE event=?`, w.event).
			Scan(&label, &audience, &email, &req, &mgr, &acct, &subject, &body, &order); err != nil {
			t.Fatalf("event %q missing: %v", w.event, err)
		}
		if label != w.label || audience != w.audience {
			t.Fatalf("event %q label/audience = %q / %q, want %q / %q", w.event, label, audience, w.label, w.audience)
		}
		if got := [3]bool{req == 1, mgr == 1, acct == 1}; got != w.flags {
			t.Fatalf("event %q flags = %v, want %v", w.event, got, w.flags)
		}
		if order != w.order {
			t.Fatalf("event %q sort_order = %d, want %d", w.event, order, w.order)
		}
		if email != 0 {
			t.Fatalf("event %q ships with email on; email is opt-in", w.event)
		}
		if body == "" {
			t.Fatalf("event %q has an empty body", w.event)
		}
		for _, m := range seededTokenPattern.FindAllStringSubmatch(subject+body, -1) {
			if key := strings.TrimSpace(m[1]); !notifyTokenVocabulary[key] {
				t.Fatalf("event %q uses unknown token %q", w.event, key)
			}
		}
	}
	var subject string
	if err := s.DB().QueryRow(`SELECT subject_template FROM notification_settings WHERE event='request_verbal_approval'`).Scan(&subject); err != nil {
		t.Fatal(err)
	}
	if subject != "URGENT: {{number}} can be paid on a verbal approval — {{amount}} to {{payee}}" {
		t.Fatalf("request_verbal_approval subject = %q", subject)
	}
	if err := s.DB().QueryRow(`SELECT subject_template FROM notification_settings WHERE event='approval_to_record'`).Scan(&subject); err != nil {
		t.Fatal(err)
	}
	if subject != "{{number}} is being paid on your verbal approval — record your approval" {
		t.Fatalf("approval_to_record subject = %q", subject)
	}
}

func TestScanRequestRoundTripsTheVerbalApprovalFields(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	accountant, requester, managerID, headID := seedRequestParty(t, s)

	plain := seedApprovedRequest(t, s, 1, requester.ID, managerID, headID, 1000, 1000)
	got, err := s.Request(ctx, plain)
	if err != nil {
		t.Fatal(err)
	}
	if got.VerbalHow != "" || got.VerbalOn != "" || got.VerbalNote != "" || got.VerbalRecordedBy != nil ||
		got.VerbalRecordedByName != "" || got.VerbalCheckedBy != nil || got.VerbalCheckedByName != "" ||
		got.PaidOnVerbal || got.ApprovalRecordedAt != nil || got.ApprovalToRecord() {
		t.Fatalf("a request with no verbal approval scanned as %+v", got)
	}

	verbal := insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000002", "status": "processing", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": 5000,
		"purpose": "Generator", "vendor_payee": "Shakti Power", "requester_id": requester.ID, "manager_id": managerID,
		"urgent": 1, "approved_amount": 5000, "approved_by": managerID, "approved_at": sqlNow,
		"verbal_how": "phone", "verbal_on": "2026-11-18", "verbal_note": "approved on call",
		"verbal_recorded_by": requester.ID, "verbal_checked_by": accountant.ID, "paid_on_verbal": 1,
	})
	got, err = s.Request(ctx, verbal)
	if err != nil {
		t.Fatal(err)
	}
	if got.VerbalHow != "phone" || got.VerbalOn != "2026-11-18" || got.VerbalNote != "approved on call" {
		t.Fatalf("verbal fields = %q %q %q", got.VerbalHow, got.VerbalOn, got.VerbalNote)
	}
	if got.VerbalRecordedBy == nil || *got.VerbalRecordedBy != requester.ID || got.VerbalRecordedByName != requester.Name {
		t.Fatalf("recorded by = %v %q, want %d %q", got.VerbalRecordedBy, got.VerbalRecordedByName, requester.ID, requester.Name)
	}
	if got.VerbalCheckedBy == nil || *got.VerbalCheckedBy != accountant.ID || got.VerbalCheckedByName != accountant.Name {
		t.Fatalf("checked by = %v %q, want %d %q", got.VerbalCheckedBy, got.VerbalCheckedByName, accountant.ID, accountant.Name)
	}
	if !got.PaidOnVerbal || got.ApprovalRecordedAt != nil || !got.ApprovalToRecord() {
		t.Fatalf("paid_on_verbal=%v recorded_at=%v ApprovalToRecord=%v, want true nil true",
			got.PaidOnVerbal, got.ApprovalRecordedAt, got.ApprovalToRecord())
	}

	if _, err := s.DB().Exec(`UPDATE payment_requests SET approval_recorded_at=CURRENT_TIMESTAMP WHERE id=?`, verbal); err != nil {
		t.Fatal(err)
	}
	got, err = s.Request(ctx, verbal)
	if err != nil {
		t.Fatal(err)
	}
	if got.ApprovalRecordedAt == nil || time.Since(*got.ApprovalRecordedAt) > time.Hour || got.ApprovalToRecord() {
		t.Fatalf("after recording: recorded_at=%v ApprovalToRecord=%v", got.ApprovalRecordedAt, got.ApprovalToRecord())
	}

	// The list readers share requestSelect, so they read the new columns too.
	set, err := s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeAll, ViewerID: accountant.ID, Status: "processing"})
	if err != nil {
		t.Fatal(err)
	}
	list := append(set.Available, set.Unavailable...)
	if len(list) != 1 || !list[0].PaidOnVerbal || list[0].VerbalCheckedByName != accountant.Name {
		t.Fatalf("accounts queue rows = %+v", list)
	}
}

func TestValidateVerbalApproval(t *testing.T) {
	const submitted, today = "2026-11-10", "2026-11-18"
	cases := []struct {
		name    string
		in      VerbalApproval
		wantErr string // "" means valid
		want    VerbalApproval
	}{
		{"phone today", VerbalApproval{How: "phone", On: today}, "", VerbalApproval{How: "phone", On: today}},
		{"in person on submit day", VerbalApproval{How: "in_person", On: submitted}, "", VerbalApproval{How: "in_person", On: submitted}},
		{"message, note trimmed", VerbalApproval{How: "message", On: "2026-11-12", Note: "  ok on whatsapp \n"}, "", VerbalApproval{How: "message", On: "2026-11-12", Note: "ok on whatsapp"}},
		{"note of exactly 500 runes", VerbalApproval{How: "phone", On: today, Note: strings.Repeat("₹", 500)}, "", VerbalApproval{How: "phone", On: today, Note: strings.Repeat("₹", 500)}},
		{"no how", VerbalApproval{On: today}, "how", VerbalApproval{}},
		{"unknown how", VerbalApproval{How: "email", On: today}, "how", VerbalApproval{}},
		{"no date", VerbalApproval{How: "phone"}, "date", VerbalApproval{}},
		{"not a date", VerbalApproval{How: "phone", On: "18/11/2026"}, "date", VerbalApproval{}},
		{"impossible date", VerbalApproval{How: "phone", On: "2026-02-30"}, "date", VerbalApproval{}},
		{"future", VerbalApproval{How: "phone", On: "2026-11-19"}, "future", VerbalApproval{}},
		{"before submission", VerbalApproval{How: "phone", On: "2026-11-09"}, "before", VerbalApproval{}},
		{"note too long", VerbalApproval{How: "phone", On: today, Note: strings.Repeat("a", 501)}, "500", VerbalApproval{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := validateVerbalApproval(c.in, submitted, today)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got != c.want {
					t.Fatalf("got %+v, want %+v", got, c.want)
				}
				return
			}
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			if !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("err = %q, want it to mention %q", err, c.wantErr)
			}
		})
	}
}
