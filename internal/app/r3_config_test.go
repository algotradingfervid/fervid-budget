package app

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// configSetting reads one stored app setting.
func configSetting(t *testing.T, s *appTestServer, key string) string {
	t.Helper()
	v, err := s.st.AppSetting(s.ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// ADM-08 (INP-09): the request-number prefix is a short run of letters,
// digits and simple punctuation. Anything else is refused with a sentence,
// the typed value is kept on the screen and nothing is saved.
func TestConfigPrefixIsShortLettersDigitsAndPunctuation(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	for _, bad := range []string{"PR\r\n<b>X", "ABCDEFGHIJK", "PR X", "PR₹", strings.Repeat("P", 20000)} {
		resp := s.postForm("/configuration", url.Values{"number_prefix": {bad}})
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(strings.ToLower(body), "prefix must be") {
			t.Fatalf("prefix %q: status %d, want a 400 with the prefix sentence", bad[:min(len(bad), 20)], resp.StatusCode)
		}
		if got := configSetting(t, s, "number_prefix"); got != "PR" {
			t.Fatalf("prefix %q was saved as %q", bad[:min(len(bad), 20)], got)
		}
	}
	resp := s.postForm("/configuration", url.Values{"number_prefix": {"PR X"}})
	if body := responseBody(t, resp); !strings.Contains(body, `value="PR X"`) {
		t.Fatal("the refused prefix is not kept in the field")
	}
	// Positive controls: ten characters with simple punctuation save.
	for _, good := range []string{"HO/PR-2.0_", "REQ"} {
		requireStatus(t, s.postForm("/configuration", url.Values{"number_prefix": {good}}), http.StatusSeeOther)
		if got := configSetting(t, s, "number_prefix"); got != good {
			t.Fatalf("prefix = %q, want %q", got, good)
		}
	}
}

// ADM-09 (INT-08, INP-09): a select value that is not one of its options is
// refused with a sentence and nothing is saved; a listed option saves.
func TestConfigSelectRefusesAValueNotAmongItsOptions(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	for key, bad := range map[string]string{"urgency_mode": "sometimes", "number_year_mode": "fiscal"} {
		before := configSetting(t, s, key)
		resp := s.postForm("/configuration", url.Values{key: {bad}})
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(strings.ToLower(body), "is not one of the choices") {
			t.Fatalf("%s=%s: status %d, want a 400 sentence", key, bad, resp.StatusCode)
		}
		if got := configSetting(t, s, key); got != before {
			t.Fatalf("%s saved as %q", key, got)
		}
	}
	requireStatus(t, s.postForm("/configuration", url.Values{"urgency_mode": {"free"}, "number_year_mode": {"none"}}), http.StatusSeeOther)
	if configSetting(t, s, "urgency_mode") != "free" || configSetting(t, s, "number_year_mode") != "none" {
		t.Fatal("listed options were not saved")
	}
}

// ADM-09: an unknown value already stored is shown selected and marked, as
// the vendor payment mode is, so the screen never pretends it is another
// option; saving it unchanged is then refused.
func TestConfigSelectShowsAnUnknownStoredValueMarked(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	if _, err := s.st.DB().Exec(`UPDATE app_settings SET value='sometimes' WHERE key='urgency_mode'`); err != nil {
		t.Fatal(err)
	}
	page := s.get("/configuration")
	if !strings.Contains(page, `<option value="sometimes" selected>sometimes (not a known choice)</option>`) {
		t.Fatal("the stored unknown urgency mode is not shown marked")
	}
	if strings.Count(page, `<option value="reason" selected>`) != 0 {
		t.Fatal("a known option is drawn selected in place of the stored value")
	}
	requireStatus(t, s.postForm("/configuration", url.Values{"urgency_mode": {"sometimes"}}), http.StatusBadRequest)
}

// INT-08: the request form follows the store's urgency rule. A stored value
// that is not an option means "reason", as the store reads it, so the form
// draws the reason field it will ask for; "free" (the control) draws none.
func TestConfigUrgencyFormFollowsTheStoredModeAsTheStoreReadsIt(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	for mode, wantReason := range map[string]bool{"Reason": true, "sometimes": true, "free": false} {
		if _, err := s.st.DB().Exec(`UPDATE app_settings SET value=? WHERE key='urgency_mode'`, mode); err != nil {
			t.Fatal(err)
		}
		page := s.get("/requests/new?type=vendor_invoice")
		if !strings.Contains(page, `name="urgent"`) {
			t.Fatalf("mode %q: no urgent box", mode)
		}
		if got := strings.Contains(page, `name="urgency_reason"`); got != wantReason {
			t.Fatalf("mode %q: reason field drawn = %v, want %v", mode, got, wantReason)
		}
	}
}

// ADM-12: locking a locked month is refused on the grid with who locked it
// and when; the first lock is kept.
func TestConfigRelockNamesTheFirstLock(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	requireStatus(t, s.postForm("/months/2031-05/lock", url.Values{"reason": {"close May"}}), http.StatusSeeOther)
	resp := s.postForm("/months/2031-05/lock", url.Values{"reason": {"second lock overwrites"}})
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "lock_error=already-locked") {
		t.Fatalf("re-lock redirects to %q", loc)
	}
	page := s.get(resp.Header.Get("Location"))
	if !strings.Contains(page, "2031-05 is already locked by "+s.admin().Name+" on ") {
		t.Fatal("the grid does not say who already locked the month")
	}
	lock, err := s.st.MonthLock(s.ctx, "2031-05")
	if err != nil || lock.Reason != "close May" {
		t.Fatalf("lock = %+v, %v; want the first lock kept", lock, err)
	}
}

// ADM-15: the built-in Employee advance category offers no Delete, a forged
// delete is refused with a sentence, and an ordinary category keeps Delete.
func TestConfigBuiltInCategoryOffersDeactivationNotDelete(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	cats, err := s.st.ListRecoverableCategories(s.ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var builtIn, other store.RecoverableCategory
	for _, c := range cats {
		if c.BuiltIn() {
			builtIn = c
		} else if other.ID == 0 {
			other = c
		}
	}
	page := s.get("/configuration")
	if strings.Contains(page, `/configuration/recoverable-categories/`+strconv.FormatInt(builtIn.ID, 10)+`/delete"`) {
		t.Fatal("the built-in category is offered a Delete")
	}
	if !strings.Contains(page, `/configuration/recoverable-categories/`+strconv.FormatInt(other.ID, 10)+`/delete"`) {
		t.Fatal("an ordinary category lost its Delete")
	}
	resp := s.postForm("/configuration/recoverable-categories/"+strconv.FormatInt(builtIn.ID, 10)+"/delete", nil)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(strings.ToLower(body), "deactivate it instead") {
		t.Fatalf("forged delete: status %d", resp.StatusCode)
	}
}

// MAILSEC-carry (R3-1): only the built-in Admin sends a test email. A holder
// of notification:edit is refused with a sentence and nothing is sent.
func TestConfigTestEmailNeedsTheBuiltInAdmin(t *testing.T) {
	mailer := &r2MailMailer{}
	s, _ := r2MailServer(t, mailer, nil)
	mailsecSignInMailAdmin(s)
	if page := s.get("/admin/notifications"); strings.Contains(page, `action="/admin/notifications/test"`) {
		t.Fatal("the test-email form is offered to a non-admin")
	}
	resp := s.postForm("/admin/notifications/test", url.Values{"test_to": {"attacker@example.test"}})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(strings.ToLower(body), "only the admin can send a test email") {
		t.Fatalf("non-admin test email: status %d", resp.StatusCode)
	}
	if mailer.count() != 0 {
		t.Fatal("a test email was sent for a non-admin")
	}
	// Positive control: the Admin's test email is sent.
	admin, _ := r2MailServer(t, mailer, nil)
	admin.loginAdmin()
	requireStatus(t, admin.postForm("/admin/notifications/test", url.Values{"test_to": {"a@example.test"}}), http.StatusOK)
	if mailer.count() != 1 {
		t.Fatalf("admin test email sent %d, want 1", mailer.count())
	}
}
