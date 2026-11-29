package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// sessionEndServe runs req through Middleware and RequireLogin with no session
// cookie, as every request after a sign-out, an expiry or a key change is.
func sessionEndServe(t *testing.T, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	manager, _ := newTestManager(t)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("a signed-out request reached the handler")
	})
	res := httptest.NewRecorder()
	manager.Middleware(manager.RequireLogin(ok)).ServeHTTP(res, req)
	return res
}

// USR-03 (R3-18): a signed-out htmx request must not be answered with a
// redirect, which the browser follows and htmx then swaps the login page into
// the open form. It gets HX-Redirect to the login page instead, returning to
// the page the control was on (its Referer), not the fragment URL.
func TestSessionEndHtmxGetsHXRedirect(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/requests/new/fields?project_id=1", nil)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("Referer", "http://example.com/requests/new?type=vendor_invoice")
	res := sessionEndServe(t, req)
	if res.Code != http.StatusOK || res.Header().Get("Location") != "" {
		t.Fatalf("htmx request = %d Location %q, want 200 with no redirect", res.Code, res.Header().Get("Location"))
	}
	if got, want := res.Header().Get("HX-Redirect"), "/login?next=%2Frequests%2Fnew%3Ftype%3Dvendor_invoice"; got != want {
		t.Fatalf("HX-Redirect = %q, want %q", got, want)
	}
	if res.Body.Len() != 0 {
		t.Fatalf("htmx answer has a body to swap: %q", res.Body.String())
	}
}

// An htmx post loses the change too, so its login page says so.
func TestSessionEndHtmxPostSaysChangeNotSaved(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://example.com/requests/6/duplicate-check", nil)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("Referer", "http://example.com/requests/6")
	res := sessionEndServe(t, req)
	if got, want := res.Header().Get("HX-Redirect"), "/login?next=%2Frequests%2F6&signed_out=1"; got != want {
		t.Fatalf("HX-Redirect = %q, want %q", got, want)
	}
}

// A history restore replaces the whole page, so it keeps the ordinary
// redirect (htmx ignores HX-Redirect there), returning to the restored page.
func TestSessionEndHtmxHistoryRestoreKeepsRedirect(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/requests/6", nil)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-History-Restore-Request", "true")
	res := sessionEndServe(t, req)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/login?next=%2Frequests%2F6" {
		t.Fatalf("history restore = %d %q, want 303 to /login?next=%%2Frequests%%2F6", res.Code, res.Header().Get("Location"))
	}
}

// USR-13 (R3-18): a form posted after the session ended goes to the login page
// with the "not saved" notice, and returns to the page the form was on.
func TestSessionEndPostReturnsToFormPage(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://example.com/requests/6/comments", nil)
	req.Header.Set("Referer", "http://example.com/requests/6?tab=history")
	res := sessionEndServe(t, req)
	if got, want := res.Header().Get("Location"), "/login?next=%2Frequests%2F6%3Ftab%3Dhistory&signed_out=1"; res.Code != http.StatusSeeOther || got != want {
		t.Fatalf("post = %d %q, want 303 to %q", res.Code, got, want)
	}
}

// A Referer from another site, a missing one, or one naming the login page
// or Home still shows the notice but returns nowhere in particular.
func TestSessionEndPostRefusesForeignOrUselessReferer(t *testing.T) {
	for _, referer := range []string{"", "http://evil.example/requests/6", "http://example.com/login?next=/x", "http://example.com/", "not a url\x7f"} {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/requests/6/comments", nil)
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		res := sessionEndServe(t, req)
		if got := res.Header().Get("Location"); got != "/login?signed_out=1" {
			t.Fatalf("Referer %q: Location = %q, want /login?signed_out=1", referer, got)
		}
	}
}

// Positive control: a signed-out page load keeps its own ?next= and no notice,
// and a signed-in htmx request still reaches its handler.
func TestSessionEndPlainGetAndSignedInHtmxUnchanged(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/requests/6", nil)
	req.Header.Set("Referer", "http://example.com/requests")
	res := sessionEndServe(t, req)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/login?next=%2Frequests%2F6" {
		t.Fatalf("page load = %d %q, want 303 to /login?next=%%2Frequests%%2F6", res.Code, res.Header().Get("Location"))
	}

	manager, st := newTestManager(t)
	user := createTestUser(t, st, "htmx@example.test", "admin", true)
	signedIn := authenticatedRequest(t, manager, user, http.MethodGet, "/requests/new/fields")
	signedIn.Header.Set("HX-Request", "true")
	got := httptest.NewRecorder()
	manager.Middleware(manager.RequireLogin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))).ServeHTTP(got, signedIn)
	if got.Code != http.StatusNoContent || got.Header().Get("HX-Redirect") != "" {
		t.Fatalf("signed-in htmx = %d HX-Redirect %q, want 204 and none", got.Code, got.Header().Get("HX-Redirect"))
	}
}
