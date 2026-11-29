package app

// Sign-in and sign-out. The per-client sign-in rate limit is applied earlier,
// in securityBoundary; the global allowance for failures is applied here. The
// choice of page to land on after sign-in is in login_redirect.go.

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// Shared authLimits keys (R4-2), always tracked however full the limiter is:
// loginFailuresKey counts failed sign-ins against the global allowance;
// crowdedKey counts known-device sign-ins from clients the full limiter could
// not track. Those clients cannot be told apart, so together they get one
// client's allowance (the per-client limit): enough for the owner of a known
// device to sign in, too little for a stolen cookie to guess with or to load
// the server with password checks.
const (
	loginFailuresKey = "login-failures"
	crowdedKey       = "crowded"
)

// signedOutNotice is shown on the sign-in page reached by a form posted after
// the session ended (?signed_out=1, set by auth.RequireLogin).
const signedOutNotice = "You were signed out, so your last change was not saved."

// loginForm shows the sign-in page, keeping a safe ?next= to return to.
func (a *App) loginForm(w http.ResponseWriter, r *http.Request) {
	data := PageData{Title: "Login", LoginNext: auth.SafeReturnPath(r.URL.Query().Get("next"))}
	if r.URL.Query().Get("signed_out") == "1" {
		data.Warning = signedOutNotice
	}
	a.render(w, r, "login", data)
}

// loginPost signs a user in. A wrong email, wrong password or inactive
// account all get the same "Invalid email or password", and every failure is
// counted (per account and against the global allowance) and audited. A
// successful sign-in marks the browser as a known device for that email, and
// the user lands on ?next= when they may open it; otherwise on Home with a
// note that the page was not available.
func (a *App) loginPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			a.respondError(w, r, http.StatusRequestEntityTooLarge, "The submitted form is too large.", nil)
			return
		}
		a.renderStatus(w, r, http.StatusBadRequest, "login", PageData{Title: "Login", LoginNext: auth.SafeReturnPath(r.FormValue("next")), Error: "Invalid form"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	if len(email) > 254 {
		email = "invalid-address"
	}
	// A sign-in the per-client limiter was too full to track goes ahead only
	// for a known device for this email, and those share one client's
	// allowance (crowdedKey). Every other attempt reserves a slot in the global
	// failure allowance before its password is checked, so a burst cannot
	// overrun it; a success gives the slot back. Once the allowance is used
	// up, only a known device still has its password checked (R4-2).
	now := time.Now()
	perIP, global := a.loginLimits()
	known := a.auth.KnownDevice(r, email)
	if limiterCrowded(r) && (!known || !a.authLimits.allow(crowdedKey, perIP, now)) {
		tooManyAttempts(w)
		return
	}
	reserved := a.authLimits.allow(loginFailuresKey, global, now)
	if !reserved && !known {
		tooManyAttempts(w)
		return
	}
	u, err := a.st.UserByEmail(r.Context(), email)
	// Always run a bcrypt comparison, against a dummy hash for an unknown or
	// inactive user, so the response time does not reveal whether the email
	// has an account.
	hash := u.PasswordHash
	if err != nil || !u.Active {
		hash = dummyPasswordHash
	}
	passwordOK := auth.CheckPassword(hash, r.FormValue("password"))
	if err != nil || !u.Active || !passwordOK {
		if failureErr := a.st.RecordFailedLogin(r.Context(), email); failureErr != nil {
			a.log.ErrorContext(r.Context(), "failed to record login attempt", "request_id", requestID(r), "error", failureErr)
		}
		var actorID *int64
		actorName := email
		if err == nil {
			actorID = &u.ID
			actorName = u.Name
		}
		a.recordAudit(r, store.AuditInput{ActorID: actorID, ActorName: actorName, Action: "login_failed", EntityType: "user", EntityID: actorID, Summary: "Failed login attempt", IP: r.RemoteAddr})
		a.render(w, r, "login", PageData{Title: "Login", LoginNext: auth.SafeReturnPath(r.FormValue("next")), Error: "Invalid email or password"})
		return
	}
	if reserved {
		a.authLimits.release(loginFailuresKey, now)
	}
	if err := a.st.ResetLoginFailures(r.Context(), email); err != nil {
		a.log.ErrorContext(r.Context(), "failed to reset login attempts", "request_id", requestID(r), "error", err)
	}
	a.auth.Login(w, r, u)
	a.auth.RememberDevice(w, email)
	a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "login", EntityType: "user", EntityID: &u.ID, Summary: "Logged in", IP: r.RemoteAddr})
	next := a.authorizedLoginNext(r, u, r.FormValue("next"))
	// A page inside the app that this user may not open lands on Home with a
	// note (without naming the page). A "next" outside the app is dropped
	// without a note.
	if next == "/" && auth.SafeReturnPath(r.FormValue("next")) != "/" {
		next = "/?login_fallback=1"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// logoutPost signs the user out everywhere (all their sessions are revoked),
// audits it and returns to the sign-in page.
func (a *App) logoutPost(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	if u.ID != 0 {
		if err := a.st.RevokeSessions(r.Context(), u.ID); err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "logout", EntityType: "user", EntityID: &u.ID, Summary: "Logged out", IP: r.RemoteAddr})
	}
	a.auth.Logout(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
