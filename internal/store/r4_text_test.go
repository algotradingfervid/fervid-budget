package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Round 4, task TEXT: names compared with NameKey and checked with IsBlank,
// master names cleaned with CleanLine, the role description limit, and the
// budget-month and expected-return-date ranges (ruling R4-4).

// r4TextReturnDate is an expected return date a year from today: inside the
// range the request form allows (R4-4) whenever the tests run. Fixtures use it
// instead of a literal date, which would fall out of range once it passed.
var r4TextReturnDate = time.Now().AddDate(1, 0, 0).Format("2006-01-02")

// r4TextMixed is a name carrying a bidi override, a tab, a CRLF and BEL.
const r4TextMixed = "Site\u202eTNEMYAP\u202c\tB\r\nC\x07"

// ADM-03: a recoverable category that differs from a stored one only in
// spacing, NBSP, invisible characters or non-ASCII case is refused.
func TestR4TextRecoverableCategoryTwinsRefused(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	if _, err := s.UpsertRecoverableCategory(ctx, admin, 0, "Ärzte Kaution", false, false, true, 7); err != nil {
		t.Fatal(err)
	}
	for _, twin := range []string{"Security  deposit", "Security\u00a0Deposit", "EMD\u200b", "ärzte kaution", "ÄRZTE KAUTION"} {
		if _, err := s.UpsertRecoverableCategory(ctx, admin, 0, twin, false, false, true, 8); !errors.Is(err, ErrDuplicate) {
			t.Errorf("%q: err = %v, want ErrDuplicate", twin, err)
		}
	}
	// Renaming one category onto another's twin is refused too.
	emd := recoverableCategoryID(t, s, "emd")
	if _, err := s.UpsertRecoverableCategory(ctx, admin, emd, "PBG\u200b", true, false, true, 2); !errors.Is(err, ErrDuplicate) {
		t.Errorf("rename onto a twin: err = %v, want ErrDuplicate", err)
	}
}

// Positive control: a distinct name saves, and a category re-saved under its
// own name (in another case) is not its own twin.
func TestR4TextRecoverableCategoryDistinctNameSaves(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	if _, err := s.UpsertRecoverableCategory(ctx, admin, 0, "Security deposit refund", false, true, true, 7); err != nil {
		t.Errorf("a distinct name was refused: %v", err)
	}
	emd := recoverableCategoryID(t, s, "emd")
	if _, err := s.UpsertRecoverableCategory(ctx, admin, emd, "emd", true, false, true, 2); err != nil {
		t.Errorf("re-saving a category under its own name was refused: %v", err)
	}
}

// ADM-08: saving a category that no longer exists is ErrNotFound, not a 500;
// an existing one still saves.
func TestR4TextRecoverableCategoryGoneIsNotFound(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	// "Other" is the deleted row's own name as the stale page still shows it,
	// which another row now has.
	for _, name := range []string{"Ghost", "Other"} {
		if _, err := s.UpsertRecoverableCategory(ctx, admin, 999, name, false, false, true, 1); !errors.Is(err, ErrNotFound) {
			t.Errorf("save of a missing category as %q: err = %v, want ErrNotFound", name, err)
		}
	}
	other := recoverableCategoryID(t, s, "other")
	if _, err := s.UpsertRecoverableCategory(ctx, admin, other, "Other deposits", false, false, true, 6); err != nil {
		t.Errorf("save of an existing category was refused: %v", err)
	}
}

// ADM-03: a role named like an existing one (a second "Admin" with a
// zero-width space, double spaces, non-ASCII case) is refused on create, copy
// and rename.
func TestR4TextRoleTwinsRefused(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	for _, twin := range []string{"Admin\u200b", "Accounts  Manager", "accounts\u00a0manager", "ADMIN"} {
		if _, err := s.CreateRole(ctx, admin, twin, ""); !errors.Is(err, ErrDuplicate) {
			t.Errorf("create %q: err = %v, want ErrDuplicate", twin, err)
		}
	}
	src, err := s.CreateRole(ctx, admin, "Ärzte Prüfer", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CopyRole(ctx, admin, src, "ärzte prüfer\u200b"); !errors.Is(err, ErrDuplicate) {
		t.Errorf("copy onto a twin: err = %v, want ErrDuplicate", err)
	}
	other, err := s.CreateRole(ctx, admin, "Site Clerk", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRole(ctx, admin, other, "ÄRZTE PRÜFER", ""); !errors.Is(err, ErrDuplicate) {
		t.Errorf("rename onto a twin: err = %v, want ErrDuplicate", err)
	}
	if err := s.SaveRole(ctx, admin, other, "Admin\u2060", "", nil, nil); !errors.Is(err, ErrDuplicate) {
		t.Errorf("save as a second Admin: err = %v, want ErrDuplicate", err)
	}
}

// Positive control: distinct role names save, and a role re-saved under its
// own name is not its own twin.
func TestR4TextRoleDistinctNameSaves(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	id, err := s.CreateRole(ctx, admin, "Site Clerk", "Raises site requests")
	if err != nil {
		t.Fatalf("a distinct role name was refused: %v", err)
	}
	if _, err := s.CopyRole(ctx, admin, id, "Site Clerk North"); err != nil {
		t.Errorf("a distinct copy name was refused: %v", err)
	}
	if err := s.UpdateRole(ctx, admin, id, "Site Clerk", "New description"); err != nil {
		t.Errorf("re-saving a role under its own name was refused: %v", err)
	}
}

// ADM-09: a role description is at most 500 characters, on create and on
// save; exactly 500 (Indian script, CRLF counted once) is accepted.
func TestR4TextRoleDescriptionLimit(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	long := strings.Repeat("क", MaxRoleDescriptionRunes+1)
	if _, err := s.CreateRole(ctx, admin, "Big Desc", long); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "500 characters") {
		t.Errorf("create with %d characters: err = %v, want the 500-character refusal", MaxRoleDescriptionRunes+1, err)
	}
	fits := strings.Repeat("क", MaxRoleDescriptionRunes-2) + "\r\n" + "क"
	id, err := s.CreateRole(ctx, admin, "Big Desc", fits)
	if err != nil {
		t.Fatalf("a 500-character description was refused: %v", err)
	}
	if err := s.SaveRole(ctx, admin, id, "Big Desc", long, nil, nil); !errors.Is(err, ErrValidation) {
		t.Errorf("save with %d characters: err = %v, want ErrValidation", MaxRoleDescriptionRunes+1, err)
	}
	if err := s.UpdateRole(ctx, admin, id, "Big Desc", "Short again"); err != nil {
		t.Errorf("a short description was refused: %v", err)
	}
}

// A copy carries the source's description, so one stored over the limit
// before R4-4 is refused rather than copied; a source within it copies.
func TestR4TextCopyRoleChecksStoredDescription(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	src, err := s.CreateRole(ctx, admin, "Old Role", "short")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE roles SET description=? WHERE id=?`, strings.Repeat("d", MaxRoleDescriptionRunes+1), src); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CopyRole(ctx, admin, src, "Old Role Copy"); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "500 characters") {
		t.Errorf("copy of an over-long description: err = %v, want the 500-character refusal", err)
	}
	var n int
	if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM roles WHERE name='Old Role Copy'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the refused copy left %d roles (%v)", n, err)
	}
	if err := s.UpdateRole(ctx, admin, src, "Old Role", strings.Repeat("d", MaxRoleDescriptionRunes)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CopyRole(ctx, admin, src, "Old Role Copy"); err != nil {
		t.Errorf("copy of a 500-character description was refused: %v", err)
	}
}

// ADM-04: a user name of invisible characters alone is blank; a real name
// saves.
func TestR4TextUserNameInvisibleIsBlank(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	for _, name := range []string{"\u200b\u200b", "\u2060\ufeff", "\u200d"} {
		if _, err := s.CreateUser(ctx, "blank@example.com", name, "x", "data_entry", true); !errors.Is(err, ErrValidation) {
			t.Errorf("name %q: err = %v, want ErrValidation", name, err)
		}
	}
	id, err := s.CreateUser(ctx, "rani@example.com", "Rani", "x", "data_entry", true)
	if err != nil {
		t.Fatalf("a real name was refused: %v", err)
	}
	if err := s.UpdateUser(ctx, id, "\u200b", "data_entry", true, ""); !errors.Is(err, ErrValidation) {
		t.Errorf("rename to invisible characters: err = %v, want ErrValidation", err)
	}
}

// INP-07: project, head and vendor display names are stored without control,
// line-break or bidi characters, and keep ZWJ in Indian-script names.
func TestR4TextMasterNamesAreCleaned(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	pid, err := s.UpsertProject(ctx, 0, r4TextMixed, true, 1, admin)
	if err != nil {
		t.Fatal(err)
	}
	hid, err := s.UpsertHead(ctx, 0, pid, r4TextMixed, "", true, 1, admin)
	if err != nil {
		t.Fatal(err)
	}
	in := validVendorInput()
	in.DisplayName = r4TextMixed
	vid, err := s.CreateVendor(ctx, admin, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		what, query string
		id          int64
	}{
		{"project", `SELECT name FROM projects WHERE id=?`, pid},
		{"head", `SELECT name FROM heads WHERE id=?`, hid},
		{"vendor display name", `SELECT display_name FROM vendors WHERE id=?`, vid},
	} {
		var got string
		if err := s.DB().QueryRowContext(ctx, q.query, q.id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != "SiteTNEMYAP B C" {
			t.Errorf("%s stored as %q, want %q", q.what, got, "SiteTNEMYAP B C")
		}
	}
	// Joiners spell words and stay; a name of invisible characters is blank.
	if _, err := s.UpsertProject(ctx, pid, "क्\u200dष Site", true, 1, admin); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := s.DB().QueryRowContext(ctx, `SELECT name FROM projects WHERE id=?`, pid).Scan(&got); err != nil || got != "क्\u200dष Site" {
		t.Errorf("project with ZWJ stored as %q (%v)", got, err)
	}
	if _, err := s.UpsertProject(ctx, 0, "\u202e\x07", true, 2, admin); !errors.Is(err, ErrValidation) {
		t.Errorf("project of control characters: err = %v, want ErrValidation", err)
	}
}

// INP-06: the budget planner refuses a new project or head whose name is
// invisible characters only, and stores a real new name cleaned.
func TestR4TextPlannerNewNamesNotBlank(t *testing.T) {
	s, u, _ := plannerFixture(t)
	ctx := t.Context()
	lines := []PlanLine{{Description: "x", Amount: 100}}
	plan := BudgetPlan{Month: "2026-09", Projects: []PlanProject{{Name: "\u200b", Heads: []PlanHead{{Name: "Rent", Lines: lines}}}}}
	if err := s.SaveBudgetPlan(ctx, u, plan, false); !errors.Is(err, ErrValidation) {
		t.Errorf("invisible new project: err = %v, want ErrValidation", err)
	}
	plan.Projects[0].Name = "New Site"
	plan.Projects[0].Heads[0].Name = "\u2060\u200b"
	if err := s.SaveBudgetPlan(ctx, u, plan, false); !errors.Is(err, ErrValidation) {
		t.Errorf("invisible new head: err = %v, want ErrValidation", err)
	}
	var n int
	if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE name='New Site'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a refused plan left %d projects (%v)", n, err)
	}
	// Positive control: real names save, cleaned.
	plan.Projects[0].Name = "New\tSite\u202e"
	plan.Projects[0].Heads[0].Name = "Rent\r\nDeposit"
	if err := s.SaveBudgetPlan(ctx, u, plan, false); err != nil {
		t.Fatalf("a plan with real new names was refused: %v", err)
	}
	var head string
	if err := s.DB().QueryRowContext(ctx, `SELECT h.name FROM heads h JOIN projects p ON p.id=h.project_id WHERE p.name='New Site'`).Scan(&head); err != nil || head != "Rent Deposit" {
		t.Errorf("new head stored as %q (%v), want %q under project %q", head, err, "Rent Deposit", "New Site")
	}
}

// INP-09: budget months run from 2000-01 to five years ahead, on the budgets
// screen, a new month plan and the planner.
func TestR4TextBudgetMonthRange(t *testing.T) {
	s, u, plan := plannerFixture(t)
	ctx := t.Context()
	hid := plan.Projects[0].Heads[0].ID
	now := time.Now()
	last := now.AddDate(5, 0, 0).Format("2006-01")
	beyond := now.AddDate(5, 1, 0).Format("2006-01")
	for _, month := range []string{"0001-01", "1999-12", "9999-12", beyond} {
		if err := draftSetBudgets(s, ctx, u, month, []BudgetInput{{HeadID: hid, Amount: 100}}); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "January 2000") {
			t.Errorf("SetBudgets %s: err = %v, want the month-range refusal", month, err)
		}
		if err := s.CreateMonthPlan(ctx, u, month, ""); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "January 2000") {
			t.Errorf("CreateMonthPlan %s: err = %v, want the month-range refusal", month, err)
		}
		p := plan
		p.Month = month
		if err := s.SaveBudgetPlan(ctx, u, p, false); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "January 2000") {
			t.Errorf("SaveBudgetPlan %s: err = %v, want the month-range refusal", month, err)
		}
	}
	var n int
	if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM budget_months`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("refused months left %d budget_months rows (%v)", n, err)
	}
	// Positive controls: both ends of the range.
	if err := draftSetBudgets(s, ctx, u, "2000-01", []BudgetInput{{HeadID: hid, Amount: 100}}); err != nil {
		t.Errorf("SetBudgets 2000-01 was refused: %v", err)
	}
	if err := s.CreateMonthPlan(ctx, u, last, ""); err != nil {
		t.Errorf("CreateMonthPlan %s was refused: %v", last, err)
	}
	p := plan
	p.Month = now.Format("2006-01")
	if err := s.SaveBudgetPlan(ctx, u, p, false); err != nil {
		t.Errorf("SaveBudgetPlan this month was refused: %v", err)
	}
}

// INP-03: a recoverable's expected return date runs from today to five years
// ahead, refused on its own field.
func TestR4TextExpectedReturnDateRange(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	now := time.Now()
	advance := func(date string) RequestInput {
		in := r2ReqinInput(manager.ID, head)
		in.Type, in.Treatment, in.RecoverableCategory = "recoverable", "recoverable", "other"
		in.ExpectedReturnDate, in.RepaymentNotes, in.ExpenseDate = date, "Refunded on exit", ""
		in.VendorPayee = "Ravi Traders"
		return in
	}
	for _, date := range []string{"0001-01-01", "1900-02-28", "9999-12-31", now.AddDate(0, 0, -1).Format("2006-01-02"), now.AddDate(5, 0, 1).Format("2006-01-02")} {
		_, err := s.CreateRequest(ctx, requester, advance(date))
		var dr DateRangeError
		if !errors.As(err, &dr) || dr.Field != "expected_return" {
			t.Errorf("expected return %s: err = %v, want a DateRangeError on expected_return", date, err)
		}
	}
	for _, date := range []string{now.Format("2006-01-02"), now.AddDate(5, 0, 0).Format("2006-01-02")} {
		if _, err := s.CreateRequest(ctx, requester, advance(date)); err != nil {
			t.Errorf("expected return %s was refused: %v", date, err)
		}
	}
}

// A re-raise copies a return date the requester cannot correct first, so a
// passed one is allowed then, as the required-by date is; the five-year
// ceiling still applies.
func TestR4TextExpectedReturnDateReraiseAllowance(t *testing.T) {
	now := time.Now()
	in := RequestInput{ExpectedReturnDate: now.AddDate(0, -1, 0).Format("2006-01-02")}
	if err := validateRequestDates(in, now, true); err != nil {
		t.Errorf("re-raise with a passed return date: %v", err)
	}
	if err := validateRequestDates(in, now, false); err == nil {
		t.Error("new request with a passed return date was accepted")
	}
	in.ExpectedReturnDate = "9999-12-31"
	if err := validateRequestDates(in, now, true); err == nil {
		t.Error("re-raise with a return date in 9999 was accepted")
	}
}
