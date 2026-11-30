package app

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// Round 5, task RECOV5, through the real routes: the recovery form.

// recov5Hidden is the value of the recovery form's hidden field name on page.
func recov5Hidden(t *testing.T, page, name string) string {
	t.Helper()
	m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(page)
	if len(m) != 2 {
		t.Fatalf("the recovery form has no %s field", name)
	}
	return m[1]
}

// recov5Form is the recovery form as opened at path, filled with fields.
func recov5Form(t *testing.T, s *appTestServer, path string, fields url.Values) url.Values {
	t.Helper()
	page := s.get(path)
	form := cloneForm(fields)
	form.Set("token", recov5Hidden(t, page, "token"))
	form.Set("expected_outstanding", recov5Hidden(t, page, "expected_outstanding"))
	return form
}

// DAT-02 (ruling R5-2): two tabs open the recovery form on a ₹7,000 balance
// and post the same refund. The second is refused on the same screen with a
// sentence, keeps what was typed, and its redrawn form carries the balance it
// now shows, so posting that saves.
func TestRECOV5SecondTabIsRefusedAsStale(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Two tabs")
	id := seedRecoverable(t, s, headID, "PR-REC-TABS", "icd", "Tender Authority", "2026-06-30", "2026-02-01", 700000)
	s.loginAdmin()
	path := fmt.Sprintf("/recoverables/%d", id)
	fields := url.Values{"kind": {"return"}, "amount": {"500"}, "occurred_on": {"2026-02-02"},
		"reference": {"NEFT refund UTR998877"}, "note": {"Refund received from tender authority"}}
	tab1 := recov5Form(t, s, path, fields)
	tab2 := recov5Form(t, s, path, fields)
	if tab1.Get("expected_outstanding") != "700000" {
		t.Fatalf("the form carries balance %q, want 700000 paise", tab1.Get("expected_outstanding"))
	}
	requireStatus(t, s.postForm(path+"/events", tab1), http.StatusSeeOther)
	resp := s.postForm(path+"/events", tab2)
	requireStatus(t, resp, http.StatusUnprocessableEntity)
	body := responseBody(t, resp)
	mustContain(t, "the stale second tab", body, "Recovery was not saved",
		"This recoverable changed since you opened it. Reload to see the change.",
		`value="500"`, `value="NEFT refund UTR998877"`, "Refund received from tender authority",
		`name="expected_outstanding" value="650000"`)
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM recovery_events WHERE request_id=?`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("after the stale second tab there are %d events (%v), want 1", n, err)
	}
	// Positive control: the redrawn form, on the balance it shows, saves.
	tab2.Set("expected_outstanding", recov5Hidden(t, body, "expected_outstanding"))
	requireStatus(t, s.postForm(path+"/events", tab2), http.StatusSeeOther)
	// A form whose balance field was tampered with is refused, not read as 0.
	bad := recov5Form(t, s, path, fields)
	bad.Set("expected_outstanding", "6,000")
	resp = s.postForm(path+"/events", bad)
	requireStatus(t, resp, http.StatusUnprocessableEntity)
	mustContain(t, "a bad balance field", responseBody(t, resp), "The form has expired; reload and try again.")
}

// INP-05: every refusal on the recovery form is a sentence.
func TestRECOV5RecoveryFormRefusalsAreSentences(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Sentences")
	id := seedRecoverable(t, s, headID, "PR-REC-SENT", "icd", "Sentence Party", "2026-06-30", "2026-02-01", 700000)
	s.loginAdmin()
	path := fmt.Sprintf("/recoverables/%d", id)
	base := url.Values{"kind": {"return"}, "amount": {"100"}, "occurred_on": {"2026-02-02"}, "reference": {"UTR-1"}, "note": {"Bank row 1"}}
	for _, c := range []struct{ field, value, want string }{
		{"amount", "abc", "Enter a positive recovery amount with up to two decimal places."},
		{"occurred_on", "2999-01-01", "Enter the date the recovery happened, no later than today."},
		{"reference", "   ", "A bank or accounting reference and an explanatory note are required."},
	} {
		form := recov5Form(t, s, path, base)
		form.Set(c.field, c.value)
		resp := s.postForm(path+"/events", form)
		requireStatus(t, resp, http.StatusUnprocessableEntity)
		mustContain(t, c.field, responseBody(t, resp), "Recovery was not saved", c.want)
	}
	// Positive control: the same form, filled in properly, saves.
	requireStatus(t, s.postForm(path+"/events", recov5Form(t, s, path, base)), http.StatusSeeOther)
}

// DAT-04 (ruling R5-1): the administrator paid this recoverable, so the form
// does not offer them a balance adjustment and a forged one is refused with a
// sentence on the same screen. Money returned still saves, and a colleague
// who handled none of the money is offered the adjustment and may make it.
func TestRECOV5AdjustmentNotOfferedToThePayer(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Write-off")
	id := seedRecoverable(t, s, headID, "PR-REC-ADJ", "emd", "Tender Authority", "2026-06-30", "2026-02-01", 5000000)
	s.seedRoleUser("kavya@example.test", "Kavya Accounts", "KavyaPass12345", "Accounts Manager")
	path := fmt.Sprintf("/recoverables/%d", id)
	adjustOffered := regexp.MustCompile(`<option value="adjustment"[^>]*>`)
	s.loginAdmin()
	page := s.get(path)
	if opt := adjustOffered.FindString(page); opt == "" || !strings.Contains(opt, "disabled") {
		t.Fatalf("the payer is offered a balance adjustment: %q", opt)
	}
	fields := url.Values{"kind": {"adjustment"}, "amount": {"50000"}, "occurred_on": {"2026-02-02"}, "reference": {"JV-1"}, "note": {"written off"}}
	resp := s.postForm(path+"/events", recov5Form(t, s, path, fields))
	requireStatus(t, resp, http.StatusUnprocessableEntity)
	mustContain(t, "the payer's forged adjustment", responseBody(t, resp), "Recovery was not saved",
		"You recorded, reserved or checked a payment on this request, so someone else must record a balance adjustment. You can still record money returned.",
		`value="JV-1"`)
	fields.Set("kind", "return")
	fields.Set("amount", "10000")
	requireStatus(t, s.postForm(path+"/events", recov5Form(t, s, path, fields)), http.StatusSeeOther)

	s.login("kavya@example.test", "KavyaPass12345")
	page = s.get(path)
	if opt := adjustOffered.FindString(page); opt == "" || strings.Contains(opt, "disabled") {
		t.Fatalf("a colleague is not offered a balance adjustment: %q", opt)
	}
	fields.Set("kind", "adjustment")
	fields.Set("amount", "40000")
	requireStatus(t, s.postForm(path+"/events", recov5Form(t, s, path, fields)), http.StatusSeeOther)
}

// Review: with both the amount and the balance field malformed, the amount
// refusal is the one shown.
func TestRECOV5BadAmountAndBadBalanceShowTheAmountRefusal(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Both bad")
	id := seedRecoverable(t, s, headID, "PR-REC-BOTH", "icd", "Both Party", "2026-06-30", "2026-02-01", 700000)
	s.loginAdmin()
	path := fmt.Sprintf("/recoverables/%d", id)
	form := recov5Form(t, s, path, url.Values{"kind": {"return"}, "amount": {"abc"}, "occurred_on": {"2026-02-02"}, "reference": {"UTR-1"}, "note": {"Bank row 1"}})
	form.Set("expected_outstanding", "x")
	resp := s.postForm(path+"/events", form)
	requireStatus(t, resp, http.StatusUnprocessableEntity)
	body := responseBody(t, resp)
	mustContain(t, "both fields bad", body, "Enter a positive recovery amount with up to two decimal places.")
	mustNotContain(t, "both fields bad", body, "The form has expired")
}
