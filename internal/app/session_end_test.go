package app

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

// USR-13 (R3-18): a comment posted after the session ended is not saved. The
// login page says so and, once the user signs in again, they are back on the
// request the form was on (its Referer, through the loginPages checks).
func TestSessionEndPostedCommentReturnsToRequest(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("session-end")
	reqID := s.seedPendingRequest(1, admin.ID, admin.ID, headID, 1000)
	page := fmt.Sprintf("%s/requests/%d", s.server.URL, reqID)

	// No session cookie: the session has ended.
	form := url.Values{"body": {"Please check the invoice date."}}
	req, err := http.NewRequest(http.MethodPost, page+"/comment", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", page)
	res, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	login := res.Header.Get("Location")
	if want := fmt.Sprintf("/login?next=%%2Frequests%%2F%d&signed_out=1", reqID); res.StatusCode != http.StatusSeeOther || login != want {
		t.Fatalf("signed-out post = %d %q, want 303 to %q", res.StatusCode, login, want)
	}

	body := s.get(login)
	if !strings.Contains(strings.ToLower(body), "you were signed out, so your last change was not saved") {
		t.Fatalf("login page does not say the change was not saved:\n%s", body)
	}
	// A lost change is a warning, not a success.
	if !strings.Contains(body, `<div class="alert warn" role="status">You were signed out`) || strings.Contains(body, "alert success") {
		t.Fatalf("signed-out notice is not drawn as a warning:\n%s", body)
	}
	if !strings.Contains(body, fmt.Sprintf(`name="next" value="/requests/%d"`, reqID)) {
		t.Fatalf("login form does not carry the request page as next:\n%s", body)
	}

	signIn := url.Values{"email": {s.cfg.AdminEmail}, "password": {testAdminPassword}, "next": {fmt.Sprintf("/requests/%d", reqID)}}
	res = s.request(http.MethodPost, "/login", strings.NewReader(signIn.Encode()), "application/x-www-form-urlencoded")
	res.Body.Close()
	if got, want := res.Header.Get("Location"), fmt.Sprintf("/requests/%d", reqID); got != want {
		t.Fatalf("sign-in redirected to %q, want %q", got, want)
	}
}

// Positive control: an ordinary visit to the login page has no notice.
func TestSessionEndPlainLoginPageHasNoNotice(t *testing.T) {
	s := newAppTestServer(t)
	if body := s.get("/login"); strings.Contains(strings.ToLower(body), "you were signed out") {
		t.Fatalf("plain login page shows the signed-out notice:\n%s", body)
	}
}

// USR-04: without JavaScript the phone and tablet More tab opens the More
// sheet natively: the tab is a popovertarget button, the sheet a popover (not
// hidden, which only fervid-app.js could undo), and its ✕ closes it.
func TestSessionMoreSheetIsNativePopover(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	body := s.get("/")
	for _, want := range []string{
		`<button type="button" class="js-more" popovertarget="more-navigation" data-open="more-navigation"`,
		`<div class="more-sheet" id="more-navigation" role="dialog" aria-modal="true" aria-label="More navigation" popover>`,
		`<button type="button" class="ms-close" popovertarget="more-navigation" popovertargetaction="hide" aria-label="Close">`,
		`<form class="ms-logout" method="post" action="/logout">`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("home page is missing %q", want)
		}
	}
	if strings.Contains(body, `href="#more"`) {
		t.Fatal("the More tab is still a #more link, which does nothing without JavaScript")
	}
}

// sessionEndGoBack fetches path as the signed-in client with the given Referer
// and returns the error page's "Go back" link, or "" when it has none.
func sessionEndGoBack(t *testing.T, s *appTestServer, path, referer string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, s.server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	res, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := responseBody(t, res)
	if strings.Contains(body, "javascript:") {
		t.Fatalf("%s: error page still has a javascript: link, which the CSP blocks", path)
	}
	i := strings.Index(body, `">Go back</a>`)
	if i < 0 {
		return ""
	}
	start := strings.LastIndex(body[:i], `href="`)
	return body[start+len(`href="`) : i]
}

// USR-11: "Go back" on an error page is a server-drawn link, so it works under
// the CSP and with JavaScript off. It leads to the same-site page the user
// came from, else to the failing page's section list, else it is left off.
func TestSessionEndErrorPageGoBackIsServerLink(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	missing := "/requests/999999"
	for _, tc := range []struct{ name, referer, want string }{
		{"came from the vendors list", s.server.URL + "/vendors?q=acme", "/vendors?q=acme"},
		{"no referer: the section list", "", "/requests"},
		{"foreign referer: the section list", "http://evil.example/vendors", "/requests"},
		{"referer is the failing page itself", s.server.URL + missing, "/requests"},
		{"referer is the login page", s.server.URL + "/login", "/requests"},
	} {
		if got := sessionEndGoBack(t, s, missing, tc.referer); got != tc.want {
			t.Errorf("%s: Go back = %q, want %q", tc.name, got, tc.want)
		}
	}
	// A page in no section, reached directly, has only "Return to dashboard".
	if got := sessionEndGoBack(t, s, "/no-such-page", ""); got != "" {
		t.Errorf("unknown page with no referer: Go back = %q, want none", got)
	}
}

// "Go back" never links to a page the user may not open, whatever the Referer
// says: it follows the sign-in return rule (authorizedLoginNext).
func TestSessionEndErrorPageGoBackRefusesPageUserCannotOpen(t *testing.T) {
	s := newAppTestServer(t)
	s.seedRequester("goback@example.test", "Go Back Requester", "GoBackPass12345")
	s.login("goback@example.test", "GoBackPass12345")
	for _, referer := range []string{"/users", "/backups", "/roles?role=1"} {
		if got := sessionEndGoBack(t, s, "/requests/999999", s.server.URL+referer); got != "/requests" {
			t.Errorf("requester from %s: Go back = %q, want the section list /requests", referer, got)
		}
		if got := sessionEndGoBack(t, s, "/no-such-page", s.server.URL+referer); got != "" {
			t.Errorf("requester from %s on a page in no section: Go back = %q, want none", referer, got)
		}
	}
	// Positive control: a page the requester may open is still offered.
	if got := sessionEndGoBack(t, s, "/no-such-page", s.server.URL+"/requests?status=pending"); got != "/requests?status=pending" {
		t.Errorf("requester from their own list: Go back = %q, want /requests?status=pending", got)
	}
}

// The warning style the signed-out notice uses exists in the design system,
// drawn with the warn tokens.
func TestSessionEndAlertWarnStyle(t *testing.T) {
	css, err := os.ReadFile("../../web/static/fervid-ds.css")
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(css), "\n.alert.warn {")
	if i < 0 {
		t.Fatal("fervid-ds.css has no .alert.warn rule")
	}
	rule := string(css)[i : i+strings.Index(string(css)[i:], "}")]
	for _, want := range []string{"var(--warn)", "var(--warn-soft)", "var(--warn-line)"} {
		if !strings.Contains(rule, want) {
			t.Errorf(".alert.warn does not use %s:\n%s", want, rule)
		}
	}
}

// USR-13 follow-up: the Accounts review list and a request's review panel are
// pages a sign-in may return to, for a holder of accounts_review:approve.
func TestSessionEndLoginNextReturnsToAccountsReview(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("session-review")
	reqID := s.seedPendingRequest(1, admin.ID, admin.ID, headID, 1000)
	if !s.probeApp().auth.Can(admin, "accounts_review", "approve") {
		t.Fatal("test needs an admin with accounts_review:approve")
	}
	signIn := func(email, password, next string) string {
		form := url.Values{"email": {email}, "password": {password}, "next": {next}}
		res := s.request(http.MethodPost, "/login", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
		res.Body.Close()
		return res.Header.Get("Location")
	}
	panel := fmt.Sprintf("/requests/%d/accounts-review", reqID)
	for _, next := range []string{"/accounts-review", "/accounts-review?tab=mine", panel} {
		if got := signIn(s.cfg.AdminEmail, testAdminPassword, next); got != next {
			t.Errorf("admin sign-in with next=%s went to %q", next, got)
		}
	}
	// Refused: without the grant, and for a request that does not exist.
	requester := s.seedRequester("review-next@example.test", "Review Next", "ReviewNext12345")
	if s.probeApp().auth.Can(requester, "accounts_review", "approve") {
		t.Fatal("test needs a requester without accounts_review:approve")
	}
	for _, next := range []string{"/accounts-review", panel} {
		if got := signIn("review-next@example.test", "ReviewNext12345", next); got != "/?login_fallback=1" {
			t.Errorf("requester sign-in with next=%s went to %q, want Home", next, got)
		}
	}
	// Refused: the requester's own request, which they may open, but its
	// review panel needs accounts_review:approve.
	own := s.seedPendingRequest(2, requester.ID, admin.ID, headID, 1000)
	if got := signIn("review-next@example.test", "ReviewNext12345", fmt.Sprintf("/requests/%d", own)); got != fmt.Sprintf("/requests/%d", own) {
		t.Fatalf("test needs a requester who can open request %d; sign-in went to %q", own, got)
	}
	if got := signIn("review-next@example.test", "ReviewNext12345", fmt.Sprintf("/requests/%d/accounts-review", own)); got != "/?login_fallback=1" {
		t.Errorf("requester sign-in to their own request's review panel went to %q, want Home", got)
	}
	if got := signIn(s.cfg.AdminEmail, testAdminPassword, "/requests/999999/accounts-review"); got != "/?login_fallback=1" {
		t.Errorf("sign-in to a missing request's review panel went to %q, want Home", got)
	}
	if got := signIn(s.cfg.AdminEmail, testAdminPassword, fmt.Sprintf("/requests/%d/approve", reqID)); got != "/?login_fallback=1" {
		t.Errorf("sign-in to an unlisted request sub-page went to %q, want Home", got)
	}
}
