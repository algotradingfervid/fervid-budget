package app

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/auth"
)

// resetOriginBrowserOrigin is the Origin header a browser sends with a
// same-origin form post from a page served under policy (Fetch standard,
// "serialize a request origin"): "null" when the page's Referrer-Policy is
// no-referrer, otherwise the page's own origin.
func resetOriginBrowserOrigin(policy, pageOrigin string) string {
	if strings.EqualFold(strings.TrimSpace(policy), "no-referrer") {
		return "null"
	}
	return pageOrigin
}

// An emailed reset link must be usable: the form it opens is posted the way a
// browser posts it under the page's own Referrer-Policy, and the new password
// takes. The policy must still keep the token out of Referer to other sites.
func TestResetOriginEmailedLinkFormCanBeSubmitted(t *testing.T) {
	s := newAppTestServer(t)
	actor, _ := s.st.UserByEmail(s.ctx, s.cfg.AdminEmail)
	token := strings.Repeat("cd", 32)
	if err := s.st.CreatePasswordReset(s.ctx, actor.ID, resetHash(token), time.Now()); err != nil {
		t.Fatal(err)
	}
	form := s.request("GET", "/login/reset?token="+token, nil, "")
	requireStatus(t, form, http.StatusOK)
	policy := form.Header.Get("Referrer-Policy")
	responseBody(t, form)
	if policy != "same-origin" && policy != "no-referrer" {
		t.Fatalf("reset page Referrer-Policy %q could send the token to another site", policy)
	}
	values := url.Values{"csrf": {s.csrf()}, "token": {token}, "password": {"BrowserReset12345"}, "confirm_password": {"BrowserReset12345"}}
	req, err := http.NewRequest(http.MethodPost, s.server.URL+"/login/reset", strings.NewReader(values.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", resetOriginBrowserOrigin(policy, s.server.URL))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	requireStatus(t, resp, http.StatusOK)
	if body := responseBody(t, resp); !strings.Contains(body, "Your password has been reset.") {
		t.Fatal("reset post did not confirm the new password")
	}
	changed, _ := s.st.UserByID(s.ctx, actor.ID)
	if !auth.CheckPassword(changed.PasswordHash, "BrowserReset12345") {
		t.Fatal("new password from the emailed link was not saved")
	}
}

// The fix must not widen the origin check: an opaque ("null") origin is still
// refused on the reset page whatever Sec-Fetch-Site claims, and so is a
// cross-site post that names a real token.
func TestResetOriginCrossSiteAndOpaquePostsStillRefused(t *testing.T) {
	s := newAppTestServer(t)
	actor, _ := s.st.UserByEmail(s.ctx, s.cfg.AdminEmail)
	token := strings.Repeat("ef", 32)
	if err := s.st.CreatePasswordReset(s.ctx, actor.ID, resetHash(token), time.Now()); err != nil {
		t.Fatal(err)
	}
	responseBody(t, s.request("GET", "/login/reset?token="+token, nil, ""))
	for _, tc := range []struct{ origin, site string }{
		{"https://attacker.invalid", "cross-site"},
		{"null", "cross-site"},
		{"null", "same-origin"},
		{"null", ""},
	} {
		values := url.Values{"csrf": {s.csrf()}, "token": {token}, "password": {"Attacker12345678"}, "confirm_password": {"Attacker12345678"}}
		req, err := http.NewRequest(http.MethodPost, s.server.URL+"/login/reset", strings.NewReader(values.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", tc.origin)
		if tc.site != "" {
			req.Header.Set("Sec-Fetch-Site", tc.site)
		}
		resp, err := s.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "Cross-origin form submission refused.") {
			t.Errorf("Origin %q, Sec-Fetch-Site %q: %d %q, want the cross-origin refusal", tc.origin, tc.site, resp.StatusCode, body)
		}
	}
	after, _ := s.st.UserByID(s.ctx, actor.ID)
	if auth.CheckPassword(after.PasswordHash, "Attacker12345678") {
		t.Fatal("refused post changed the password")
	}
}
