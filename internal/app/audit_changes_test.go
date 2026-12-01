package app

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// auditTextNames stands in for the names one page's lookup read.
var auditTextNames = auditNames{
	"user":    {7: "Asha Rao", 8: "Ravi Iyer"},
	"project": {3: "Head Office"},
	"head":    {5: "Office Rent"},
	"role":    {2: "Manager", 4: "Accounts"},
	"request": {41: "PR-2026-000041"},
}

// Every kind of audit snapshot reads as labelled lines: money in rupees,
// times in local time with zero times left out, ids as names, codes as
// labels, and keys no table knows as their own words with the raw value.
func TestAuditChangesWordsEachEntity(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entry   store.AuditEntry
		want    []string
		notWant []string
	}{
		{
			name: "request update: only changed fields, paise as rupees, ids as the snapshot's names",
			entry: store.AuditEntry{EntityType: "payment_request", Action: "update",
				BeforeJSON: `{"ID":9,"Number":"PR-2026-000009","Status":"pending","Type":"vendor_payment","Amount":1840000,"ManagerID":7,"ManagerName":"Asha Rao","ApprovedAt":null,"SubmittedAt":"0001-01-01T00:00:00Z","CreatedAt":"2026-11-01T04:00:00Z","UpdatedAt":"2026-11-01T04:00:00Z","Urgent":false}`,
				AfterJSON:  `{"ID":9,"Number":"PR-2026-000009","Status":"pending","Type":"vendor_payment","Amount":2150000,"ManagerID":8,"ManagerName":"Ravi Iyer","ApprovedAt":null,"SubmittedAt":"0001-01-01T00:00:00Z","CreatedAt":"2026-11-01T04:00:00Z","UpdatedAt":"2026-11-02T04:00:00Z","Urgent":true}`},
			want:    []string{"Amount: ₹18,400.00 → ₹21,500.00", "Approver: Asha Rao → Ravi Iyer", "Urgent: No → Yes"},
			notWant: []string{"Number", "Status", "Updated", "Manager Name", "ID", "0001"},
		},
		{
			name: "request approve: a status label and a local time",
			entry: store.AuditEntry{EntityType: "payment_request", Action: "approve",
				BeforeJSON: `{"Status":"pending","ApprovedAt":null,"ApprovedBy":null,"ApprovedByName":""}`,
				AfterJSON:  `{"Status":"approved","ApprovedAt":"2026-11-30T04:30:00Z","ApprovedBy":7,"ApprovedByName":"Asha Rao"}`},
			want: []string{"Status: Awaiting approval → Approved — awaiting payment",
				"Approved at: Not set → " + dateText(mustAuditTime(t, "2026-11-30T04:30:00Z")),
				"Approved by: Not set → Asha Rao"},
		},
		{
			name: "request submit map: a create lists set fields, the approver id named by the page lookup",
			entry: store.AuditEntry{EntityType: "payment_request", Action: "submit",
				AfterJSON: `{"number":"PR-2026-000010","type":"reimbursement","amount":1840000,"manager_id":8,"duplicate_override_reason":""}`},
			want:    []string{"Request number: PR-2026-000010", "Type: Reimbursement", "Amount: ₹18,400.00", "Approver: Ravi Iyer"},
			notWant: []string{"duplicate"},
		},
		{
			name: "request process and settle maps",
			entry: store.AuditEntry{EntityType: "payment_request", Action: "settle",
				AfterJSON: `{"status":"completed","payment_id":34,"processing_by":7}`},
			want: []string{"Status: Completed", "Payment: PAY-34", "Reserved by: Asha Rao"},
		},
		{
			name: "accounts approve: nested deductions",
			entry: store.AuditEntry{EntityType: "payment_request", Action: "accounts_approve",
				BeforeJSON: `{"Status":"accounts_review","Deductions":null}`,
				AfterJSON:  `{"Status":"processing","Deductions":[{"Kind":"tds","Section":"194C","Rate":"","Note":"","Amount":50000}]}`},
			want:    []string{"Status: Accounts review → With Accounts", "Deductions 1 › Kind: Not set → TDS", "Deductions 1 › Section: Not set → 194C", "Deductions 1 › Amount: Not set → ₹500.00"},
			notWant: []string{"Rate", "Note"},
		},
		{
			name: "payment create: names from the snapshot or the lookup, mode label, zero time hidden",
			entry: store.AuditEntry{EntityType: "payment", Action: "create",
				AfterJSON: `{"ID":12,"HeadID":5,"ProjectID":0,"Project":"","Head":"","PaidOn":"2026-11-30","Amount":500000,"VendorPayee":"Sundaram","PaymentMode":"neft","EnteredBy":7,"EnteredByName":"Asha Rao","VoidedAt":null,"CreatedAt":"0001-01-01T00:00:00Z","RequestID":41,"Settlement":"settled","Treatment":"budget"}`},
			want:    []string{"Head: Office Rent", "Paid on: 2026-11-30", "Amount: ₹5,000.00", "Paid to: Sundaram", "Payment mode: NEFT", "Entered by: Asha Rao", "Request: PR-2026-000041", "Settlement: Settled"},
			notWant: []string{"Project", "Created", "Voided", "Treatment", "0001"},
		},
		{
			name: "payment void: only what changed",
			entry: store.AuditEntry{EntityType: "payment", Action: "void",
				BeforeJSON: `{"Amount":500000,"VoidReason":"","VoidedBy":null,"VoidedAt":null}`,
				AfterJSON:  `{"Amount":500000,"VoidReason":"Entered twice","VoidedBy":8,"VoidedAt":"2026-11-30T05:00:00Z"}`},
			want:    []string{"Void reason: Not set → Entered twice", "Voided by: Not set → Ravi Iyer", "Voided at: Not set → " + dateText(mustAuditTime(t, "2026-11-30T05:00:00Z"))},
			notWant: []string{"Amount"},
		},
		{
			name: "budget update: the amount in rupees",
			entry: store.AuditEntry{EntityType: "budget", Action: "update",
				BeforeJSON: `{"ID":3,"HeadID":5,"Month":"2026-12","Amount":12345,"CreatedAt":"2026-11-01T04:00:00Z","UpdatedAt":"2026-11-01T04:00:00Z"}`,
				AfterJSON:  `{"ID":3,"HeadID":5,"Month":"2026-12","Amount":0,"CreatedAt":"0001-01-01T00:00:00Z","UpdatedAt":"0001-01-01T00:00:00Z"}`},
			want:    []string{"Amount: ₹123.45 → ₹0.00"},
			notWant: []string{"Head", "Month", "Created"},
		},
		{
			name: "budget release: lines named by their description",
			entry: store.AuditEntry{EntityType: "budget", Action: "update",
				BeforeJSON: `{"HeadID":5,"Month":"2026-12","Amount":500000,"Lines":[{"description":"Cleaning","amount":500000}]}`,
				AfterJSON:  `{"HeadID":5,"Month":"2026-12","Amount":0,"Lines":[{"description":"Cleaning","amount":0}]}`},
			want: []string{"Amount: ₹5,000.00 → ₹0.00", "Budget lines › Cleaning › Amount: ₹5,000.00 → ₹0.00"},
		},
		{
			name: "budget plan: a nested project, head and line",
			entry: store.AuditEntry{EntityType: "budget_month", Action: "update",
				BeforeJSON: `{"month":"2026-12","sourceMonth":"","revision":"abc","exists":true,"locked":false,"projects":[{"id":3,"name":"Head Office","heads":[{"id":5,"name":"Office Rent","lines":[{"description":"Rent","amount":100000}]}]}]}`,
				AfterJSON:  `{"month":"2026-12","sourceMonth":"","revision":"def","exists":true,"locked":false,"projects":[{"id":3,"name":"Head Office","heads":[{"id":5,"name":"Office Rent","lines":[{"description":"Rent","amount":120000},{"description":"Repairs","amount":5000}]}]}]}`},
			want:    []string{"Projects › Head Office › Office Rent › Rent › Amount: ₹1,000.00 → ₹1,200.00", "Projects › Head Office › Office Rent › Repairs › Amount: Not set → ₹50.00"},
			notWant: []string{"Revision", "abc"},
		},
		{
			name: "budget month copy map",
			entry: store.AuditEntry{EntityType: "budget_month", Action: "create",
				AfterJSON: `{"month":"2026-12","source_month":"2026-11","copied_budgets":4}`},
			want: []string{"Month: 2026-12", "Copied from: 2026-11", "Budgets copied: 4"},
		},
		{
			name: "head create: the project id named by the lookup, a 1/0 flag as Yes",
			entry: store.AuditEntry{EntityType: "head", Action: "create",
				AfterJSON: `{"project_id":3,"name":"Office Rent","due_day":"","active":1,"sort_order":0}`},
			want:    []string{"Project: Head Office", "Name: Office Rent", "Active: Yes", "Sort order: 0"},
			notWant: []string{"Due day"},
		},
		{
			name: "project update",
			entry: store.AuditEntry{EntityType: "project", Action: "update",
				BeforeJSON: `{"name":"Head Office","active":1,"sort_order":0}`, AfterJSON: `{"name":"Head Office","active":0,"sort_order":0}`},
			want: []string{"Active: Yes → No"},
		},
		{
			name: "user update: role ids as role names, approver as a person",
			entry: store.AuditEntry{EntityType: "user", Action: "update",
				BeforeJSON: `{"email":"a@example.test","name":"Asha","role":"data_entry","active":true,"role_ids":[2],"default_approver_id":null}`,
				AfterJSON:  `{"email":"a@example.test","name":"Asha","role":"data_entry","active":true,"role_ids":[2,4],"default_approver_id":8,"password_changed":false}`},
			want:    []string{"Roles: Manager → Manager, Accounts", "Default approver: None → Ravi Iyer"},
			notWant: []string{"Email", "Password changed"},
		},
		{
			name: "V-adm-20: an older user row with the same roles reordered, a 0 approver and password_changed false",
			entry: store.AuditEntry{EntityType: "user", Action: "update",
				BeforeJSON: `{"email":"a@example.test","name":"Asha","role":"data_entry","active":true,"role_ids":[2,4],"default_approver_id":8}`,
				AfterJSON:  `{"email":"a@example.test","name":"Asha","role":"data_entry","active":false,"role_ids":[4,2],"default_approver_id":0,"password_changed":false}`},
			want:    []string{"Active: Yes → No", "Default approver: Ravi Iyer → None"},
			notWant: []string{"Roles", "Password changed", "→ 0"},
		},
		{
			name: "decision 25: a corrected email",
			entry: store.AuditEntry{EntityType: "user", Action: "update",
				BeforeJSON: `{"email":"kavita.rao@example.test","name":"Kavitha Rao","active":true,"role_ids":[2],"default_approver_id":null}`,
				AfterJSON:  `{"email":"kavitha.rao@example.test","name":"Kavitha Rao","active":true,"role_ids":[2],"default_approver_id":null}`},
			want: []string{"Email: kavita.rao@example.test → kavitha.rao@example.test"},
		},
		{
			name: "month unlock: each side's own keys",
			entry: store.AuditEntry{EntityType: "month_lock", Action: "unlock",
				BeforeJSON: `{"month":"2026-12"}`, AfterJSON: `{"reason":"Late invoice"}`},
			want:    []string{"Reason: Late invoice", "Month: 2026-12"},
			notWant: []string{"Not set"},
		},
		{
			name: "app setting: the accounts review switch",
			entry: store.AuditEntry{EntityType: "app_setting", Action: "settings",
				BeforeJSON: `{"accounts_review_enabled":"0"}`, AfterJSON: `{"accounts_review_enabled":"1"}`},
			want: []string{"Accounts review: No → Yes"},
		},
		{
			name: "role rename goes through the generic table",
			entry: store.AuditEntry{EntityType: "role", Action: "update",
				BeforeJSON: `{"name":"Clerk","description":""}`, AfterJSON: `{"name":"Senior clerk","description":""}`},
			want: []string{"Name: Clerk → Senior clerk"},
		},
		{
			name:  "delete lists the before values",
			entry: store.AuditEntry{EntityType: "recoverable_category", Action: "delete", BeforeJSON: `{"id":4,"name":"Bid bond"}`},
			want:  []string{"Name: Bid bond"},
		},
		{
			name: "an unknown key keeps its own words and its value",
			entry: store.AuditEntry{EntityType: "payment_request", Action: "update",
				BeforeJSON: `{"Amount":100,"mystery_flag":"blue"}`, AfterJSON: `{"Amount":100,"mystery_flag":"green"}`},
			want: []string{"Mystery Flag: blue → green"},
		},
		{
			name:  "an unknown entity still lists every key",
			entry: store.AuditEntry{EntityType: "mail_outbox", Action: "mail_dismiss", BeforeJSON: `{"to_addr":"x@example.test","attempts":3}`},
			want:  []string{"To Addr: x@example.test", "Attempts: 3"},
		},
		{
			name:  "a malformed snapshot says so",
			entry: store.AuditEntry{EntityType: "payment", Action: "update", BeforeJSON: `{"Amount":`, AfterJSON: `{"Amount":5}`},
			want:  []string{auditUnreadable},
		},
		{
			name:  "a snapshot that is not an object says so",
			entry: store.AuditEntry{EntityType: "payment", Action: "update", AfterJSON: `[1,2]`},
			want:  []string{auditUnreadable},
		},
		{
			name:  "an update with nothing different says so",
			entry: store.AuditEntry{EntityType: "project", Action: "update", BeforeJSON: `{"name":"A"}`, AfterJSON: `{"name":"A"}`},
			want:  []string{"No field values changed."},
		},
		{
			name: "vendor rows use the vendor helper",
			entry: store.AuditEntry{EntityType: "vendor", Action: "update",
				BeforeJSON: `{"audit_version":2,"name":"Supplier","contact_person":"Old"}`, AfterJSON: `{"audit_version":2,"name":"Supplier","contact_person":"New","bank_changed":false}`},
			want: []string{"Contact person: “Old” → “New”"},
		},
		{
			name: "role permission rows use the role helper",
			entry: store.AuditEntry{EntityType: "role", Action: "update",
				BeforeJSON: `{"permissions":[],"data_scopes":{}}`, AfterJSON: `{"permissions":["payment:create"],"data_scopes":{}}`},
			want: []string{"Payments · Create: Not granted → Granted"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := auditChanges(tc.entry, auditTextNames)
			joined := strings.Join(got, "\n")
			for _, w := range tc.want {
				if !slices.Contains(got, w) {
					t.Errorf("missing line %q in:\n%s", w, joined)
				}
			}
			for _, nw := range tc.notWant {
				if strings.Contains(joined, nw) {
					t.Errorf("unexpected %q in:\n%s", nw, joined)
				}
			}
			if strings.Contains(joined, "{") || strings.Contains(joined, `":`) {
				t.Errorf("raw JSON leaked into:\n%s", joined)
			}
		})
	}
	if got := auditChanges(store.AuditEntry{EntityType: "user", Action: "login"}, nil); len(got) != 0 {
		t.Fatalf("a row without snapshots has lines: %q", got)
	}
}

// mustAuditTime parses an RFC 3339 time for an expected line.
func mustAuditTime(t *testing.T, s string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// An id the snapshot does not name is looked up once for the page; one it
// names is not looked up at all.
func TestAuditNameIDsCollectsEachIDOnceAcrossThePage(t *testing.T) {
	var entries []store.AuditEntry
	for i := 0; i < 100; i++ {
		entries = append(entries, store.AuditEntry{EntityType: "user", Action: "update",
			AfterJSON: fmt.Sprintf(`{"default_approver_id":%d,"role_ids":[2,4]}`, 10+i%3)})
	}
	entries = append(entries, store.AuditEntry{EntityType: "payment_request", Action: "update", AfterJSON: `{"ManagerID":7,"ManagerName":"Asha Rao","HeadID":5}`})
	got := auditNameIDs(entries)
	slices.Sort(got["user"])
	if !slices.Equal(got["user"], []int64{10, 11, 12}) || !slices.Equal(got["role"], []int64{2, 4}) || !slices.Equal(got["head"], []int64{5}) || len(got) != 3 {
		t.Fatalf("ids = %v", got)
	}
}

// A backup row shows the backup's folder name, never the server path, both
// for rows written now and for older rows that stored the whole path.
func TestAuditSummaryShowsOnlyTheBackupName(t *testing.T) {
	for _, summary := range []string{"Created backup /opt/fervid-budget/data/backups/backup-20261128-090000", "Created backup backup-20261128-090000"} {
		if got := auditSummary(store.AuditEntry{EntityType: "backup", Summary: summary}); got != "Created backup backup-20261128-090000" {
			t.Fatalf("%q shows as %q", summary, got)
		}
	}
	other := store.AuditEntry{EntityType: "project", Summary: "Created backup /x/y"}
	if got := auditSummary(other); got != other.Summary {
		t.Fatalf("a non-backup row was changed: %q", got)
	}
}

// The audit log reads as sentences: each row lists what changed with names
// for ids, keeps the stored JSON under a closed "Technical details", and a
// backup row names the backup, never the server's folders.
func TestAuditPageShowsReadableChanges(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	approver := s.seedUser("approver@example.test", "Kavita Approver", "Approver12345", "data_entry", "")
	for _, in := range []store.AuditInput{
		{ActorName: "Test Admin", Action: "update", EntityType: "user", Summary: "Updated default approver for Asha",
			After: map[string]any{"default_approver_id": approver.ID}},
		{ActorName: "Test Admin", Action: "update", EntityType: "budget", Summary: "Ops / Rent 2026-12: ₹123.45 → ₹0.00",
			Before: map[string]any{"HeadID": 0, "Month": "2026-12", "Amount": 12345}, After: map[string]any{"HeadID": 0, "Month": "2026-12", "Amount": 0}},
		{ActorName: "Test Admin", Action: "create", EntityType: "backup", Summary: "Created backup /srv/fervid/data/backups/backup-20261128-090000"},
	} {
		if err := s.st.RecordAudit(s.ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	body := s.get("/audit")
	for _, want := range []string{
		"<li>Default approver: Kavita Approver</li>",
		"<li>Amount: ₹123.45 → ₹0.00</li>",
		"<summary>Technical details</summary>",
		"Created backup backup-20261128-090000",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/audit lacks %q", want)
		}
	}
	if strings.Contains(body, "/srv/fervid") {
		t.Fatal("/audit shows the backup's server path")
	}
	if strings.Contains(body, "<details class=\"audit-raw\" open") {
		t.Fatal("technical details start open")
	}
	// The raw snapshot is still there, folded away.
	if !strings.Contains(body, "&#34;default_approver_id&#34;") && !strings.Contains(body, "&quot;default_approver_id&quot;") {
		t.Fatal("the stored JSON is no longer available")
	}
}

// A backup made now records only its folder name.
func TestAuditBackupRowStoresOnlyTheBackupName(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	form := url.Values{"csrf": {s.csrf()}}
	requireStatus(t, s.postForm("/backups", form), http.StatusSeeOther)
	var summary string
	if err := s.st.DB().QueryRow(`SELECT summary FROM audit_log WHERE entity_type='backup'`).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(summary, "Created backup backup-") || strings.ContainsAny(summary, `/\`) {
		t.Fatalf("stored summary = %q, want the folder name alone", summary)
	}
}

// A ledger payment's own trail words its creation, with the head's name.
func TestAuditUnlinkedPaymentTrailIsReadable(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Trail")
	id, err := s.st.CreatePayment(s.ctx, admin, store.PaymentInput{HeadID: headID, PaidOn: "2026-11-12", Amount: 1234500, VendorPayee: "Trail Vendor", PaymentMode: "upi"})
	if err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := s.get(fmt.Sprintf("/payments/%d", id))
	for _, want := range []string{"<li>Head: Rent Trail</li>", "<li>Amount: ₹12,345.00</li>", "<li>Paid to: Trail Vendor</li>", "<summary>Technical details</summary>"} {
		if !strings.Contains(body, want) {
			t.Fatalf("payment trail lacks %q", want)
		}
	}
	if strings.Contains(body, "Before / after") {
		t.Fatal("payment trail still offers the raw Before / after")
	}
}

// A role whose name is "permissions" is still worded by the generic table.
func TestAuditChangesRoleNamedPermissions(t *testing.T) {
	got := auditChanges(store.AuditEntry{EntityType: "role", Action: "create", AfterJSON: `{"id":3,"name":"permissions"}`}, nil)
	if !slices.Equal(got, []string{"Name: permissions"}) {
		t.Fatalf("got %q", got)
	}
}

// False and zero are values, not gaps: a deactivation, an amount set to ₹0
// and a record created inactive or at ₹0 all show (lead review).
func TestAuditChangesKeepsFalseAndZero(t *testing.T) {
	for _, tc := range []struct {
		entry store.AuditEntry
		want  []string
	}{
		{store.AuditEntry{EntityType: "user", Action: "update", BeforeJSON: `{"active":true}`, AfterJSON: `{"active":false}`}, []string{"Active: Yes → No"}},
		{store.AuditEntry{EntityType: "project", Action: "update", BeforeJSON: `{"active":1}`, AfterJSON: `{"active":0}`}, []string{"Active: Yes → No"}},
		{store.AuditEntry{EntityType: "budget", Action: "update", BeforeJSON: `{"Amount":5000}`, AfterJSON: `{"Amount":0}`}, []string{"Amount: ₹50.00 → ₹0.00"}},
		{store.AuditEntry{EntityType: "payment_request", Action: "update", BeforeJSON: `{"ApprovedAmount":null}`, AfterJSON: `{"ApprovedAmount":0}`}, []string{"Approved amount: Not set → ₹0.00"}},
		{store.AuditEntry{EntityType: "user", Action: "create", AfterJSON: `{"name":"Gone","active":false,"role_ids":[]}`}, []string{"Name: Gone", "Active: No"}},
		{store.AuditEntry{EntityType: "project", Action: "create", AfterJSON: `{"name":"Old site","active":0}`}, []string{"Name: Old site", "Active: No"}},
		{store.AuditEntry{EntityType: "budget", Action: "create", AfterJSON: `{"HeadID":5,"Month":"2026-12","Amount":0}`}, []string{"Head: Office Rent", "Month: 2026-12", "Amount: ₹0.00"}},
		{store.AuditEntry{EntityType: "head", Action: "delete", BeforeJSON: `{"name":"Rent","active":0}`}, []string{"Name: Rent", "Active: No"}},
	} {
		got := auditChanges(tc.entry, auditTextNames)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s %s %s → %s: got %q, want %q", tc.entry.EntityType, tc.entry.Action, tc.entry.BeforeJSON, tc.entry.AfterJSON, got, tc.want)
		}
	}
}
