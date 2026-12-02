package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// V-bud-01 / V-adm-14 (ruling R4-3): a save from an admin form drawn before
// someone else changed what it shows is refused with a sentence naming who
// changed what, the form is drawn again with the typed values, and nothing
// is written.

// staleHidden is the value of the hidden input name in the first form of
// body after marker (a form's action or id).
func staleHidden(t *testing.T, body, marker, name string) string {
	t.Helper()
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatalf("no %q on the page", marker)
	}
	m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(body[i:])
	if m == nil || m[1] == "" || m[1] == "0" {
		t.Fatalf("no %s after %q", name, marker)
	}
	return m[1]
}

// staleOtherAdmin is a second administrator, Kiran Rao, whose change makes
// the first admin's page stale.
func staleOtherAdmin(t *testing.T, s *appTestServer) store.User {
	t.Helper()
	id, err := s.st.CreateUser(s.ctx, "kiran@example.com", "Kiran Rao", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	return store.User{ID: id, Name: "Kiran Rao"}
}

// staleWantRefusal checks a refused stale save: 400, the sentence parts and
// the typed values on the page drawn again.
func staleWantRefusal(t *testing.T, resp *http.Response, want ...string) {
	t.Helper()
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	for _, w := range append(want, "Nothing was saved", "reload the page") {
		if i := strings.Index(body, "since you opened"); i > 0 && testing.Verbose() {
			t.Logf("refusal: …%s", body[max(0, i-60):min(len(body), i+300)])
		}
		if !strings.Contains(body, w) {
			t.Errorf("the refused page does not show %q", w)
		}
	}
}

func TestStaleBudgetsPageIsRefusedNamingTheChange(t *testing.T) {
	s := newAppTestServer(t)
	actor, cement := s.seedHead("StaleCement")
	_, rent := s.seedHead("StaleRent")
	for id, amount := range map[int64]int64{cement: 2500000_00, rent: 300000_00} {
		if err := draftSetBudget(s.st, s.ctx, actor, id, "2026-04", amount); err != nil {
			t.Fatal(err)
		}
	}
	kiran := staleOtherAdmin(t, s)
	s.loginAdmin()
	page := s.get("/budgets?month=2026-04")
	revision := staleHidden(t, page, `action="/budgets"`, "revision")
	seen := staleHidden(t, page, `action="/budgets"`, "seen")
	if err := draftSetBudget(s.st, s.ctx, kiran, cement, "2026-04", 3000000_00); err != nil {
		t.Fatal(err)
	}
	resp := s.postForm("/budgets", url.Values{"month": {"2026-04"}, "revision": {revision}, "seen": {seen},
		fmt.Sprintf("budget_%d", cement): {"2500000.00"}, fmt.Sprintf("budget_%d", rent): {"375000"}})
	staleWantRefusal(t, resp, "These budgets changed since you opened them",
		"Kiran Rao changed Operations StaleCement / Rent StaleCement from ₹25,00,000.00 to ₹30,00,000.00",
		`value="375000"`)
	for id, want := range map[int64]int64{cement: 3000000_00, rent: 300000_00} {
		if b, err := s.st.Budget(s.ctx, id, "2026-04"); err != nil || b.Amount != want {
			t.Errorf("head %d budget = %+v, %v after a refused save, want %d", id, b, err, want)
		}
	}
}

func TestStaleConfigurationPageIsRefusedNamingTheChange(t *testing.T) {
	s := newAppTestServer(t)
	kiran := staleOtherAdmin(t, s)
	s.loginAdmin()
	page := s.get("/configuration")
	form := url.Values{"revision": {staleHidden(t, page, `action="/configuration"`, "revision")},
		"seen": {staleHidden(t, page, `action="/configuration"`, "seen")}}
	// The form as drawn, with one field changed: everything else posts back.
	settings, err := s.st.AppSettings(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range configKeys() {
		if settings[key] == "1" {
			form.Set(key, "on")
		} else if settings[key] != "0" {
			form.Set(key, settings[key])
		}
	}
	form.Set("reminder_repeat_days", "4")
	if err := s.st.SetAppSetting(s.ctx, kiran, "payment_modes", "NEFT, RTGS, UPI, Cheque, DD"); err != nil {
		t.Fatal(err)
	}
	staleWantRefusal(t, s.postForm("/configuration", form), "The configuration changed since you opened it",
		"Kiran Rao changed “Payment modes offered”", `value="4"`)
	if got, _ := s.st.AppSetting(s.ctx, "payment_modes"); got != "NEFT, RTGS, UPI, Cheque, DD" {
		t.Errorf("payment modes = %q after a refused save, want Kiran's", got)
	}
	if got, _ := s.st.AppSetting(s.ctx, "reminder_repeat_days"); got == "4" {
		t.Error("a refused save wrote the repeat days")
	}
}

func TestStaleEmailSettingsAndRuleSheetAreRefusedNamingTheChange(t *testing.T) {
	s := newAppTestServer(t)
	kiran := staleOtherAdmin(t, s)
	s.loginAdmin()
	page := s.get("/admin/notifications")
	mailRev := staleHidden(t, page, `action="/admin/notifications/smtp"`, "revision")
	seen := staleHidden(t, page, `action="/admin/notifications/smtp"`, "seen")
	ruleRev := staleHidden(t, page, `action="/admin/notifications/events/request_submitted"`, "revision")
	rule, err := s.st.NotificationSetting(s.ctx, "request_submitted")
	if err != nil {
		t.Fatal(err)
	}

	if err := s.st.SetMailSettings(s.ctx, s.admin(), store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromName: "Kiran's sender"}); err != nil {
		t.Fatal(err)
	}
	staleWantRefusal(t, s.postForm("/admin/notifications/smtp", url.Values{"revision": {mailRev}, "seen": {seen},
		"smtp_host": {""}, "smtp_from_name": {"Priya's sender"}}),
		"The email delivery settings changed since you opened them", "changed “SMTP host”, “Port” and “From name”", `value="Priya's sender"`)
	if got, _ := s.st.GetMailSettings(s.ctx); got.SMTPFromName != "Kiran's sender" {
		t.Errorf("from name = %q after a refused save", got.SMTPFromName)
	}

	changed := rule
	changed.SubjectTemplate = "Kiran's subject {{number}}"
	if err := s.st.SetNotificationSetting(s.ctx, kiran, changed); err != nil {
		t.Fatal(err)
	}
	staleWantRefusal(t, s.postForm("/admin/notifications/events/request_submitted", url.Values{"revision": {ruleRev}, "seen": {seen},
		"subject_template": {"Priya's subject"}, "body_template": {rule.BodyTemplate}, "include_manager": {"on"}}),
		"This rule changed since you opened it", "Kiran Rao changed “Subject”", `value="Priya's subject"`)
	if got, _ := s.st.NotificationSetting(s.ctx, "request_submitted"); got.SubjectTemplate != changed.SubjectTemplate {
		t.Errorf("subject = %q after a refused save", got.SubjectTemplate)
	}
}

func TestStaleCategoryRowsAreRefusedNamingWhoChangedThem(t *testing.T) {
	s := newAppTestServer(t)
	kiran := staleOtherAdmin(t, s)
	id, err := s.st.UpsertRecoverableCategory(s.ctx, s.admin(), 0, "Site deposit", false, false, true, 3)
	if err != nil {
		t.Fatal(err)
	}
	cats, err := s.st.ListStatutoryCategories(s.ctx, false)
	if err != nil || len(cats) == 0 {
		t.Fatalf("statutory categories = %v, %v", cats, err)
	}
	sc := cats[0]
	s.loginAdmin()
	page := s.get("/configuration")
	rcMarker, scMarker := fmt.Sprintf(`id="rc-%d"`, id), fmt.Sprintf(`id="sc-%d"`, sc.ID)
	seen := staleHidden(t, page, rcMarker, "seen")

	if _, err := s.st.UpsertRecoverableCategory(s.ctx, kiran, id, "Site deposit", true, false, true, 3); err != nil {
		t.Fatal(err)
	}
	staleWantRefusal(t, s.postForm("/configuration/recoverable-categories", url.Values{"id": {fmt.Sprint(id)},
		"revision": {staleHidden(t, page, rcMarker, "revision")}, "seen": {seen},
		"name": {"Site deposit (typed)"}, "requires": {"none"}, "sort_order": {"3"}, "active": {"on"}}),
		"This recoverable category changed since you opened it", "Kiran Rao changed it", `value="Site deposit (typed)"`)

	if _, err := s.st.UpsertStatutoryCategory(s.ctx, kiran, sc.ID, sc.Name, "Kiran's authority", sc.Active, sc.SortOrder); err != nil {
		t.Fatal(err)
	}
	staleWantRefusal(t, s.postForm(fmt.Sprintf("/configuration/statutory-categories/%d", sc.ID), url.Values{
		"revision": {staleHidden(t, page, scMarker, "revision")}, "seen": {seen},
		"name": {sc.Name + " typed"}, "default_authority": {sc.DefaultAuthority}, "sort_order": {fmt.Sprint(sc.SortOrder)}, "active": {"on"}}),
		"This statutory category changed since you opened it", "Kiran Rao changed it", `value="`+sc.Name+` typed"`)
	if got, _ := s.st.ListStatutoryCategories(s.ctx, false); got[0].Name != sc.Name {
		t.Errorf("statutory name = %q after a refused save", got[0].Name)
	}
}
