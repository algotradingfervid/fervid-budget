package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// QUA-01: the vendor History tab shows each change in the app's local time,
// as /audit does, not the stored UTC value in Go's debug format.
func TestR4VendorHistoryShowsLocalTime(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	id := s.seedVendor(store.VendorInput{Name: "QUA Timestamp Vendor", VendorType: "company", Status: "active"})
	stored := time.Date(2026, 11, 29, 19, 0, 33, 0, time.UTC)
	if _, err := s.st.DB().Exec(`UPDATE audit_log SET created_at=? WHERE entity_type='vendor' AND entity_id=?`,
		stored.Format("2006-01-02 15:04:05"), id); err != nil {
		t.Fatal(err)
	}
	body := s.get(fmt.Sprintf("/vendors/%d/history", id))
	want := `<td data-label="When">` + stored.Local().Format("2006-01-02 15:04") + `</td>`
	if !strings.Contains(body, want) {
		t.Fatalf("history page lacks %q", want)
	}
	mustNotContain(t, "history page", body, "UTC", "+0000")
}

// QUA-01's bug class on the Backups screen: admin.html prints the "Created"
// cell as {{.CreatedAt}}, which is safe only because backupRows has already
// turned the manifest's UTC time into local text. Pin that.
func TestR4VendorBackupCreatedIsLocalTime(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	stored := time.Date(2026, 11, 29, 19, 0, 33, 0, time.UTC)
	manifest := `{"created_at":"` + stored.Format(time.RFC3339) + `"}`
	if err := os.WriteFile(filepath.Join(dir, "b", "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.cfg.BackupDir = dir
	got := a.backupRows([]string{"b"})[0].CreatedAt
	if want := stored.Local().Format("02 Jan 2006, 15:04 MST"); got != want {
		t.Fatalf("backup Created = %q, want local time %q", got, want)
	}
}

// QUA-02, ruling R4-10: the list's "Paid this year" and its footer total only
// the payments the reader's payment rule reaches, as the vendor's Payments tab
// does. A reader with payment scope all and request scope assigned doesn't
// see a payment against a request routed to someone else.
func TestR4VendorListPaidFollowsThePaymentRule(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("R4 vendor paid")
	auditor := s.seedProbeUser("aud@example.test", "Vendor Auditor", "AuditorPass1234", "Vendor Auditor",
		[]store.Grant{{Resource: "vendor", Action: "view"}, {Resource: "payment", Action: "view"}, {Resource: "request", Action: "view"}},
		[]store.ScopeGrant{{Resource: "payment", Scope: "all"}, {Resource: "request", Scope: "assigned"}})
	for i, p := range []struct {
		managerID, amount int64
		vendor            string
	}{{admin.ID, 300000, "Hidden Route Vendor"}, {auditor.ID, 200000, "Own Route Vendor"}} {
		reqID, vendorID := s.seedVendorRequest(i+1, admin.ID, p.managerID, headID, p.amount, p.vendor)
		if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,vendor_id,request_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?,?,?)`,
			headID, vendorID, reqID, time.Now().Format("2006-01-02"), p.amount, p.vendor, admin.ID); err != nil {
			t.Fatal(err)
		}
	}

	viewer := newAppTestClient(t, s)
	viewer.login(auditor.Email, "AuditorPass1234")
	page := responseBody(t, viewer.request("GET", "/vendors", nil, ""))
	foot := r2VendorsFooter(t, page)
	mustContain(t, "auditor footer", foot, `data-label="Paid this year">₹2,000.00<`)
	mustNotContain(t, "auditor page", page, "₹3,000.00")

	// Positive control: the admin's rule reaches the payment.
	s.loginAdmin()
	foot = r2VendorsFooter(t, responseBody(t, s.request("GET", "/vendors", nil, "")))
	mustContain(t, "admin footer", foot, `data-label="Paid this year">₹5,000.00<`)
}
