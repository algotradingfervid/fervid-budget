package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestValidateDeductions(t *testing.T) {
	cases := []struct {
		name  string
		gross int64
		ds    []Deduction
		ok    bool
		msg   string // a substring the error must carry
	}{
		{"empty list", 10000000, nil, true, ""},
		{"one tds line", 10000000, []Deduction{{Kind: "tds", Section: "194C", Rate: "2", Amount: 200000}}, true, ""},
		{"every kind", 10000000, []Deduction{{Kind: "tds", Amount: 1}, {Kind: "tcs", Amount: 1}, {Kind: "gst", Amount: 1}, {Kind: "other", Amount: 1, Note: "retention"}}, true, ""},
		{"unknown kind", 10000000, []Deduction{{Kind: "cess", Amount: 100}}, false, ""},
		{"blank kind", 10000000, []Deduction{{Amount: 100}}, false, ""},
		{"zero amount", 10000000, []Deduction{{Kind: "tds", Amount: 0}}, false, ""},
		{"negative amount", 10000000, []Deduction{{Kind: "tds", Amount: -5}}, false, ""},
		{"sum equal to gross", 10000000, []Deduction{{Kind: "tds", Amount: 4000000}, {Kind: "gst", Amount: 6000000}}, false, "The deductions leave nothing to transfer."},
		{"sum above gross", 10000000, []Deduction{{Kind: "tds", Amount: 10000001}}, false, "The deductions leave nothing to transfer."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateDeductions(c.gross, c.ds)
			if c.ok {
				if err != nil {
					t.Fatalf("want ok, got %v", err)
				}
				return
			}
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("want ErrValidation, got %v", err)
			}
			if c.msg != "" && !strings.Contains(err.Error(), c.msg) {
				t.Fatalf("error = %q, want it to say %q", err, c.msg)
			}
		})
	}
	if got := DeductionsTotal([]Deduction{{Kind: "tds", Amount: 200000}, {Kind: "gst", Amount: 50000}}); got != 250000 {
		t.Fatalf("DeductionsTotal = %d, want 250000", got)
	}
	if got := DeductionsTotal(nil); got != 0 {
		t.Fatalf("DeductionsTotal(nil) = %d", got)
	}
}

func TestValidPeriod(t *testing.T) {
	cases := []struct {
		kind, period string
		ok           bool
	}{
		{"month", "2026-10", true},
		{"month", "2026-01", true},
		{"month", "2026-12", true},
		{"month", "2026-13", false},
		{"month", "2026-00", false},
		{"month", "2026-1", false},
		{"month", "FY2026-27", false},
		{"month", "", false},
		{"quarter_or_fy", "FY2026-27-Q3", true},
		{"quarter_or_fy", "FY2026-27-Q1", true},
		{"quarter_or_fy", "FY2026-27-Q5", false},
		{"quarter_or_fy", "FY2026-27", true},
		{"quarter_or_fy", "FY2026-28", false},
		{"quarter_or_fy", "FY2099-00", true},
		{"quarter_or_fy", "2026-10", false},
		{"quarter_or_fy", "FY26-27", false},
		{"unknown", "2026-10", false},
	}
	for _, c := range cases {
		if got := ValidPeriod(c.kind, c.period); got != c.ok {
			t.Errorf("ValidPeriod(%q, %q) = %v, want %v", c.kind, c.period, got, c.ok)
		}
	}
}

func TestPaymentBankAmount(t *testing.T) {
	p := Payment{Amount: 10000000, DeductionsTotal: 200000}
	if got := p.BankAmount(); got != 9800000 {
		t.Fatalf("BankAmount = %d, want 9800000", got)
	}
	if got := (Payment{Amount: 5000}).BankAmount(); got != 5000 {
		t.Fatalf("BankAmount with no deductions = %d, want 5000", got)
	}
}

// The new request columns, the joined reviewer and assigner names, the
// deduction and split lines and a payment's deductions_total all read back.
func TestScanRequestRoundTripsNewFields(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, managerID, headID := seedRequestParty(t, s)
	am := seedUser(t, s, "am@example.com", "Priya Nair", "data_entry")
	id := seedApprovedRequest(t, s, 1, requester.ID, managerID, headID, 10000000, 10000000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, accounts_reviewed_by=?, accounts_reviewed_at='2026-11-02 10:00:00',
		assigned_by=?, assign_note='Pay before Friday', statutory_category='epf', statutory_period='2026-10', challan_ref='CH-1', penalty_amount=1500,
		pre_cancel_status='accounts_review' WHERE id=?`, acc.ID, am.ID, am.ID, id); err != nil {
		t.Fatal(err)
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.AccountsReviewedBy == nil || *r.AccountsReviewedBy != am.ID || r.AccountsReviewedByName != "Priya Nair" || r.AccountsReviewedAt == "" {
		t.Fatalf("reviewed = %v %q %q", r.AccountsReviewedBy, r.AccountsReviewedByName, r.AccountsReviewedAt)
	}
	if r.AssignedBy == nil || *r.AssignedBy != am.ID || r.AssignedByName != "Priya Nair" || r.AssignNote != "Pay before Friday" {
		t.Fatalf("assigned = %v %q %q", r.AssignedBy, r.AssignedByName, r.AssignNote)
	}
	if r.StatutoryCategory != "epf" || r.StatutoryPeriod != "2026-10" || r.ChallanRef != "CH-1" || r.PenaltyAmount != 1500 {
		t.Fatalf("statutory = %q %q %q %d", r.StatutoryCategory, r.StatutoryPeriod, r.ChallanRef, r.PenaltyAmount)
	}
	// A request nobody reviewed reads empty values.
	other := seedApprovedRequest(t, s, 2, requester.ID, managerID, headID, 5000, 5000)
	o, err := s.Request(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	if o.AccountsReviewedBy != nil || o.AssignedBy != nil || o.AssignedByName != "" || o.AccountsReviewedAt != "" || o.PenaltyAmount != 0 {
		t.Fatalf("unreviewed request reads %+v", o)
	}

	// Deduction lines, in sort order.
	for i, d := range []struct {
		kind, section, rate, note string
		amount                    int64
	}{{"gst", "", "", "GST-TDS", 50000}, {"tds", "194C", "2", "", 200000}} {
		if _, err := s.DB().Exec(`INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order) VALUES(?,?,?,?,?,?,?)`,
			id, d.kind, d.section, d.rate, d.amount, d.note, 2-i); err != nil {
			t.Fatal(err)
		}
	}
	ds, err := s.RequestDeductions(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	want := []Deduction{{Kind: "tds", Section: "194C", Rate: "2", Amount: 200000}, {Kind: "gst", Note: "GST-TDS", Amount: 50000}}
	if len(ds) != 2 || ds[0] != want[0] || ds[1] != want[1] {
		t.Fatalf("RequestDeductions = %+v, want %+v", ds, want)
	}
	if none, err := s.RequestDeductions(ctx, other); err != nil || len(none) != 0 {
		t.Fatalf("RequestDeductions(none) = %+v, %v", none, err)
	}

	// Split lines with their names.
	projectID := projectOfHead(t, s, headID)
	if _, err := s.DB().Exec(`INSERT INTO request_splits(request_id,project_id,head_id,amount,sort_order) VALUES(?,?,?,?,1)`, id, projectID, headID, 8200000); err != nil {
		t.Fatal(err)
	}
	splits, err := s.RequestSplits(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(splits) != 1 || splits[0] != (Split{ProjectID: projectID, HeadID: headID, Amount: 8200000, ProjectName: "Operations", HeadName: "Rent"}) {
		t.Fatalf("RequestSplits = %+v", splits)
	}

	// A payment's deductions_total and lines.
	res, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement,deductions_total) VALUES(?,?,?,?,?,?,?,?)`,
		headID, "2026-11-03", 10000000, "Acme Landlord", acc.ID, id, "settled", 200000)
	if err != nil {
		t.Fatal(err)
	}
	payID, _ := res.LastInsertId()
	if _, err := s.DB().Exec(`INSERT INTO payment_deductions(payment_id,kind,section,rate,amount,note) VALUES(?,?,?,?,?,?)`, payID, "tds", "194C", "2", 200000, ""); err != nil {
		t.Fatal(err)
	}
	p, err := s.Payment(ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if p.DeductionsTotal != 200000 || p.BankAmount() != 9800000 {
		t.Fatalf("payment deductions_total = %d, bank = %d", p.DeductionsTotal, p.BankAmount())
	}
	pds, err := s.PaymentDeductions(ctx, payID)
	if err != nil || len(pds) != 1 || pds[0] != (Deduction{Kind: "tds", Section: "194C", Rate: "2", Amount: 200000}) {
		t.Fatalf("PaymentDeductions = %+v, %v", pds, err)
	}
}
