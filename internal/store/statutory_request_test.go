package store

import (
	"errors"
	"strings"
	"testing"
)

// statutoryParty is what a statutory request test needs: an Accounts Manager
// (an admin here, who holds request:create_statutory), an approver, and two
// projects each with one head.
type statutoryParty struct {
	am, approver        User
	hqProject, hqHead   int64
	metProject, metHead int64
}

func seedStatutoryParty(t *testing.T, s *Store) statutoryParty {
	t.Helper()
	p := statutoryParty{
		am:       seedUser(t, s, "am@example.com", "Priya Nair", "admin"),
		approver: seedUser(t, s, "md@example.com", "R. Kumar", "admin"),
	}
	p.hqHead = seedHead(t, s, "Headquarters", "Staff costs — statutory")
	p.hqProject = projectOfHead(t, s, p.hqHead)
	p.metHead = seedHead(t, s, "Ridge Metro Phase II", "Site staff")
	p.metProject = projectOfHead(t, s, p.metHead)
	return p
}

// tdsInput is a valid TDS statutory request: outside the budget, no splits.
func (p statutoryParty) tdsInput() RequestInput {
	return RequestInput{
		Treatment: "budget", Type: "statutory", StatutoryCategory: "tds", StatutoryPeriod: "2026-10",
		VendorPayee: "Income Tax Department (TDS)", NeededBy: "2026-11-07", ShortTitle: "TDS for October 2026",
		Amount: 14860000, Purpose: "TDS deducted on vendor payments in October 2026", ManagerID: p.approver.ID,
	}
}

// epfInput is a valid EPF statutory request split across both projects.
func (p statutoryParty) epfInput() RequestInput {
	return RequestInput{
		Treatment: "budget", Type: "statutory", StatutoryCategory: "epf", StatutoryPeriod: "2026-10",
		VendorPayee: "EPFO", NeededBy: "2026-11-15", ShortTitle: "EPF for October 2026",
		Amount: 24600000, Purpose: "EPF for October 2026", ManagerID: p.approver.ID,
		Splits: []Split{
			{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: 6800000},
			{ProjectID: p.metProject, HeadID: p.metHead, Amount: 17800000},
		},
	}
}

func TestValidateStatutory(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := seedStatutoryParty(t, s)
	if _, err := s.DB().ExecContext(ctx, `UPDATE statutory_categories SET active=0 WHERE code='esi'`); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		edit   func(in *RequestInput)
		base   func() RequestInput
		errHas string // "" means accepted
	}{
		{name: "TDS with no project is accepted", base: p.tdsInput},
		{name: "EPF split across two projects is accepted", base: p.epfInput},
		{name: "TDS with posted splits is refused", base: p.tdsInput, edit: func(in *RequestInput) {
			in.Splits = []Split{{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: in.Amount}}
		}, errHas: "outside the budget"},
		{name: "EPF with no splits is refused", base: p.epfInput, edit: func(in *RequestInput) { in.Splits = nil },
			errHas: "at least one project"},
		{name: "EPF lines summing short", base: p.epfInput, edit: func(in *RequestInput) { in.Splits[1].Amount = 16600000 },
			errHas: "The project lines add up to ₹2,34,000.00. They must equal the amount, ₹2,46,000.00. Add ₹12,000.00 to a line, or add another project."},
		{name: "a split head not in its project", base: p.epfInput, edit: func(in *RequestInput) { in.Splits[1].HeadID = p.hqHead },
			errHas: "is not a head of"},
		{name: "bad period", base: p.tdsInput, edit: func(in *RequestInput) { in.StatutoryPeriod = "2026-13" },
			errHas: "period"},
		{name: "income tax takes a financial year", base: p.tdsInput, edit: func(in *RequestInput) {
			in.StatutoryCategory, in.StatutoryPeriod, in.VendorPayee = "income_tax", "FY2026-27-Q3", "Income Tax Department"
		}},
		{name: "penalty above the amount", base: p.tdsInput, edit: func(in *RequestInput) { in.PenaltyAmount = in.Amount + 1 },
			errHas: "Interest or penalty can't be more than the amount."},
		{name: "negative penalty", base: p.tdsInput, edit: func(in *RequestInput) { in.PenaltyAmount = -1 },
			errHas: "negative"},
		{name: "retired category", base: p.epfInput, edit: func(in *RequestInput) { in.StatutoryCategory = "esi" },
			errHas: "retired"},
		{name: "unknown category", base: p.tdsInput, edit: func(in *RequestInput) { in.StatutoryCategory = "vat" },
			errHas: "category"},
		{name: "blank authority", base: p.tdsInput, edit: func(in *RequestInput) { in.VendorPayee = "  " },
			errHas: "authority"},
		{name: "no due date", base: p.tdsInput, edit: func(in *RequestInput) { in.NeededBy = "" },
			errHas: "due"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.base()
			if tc.edit != nil {
				tc.edit(&in)
			}
			// Each accepted case uses its own period so the duplicate warning
			// never interferes with the rule under test.
			if tc.errHas == "" && in.StatutoryCategory != "income_tax" {
				in.StatutoryPeriod = []string{"2025-01", "2025-02", "2025-03", "2025-04", "2025-05", "2025-06", "2025-07", "2025-08", "2025-09", "2025-10", "2025-11", "2025-12", "2024-01", "2024-02"}[i]
			}
			id, err := s.CreateRequest(ctx, p.am, in)
			if tc.errHas == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				got, err := s.Request(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if got.Type != "statutory" || got.StatutoryCategory != in.StatutoryCategory || got.StatutoryPeriod != in.StatutoryPeriod {
					t.Fatalf("stored %+v", got)
				}
				splits, err := s.RequestSplits(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if len(splits) != len(in.Splits) {
					t.Fatalf("stored %d splits, want %d", len(splits), len(in.Splits))
				}
				if len(in.Splits) == 0 && (got.ProjectID != nil || got.HeadID != nil) {
					t.Fatalf("an outside-budget request kept a project or head: %v %v", got.ProjectID, got.HeadID)
				}
				if len(in.Splits) > 0 && (got.HeadID == nil || *got.HeadID != in.Splits[0].HeadID) {
					t.Fatalf("a split request should carry its first line's head for display, got %v", got.HeadID)
				}
				return
			}
			if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), tc.errHas) {
				t.Fatalf("err = %v, want a validation error containing %q", err, tc.errHas)
			}
		})
	}
}

func TestStatutoryRefusedWithoutPermission(t *testing.T) {
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	requester := seedUser(t, s, "req@example.com", "Rhea Requester", "data_entry")
	_, err := s.CreateRequest(t.Context(), requester, p.tdsInput())
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("a requester without request:create_statutory raised a statutory payment: %v", err)
	}
}

// Only the statutory type keeps the statutory columns; every other type has
// them cleared before validation, the same way the other per-type fields are.
func TestScrubClearsStatutoryFieldsOnOtherTypes(t *testing.T) {
	in := scrubFieldsNotOwned(RequestInput{
		Treatment: "budget", Type: "reimbursement", StatutoryCategory: "tds", StatutoryPeriod: "2026-10",
		ChallanRef: "ITNS-1", PenaltyAmount: 500, Splits: []Split{{ProjectID: 1, HeadID: 2, Amount: 3}},
		ProjectID: 1, HeadID: 2,
	})
	if in.StatutoryCategory != "" || in.StatutoryPeriod != "" || in.ChallanRef != "" || in.PenaltyAmount != 0 || in.Splits != nil {
		t.Fatalf("statutory fields survived on a reimbursement: %+v", in)
	}
	if in.ProjectID != 1 || in.HeadID != 2 {
		t.Fatalf("a reimbursement lost its own project or head: %+v", in)
	}
	// A statutory request is charged only through its lines: a posted project,
	// head or vendor is replaced by the first line's, or dropped.
	st := scrubFieldsNotOwned(RequestInput{Treatment: "budget", Type: "statutory", ProjectID: 9, HeadID: 9, VendorID: 9})
	if st.ProjectID != 0 || st.HeadID != 0 || st.VendorID != 0 {
		t.Fatalf("an outside-budget statutory request kept a posted project, head or vendor: %+v", st)
	}
	st = scrubFieldsNotOwned(RequestInput{Treatment: "budget", Type: "statutory", ProjectID: 9, HeadID: 9,
		Splits: []Split{{ProjectID: 4, HeadID: 5, Amount: 1}}})
	if st.ProjectID != 4 || st.HeadID != 5 {
		t.Fatalf("a split statutory request should carry its first line's project and head: %+v", st)
	}
}

func TestStatutoryDuplicateWarning(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := seedStatutoryParty(t, s)
	firstID, err := s.CreateRequest(ctx, p.am, p.tdsInput())
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Request(ctx, firstID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateRequest(ctx, p.am, p.tdsInput())
	var dup *StatutoryDuplicateError
	if !errors.As(err, &dup) || !errors.Is(err, ErrValidation) {
		t.Fatalf("the same TDS period raised twice was not warned about: %v", err)
	}
	want := "TDS for October 2026 was already raised as " + first.Number + ". Give a reason to raise it again."
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("message = %q, want %q", err.Error(), want)
	}
	again := p.tdsInput()
	again.DuplicateReason = "Arrears top-up after the revised return"
	if _, err := s.CreateRequest(ctx, p.am, again); err != nil {
		t.Fatalf("an override reason did not let the arrears top-up through: %v", err)
	}
	// Another period is no duplicate.
	nov := p.tdsInput()
	nov.StatutoryPeriod = "2026-11"
	if _, err := s.CreateRequest(ctx, p.am, nov); err != nil {
		t.Fatalf("November TDS was refused as a duplicate of October: %v", err)
	}
	// For split categories a shared project matters too (V-req-02): EPF for
	// one of the same projects is the same month raised twice for it.
	if _, err := s.CreateRequest(ctx, p.am, p.epfInput()); err != nil {
		t.Fatal(err)
	}
	hqOnly := p.epfInput()
	hqOnly.Splits = hqOnly.Splits[:1]
	hqOnly.Amount = hqOnly.Splits[0].Amount
	if _, err := s.CreateRequest(ctx, p.am, hqOnly); !errors.As(err, &dup) {
		t.Fatalf("EPF for one of the same projects was not warned about: %v", err)
	}
	if _, err := s.CreateRequest(ctx, p.am, p.epfInput()); !errors.As(err, &dup) {
		t.Fatalf("EPF for the same period and projects was not warned about: %v", err)
	}
	// A withdrawn request is not a duplicate.
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='withdrawn' WHERE type='statutory' AND statutory_category='tds' AND statutory_period='2026-10'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(ctx, p.am, p.tdsInput()); err != nil {
		t.Fatalf("a withdrawn TDS request still counted as a duplicate: %v", err)
	}
}

// C13: a statutory request outside the budget has no head, so its approver is
// checked against the global approval grant alone.
func TestStatutoryApproverWithoutHead(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := seedStatutoryParty(t, s)
	plain := seedUser(t, s, "plain@example.com", "Plain Person", "data_entry")
	in := p.tdsInput()
	in.ManagerID = plain.ID
	if _, err := s.CreateRequest(ctx, p.am, in); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "cannot approve") {
		t.Fatalf("an approver without approval:approve was accepted: %v", err)
	}
	grantApprovalPermission(t, s, plain.ID)
	id, err := s.CreateRequest(ctx, p.am, in)
	if err != nil {
		t.Fatalf("an approver holding approval:approve was refused for a head-less request: %v", err)
	}
	if err := s.ApproveRequest(ctx, plain, id, 14860000, ""); err != nil {
		t.Fatalf("the approver could not approve the head-less statutory request: %v", err)
	}
	if got := requestStatus(t, s, id); got != "approved" {
		t.Fatalf("status = %s, want approved", got)
	}
}

// The edit writes the statutory columns and replaces the split lines.
func TestUpdateStatutoryReplacesSplits(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := seedStatutoryParty(t, s)
	id, err := s.CreateRequest(ctx, p.am, p.epfInput())
	if err != nil {
		t.Fatal(err)
	}
	in := p.epfInput()
	in.Amount = 6800000
	in.Splits = in.Splits[:1]
	in.ChallanRef = "TRRN 1234"
	in.PenaltyAmount = 10000
	if err := s.UpdateRequest(ctx, p.am, id, in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.ChallanRef != "TRRN 1234" || got.PenaltyAmount != 10000 || got.Amount != 6800000 {
		t.Fatalf("edit not stored: %+v", got)
	}
	splits, err := s.RequestSplits(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(splits) != 1 || splits[0].HeadID != p.hqHead || splits[0].Amount != 6800000 {
		t.Fatalf("splits after edit = %+v", splits)
	}
}

// A rejected statutory request is re-raised with its statutory fields and
// split lines, validated as a new one.
func TestReraiseStatutoryCopiesSplits(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := seedStatutoryParty(t, s)
	id, err := s.CreateRequest(ctx, p.am, p.epfInput())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='rejected' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	newID, _, err := s.ReraiseRequest(ctx, p.am, id, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Request(ctx, newID)
	if err != nil {
		t.Fatal(err)
	}
	if got.StatutoryCategory != "epf" || got.StatutoryPeriod != "2026-10" {
		t.Fatalf("re-raise lost the statutory fields: %+v", got)
	}
	splits, err := s.RequestSplits(ctx, newID)
	if err != nil {
		t.Fatal(err)
	}
	if len(splits) != 2 {
		t.Fatalf("re-raise copied %d split lines, want 2", len(splits))
	}
}

func TestStatutoryLabels(t *testing.T) {
	for _, c := range []struct{ period, long, short string }{
		{"2026-10", "October 2026", "Oct 2026"},
		{"FY2026-27", "FY 2026-27", "FY 2026-27"},
		{"FY2026-27-Q3", "Q3 FY 2026-27", "Q3 FY 2026-27"},
		{"junk", "junk", "junk"},
	} {
		if got := StatutoryPeriodLabel(c.period, false); got != c.long {
			t.Errorf("long %q = %q, want %q", c.period, got, c.long)
		}
		if got := StatutoryPeriodLabel(c.period, true); got != c.short {
			t.Errorf("short %q = %q, want %q", c.period, got, c.short)
		}
	}
	if StatutoryShortName("tds") != "TDS" || StatutoryShortName("pt") != "Professional tax" || StatutoryShortName("x") != "x" {
		t.Fatal("short names")
	}
}
