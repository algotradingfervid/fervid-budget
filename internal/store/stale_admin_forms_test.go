package store

import (
	"errors"
	"testing"
	"time"
)

// V-bud-01 / V-adm-14 (ruling R4-3): the Budgets screen, Configuration,
// Email delivery, each notification rule and each recoverable or statutory
// category row carry the revision they were drawn at. A save from an older
// form is refused, writes nothing and audits nothing; a save at the current
// revision goes through.

// staleAuditCount is how many audit rows there are.
func staleAuditCount(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// staleWantRefused fails unless err is a StaleRevisionError.
func staleWantRefused(t *testing.T, what string, err error) {
	t.Helper()
	var stale StaleRevisionError
	if !errors.As(err, &stale) {
		t.Fatalf("%s from an old form = %v, want StaleRevisionError", what, err)
	}
}

func TestStaleBudgetsSaveFromAnOldScreenIsRefused(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	priya, cement := seedActorAndHead(t, s)
	kiran := seedUser(t, s, "kiran@example.com", "Kiran", "admin")
	rent := seedHead(t, s, "Head Office", "Office rent")
	month := time.Now().Format("2006-01")
	if err := draftSetBudgets(s, ctx, priya, month, []BudgetInput{{HeadID: cement, Amount: 2500000_00}, {HeadID: rent, Amount: 300000_00}}); err != nil {
		t.Fatal(err)
	}
	drawn, err := s.BudgetsRevision(ctx, month)
	if err != nil {
		t.Fatal(err)
	}
	// Kiran changes Cement on his page; Priya's page still shows the old amount.
	if err := s.SetBudgetsAtRevision(ctx, kiran, month, drawn, []BudgetInput{{HeadID: cement, Amount: 3000000_00}, {HeadID: rent, Amount: 300000_00}}); err != nil {
		t.Fatalf("a save from a current screen was refused: %v", err)
	}
	audits := staleAuditCount(t, s)
	err = s.SetBudgetsAtRevision(ctx, priya, month, drawn, []BudgetInput{{HeadID: cement, Amount: 2500000_00}, {HeadID: rent, Amount: 375000_00}})
	staleWantRefused(t, "the budgets save", err)
	if got := budgetAmount(t, s, cement, month); got != 3000000_00 {
		t.Errorf("Cement = %d after a refused save, want Kiran's 3000000_00", got)
	}
	if got := budgetAmount(t, s, rent, month); got != 300000_00 {
		t.Errorf("Office rent = %d after a refused save, want 300000_00 (nothing written)", got)
	}
	if got := staleAuditCount(t, s); got != audits {
		t.Errorf("a refused save wrote %d audit rows", got-audits)
	}
	// Reloaded, her save goes through.
	fresh, err := s.BudgetsRevision(ctx, month)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetBudgetsAtRevision(ctx, priya, month, fresh, []BudgetInput{{HeadID: cement, Amount: 3000000_00}, {HeadID: rent, Amount: 375000_00}}); err != nil {
		t.Fatalf("a save from the reloaded screen was refused: %v", err)
	}
	// The missed change is in the audit log after the mark, with who made it.
	changes, err := s.ChangesSince(ctx, 1, 0, "budget")
	if err != nil || len(changes) == 0 {
		t.Fatalf("ChangesSince = %v, %v", changes, err)
	}
}

// budgetAmount is a head's stored budget for month, 0 when none.
func budgetAmount(t *testing.T, s *Store, headID int64, month string) int64 {
	t.Helper()
	var n int64
	if err := s.DB().QueryRow(`SELECT COALESCE((SELECT amount FROM budgets WHERE head_id=? AND month=?),0)`, headID, month).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStaleConfigurationSaveFromAnOldScreenIsRefused(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	priya, _ := seedActorAndHead(t, s)
	kiran := seedUser(t, s, "kiran@example.com", "Kiran", "admin")
	keys := []string{"payment_modes", "reminder_repeat_days"}
	if err := s.SetAppSettings(ctx, priya, map[string]string{"payment_modes": "NEFT, RTGS, UPI, Cheque", "reminder_repeat_days": "2"}); err != nil {
		t.Fatal(err)
	}
	drawn, err := s.SettingsRevision(ctx, keys)
	if err != nil {
		t.Fatal(err)
	}
	// A setting outside the form does not make it stale.
	if err := s.SetAccountsReviewEnabled(ctx, priya, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAppSettingsAtRevision(ctx, kiran, map[string]string{"payment_modes": "NEFT, RTGS, UPI, Cheque, DD", "reminder_repeat_days": "2"}, keys, drawn); err != nil {
		t.Fatalf("a save from a current screen was refused: %v", err)
	}
	audits := staleAuditCount(t, s)
	err = s.SetAppSettingsAtRevision(ctx, priya, map[string]string{"payment_modes": "NEFT, RTGS, UPI, Cheque", "reminder_repeat_days": "4"}, keys, drawn)
	staleWantRefused(t, "the configuration save", err)
	if got, _ := s.AppSetting(ctx, "payment_modes"); got != "NEFT, RTGS, UPI, Cheque, DD" {
		t.Errorf("payment modes = %q after a refused save, want Kiran's", got)
	}
	if got, _ := s.AppSetting(ctx, "reminder_repeat_days"); got != "2" {
		t.Errorf("repeat days = %q after a refused save, want 2 (nothing written)", got)
	}
	if got := staleAuditCount(t, s); got != audits {
		t.Errorf("a refused save wrote %d audit rows", got-audits)
	}
}

func TestStaleMailSettingsSaveFromAnOldFormIsRefused(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin, _ := seedActorAndHead(t, s)
	drawn, err := s.SettingsRevision(ctx, MailSettingKeys)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMailSettingsAtRevision(ctx, admin, MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "no@reply.test"}, drawn); err != nil {
		t.Fatalf("a save from a current form was refused: %v", err)
	}
	audits := staleAuditCount(t, s)
	err = s.SetMailSettingsAtRevision(ctx, admin, MailSettings{SMTPHost: "", SMTPFromName: "Budget"}, drawn)
	staleWantRefused(t, "the email delivery save", err)
	if got, _ := s.GetMailSettings(ctx); got.SMTPHost != "smtp.example.test" || got.SMTPFromName != "" {
		t.Errorf("mail settings after a refused save = %+v", got)
	}
	if got := staleAuditCount(t, s); got != audits {
		t.Errorf("a refused save wrote %d audit rows", got-audits)
	}
}

func TestStaleNotificationRuleSaveFromAnOldSheetIsRefused(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin, _ := seedActorAndHead(t, s)
	was, err := s.NotificationSetting(ctx, "request_submitted")
	if err != nil {
		t.Fatal(err)
	}
	first := was
	first.SubjectTemplate = "Kiran's subject {{number}}"
	if err := s.SetNotificationSettingAtRevision(ctx, admin, first, was.Revision); err != nil {
		t.Fatalf("a save from a current sheet was refused: %v", err)
	}
	audits := staleAuditCount(t, s)
	second := was
	second.IncludeManager = !was.IncludeManager
	staleWantRefused(t, "the rule save", s.SetNotificationSettingAtRevision(ctx, admin, second, was.Revision))
	if got, _ := s.NotificationSetting(ctx, "request_submitted"); got.SubjectTemplate != first.SubjectTemplate || got.IncludeManager != was.IncludeManager {
		t.Errorf("rule after a refused save = %+v", got)
	}
	if got := staleAuditCount(t, s); got != audits {
		t.Errorf("a refused save wrote %d audit rows", got-audits)
	}
}

func TestStaleCategoryRowSaveFromAnOldRowIsRefused(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	admin, _ := seedActorAndHead(t, s)
	id, err := s.UpsertRecoverableCategory(ctx, admin, 0, "Site deposit", true, false, true, 3)
	if err != nil {
		t.Fatal(err)
	}
	cats, err := s.ListRecoverableCategoriesWithUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var drawn string
	for _, c := range cats {
		if c.ID == id {
			drawn = c.Revision
		}
	}
	if _, err := s.UpsertRecoverableCategoryAtRevision(ctx, admin, id, drawn, "Site deposit", true, true, true, 3); err != nil {
		t.Fatalf("a save from a current row was refused: %v", err)
	}
	audits := staleAuditCount(t, s)
	_, err = s.UpsertRecoverableCategoryAtRevision(ctx, admin, id, drawn, "Site deposit", true, false, false, 3)
	staleWantRefused(t, "the recoverable category save", err)

	stat, err := s.ListStatutoryCategories(ctx, false)
	if err != nil || len(stat) == 0 {
		t.Fatalf("statutory categories = %v, %v", stat, err)
	}
	c := stat[0]
	if _, err := s.UpsertStatutoryCategoryAtRevision(ctx, admin, c.ID, c.Revision, c.Name, "New authority", c.Active, c.SortOrder); err != nil {
		t.Fatalf("a save from a current row was refused: %v", err)
	}
	audits++
	_, err = s.UpsertStatutoryCategoryAtRevision(ctx, admin, c.ID, c.Revision, c.Name, c.DefaultAuthority, !c.Active, c.SortOrder)
	staleWantRefused(t, "the statutory category save", err)
	if got := staleAuditCount(t, s); got != audits {
		t.Errorf("refused saves wrote %d audit rows", got-audits)
	}
}
