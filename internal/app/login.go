package app

// Sign-in and sign-out. The per-client sign-in rate limit is applied earlier,
// in securityBoundary; the global allowance for failures is applied here. The
// choice of page to land on after sign-in is in login_redirect.go.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// Shared authLimits keys: loginFailuresKey counts wrong passwords per minute
// company-wide, for the sign-in alarm only (decision 22); crowdedKey counts
// known-device sign-ins from clients the full limiter could not track. Those
// clients cannot be told apart, so together they get one client's allowance
// (R4-2): enough for the owner of a known device to sign in, too little for
// a stolen cookie to guess with or to load the server with password checks.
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
// counted and audited. A successful sign-in marks the browser as a known
// device for that email, and the user lands on ?next= when they may open it;
// otherwise on Home with a note that the page was not available.
//
// The sign-in limits (decision 22) count wrong passwords only; a right one
// gives its slots back. A browser that is not a known device for the email
// is stopped after LoginLimitPerIP wrong passwords from its client address,
// or LoginLimitPerAccount for the account, in signInWindow. A known device is
// never stopped by anyone else's wrong passwords: only by its own, past
// LoginLimitPerAccount in the window, so a stolen cookie buys few guesses.
// Wrong passwords company-wide past LoginLimitGlobal in a minute raise the
// sign-in alarm and refuse nobody. Slots are taken before the password is
// checked, so a burst cannot overrun a limit.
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
	now := time.Now()
	perIP, global := a.loginLimits()
	perAccount := a.loginAccountLimit()
	known := a.auth.KnownDevice(r, email)
	// A sign-in the per-client limiter was too full to track goes ahead only
	// for a known device for this email, and those share one client's
	// allowance (crowdedKey).
	if limiterCrowded(r) && (!known || !a.authLimits.allow(crowdedKey, perIP, now)) {
		a.refuseSignIn(w, r, refusalCrowded, time.Minute, email, nil)
		return
	}
	u, err := a.st.UserByEmail(r.Context(), email)
	var userID *int64
	accountKey := "fail-acct:email:" + strings.ToLower(store.CleanToken(email))
	if err == nil {
		userID = &u.ID
		accountKey = "fail-acct:user:" + strconv.FormatInt(u.ID, 10)
	}
	// held are the slots this attempt took; a right password gives them back.
	var held []string
	if known {
		deviceKey := "fail-dev:" + a.auth.DeviceKey(r)
		ok, crowded := a.authLimits.takeFor(deviceKey, perAccount, signInWindow, now)
		if !ok && !crowded {
			a.refuseSignIn(w, r, refusalDevice, a.authLimits.retryIn(deviceKey, now), email, userID)
			return
		}
		if ok {
			held = append(held, deviceKey)
		}
		// The account's count still rises, so new devices are stopped, but
		// the account limit never stops a known device.
		if ok, _ := a.authLimits.takeFor(accountKey, perAccount, signInWindow, now); ok {
			held = append(held, accountKey)
		}
	} else {
		ipKey := "fail-ip:" + limitBucket(a.clientIP(r))
		if ok, _ := a.authLimits.takeFor(ipKey, perIP, signInWindow, now); !ok {
			a.refuseSignIn(w, r, refusalNetwork, a.authLimits.retryIn(ipKey, now), email, userID)
			return
		}
		if ok, _ := a.authLimits.takeFor(accountKey, perAccount, signInWindow, now); !ok {
			a.authLimits.release(ipKey, now)
			a.refuseSignIn(w, r, refusalAccount, a.authLimits.retryIn(accountKey, now), email, userID)
			return
		}
		held = append(held, ipKey, accountKey)
	}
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
		// The person typing is not known: the account is the entity, never
		// the actor (V-adm-05).
		a.recordAudit(r, store.AuditInput{ActorName: unknownSignInActor(email), Action: "login_failed", EntityType: "user", EntityID: userID, Summary: "Failed login attempt", IP: a.clientIP(r)})
		a.signInAlarm(r, global, now)
		a.render(w, r, "login", PageData{Title: "Login", LoginNext: auth.SafeReturnPath(r.FormValue("next")), Error: "Invalid email or password"})
		return
	}
	for _, key := range held {
		a.authLimits.release(key, now)
	}
	if err := a.st.ResetLoginFailures(r.Context(), email); err != nil {
		a.log.ErrorContext(r.Context(), "failed to reset login attempts", "request_id", requestID(r), "error", err)
	}
	a.auth.Login(w, r, u)
	a.auth.RememberDevice(w, email)
	a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "login", EntityType: "user", EntityID: &u.ID, Summary: "Logged in", IP: a.clientIP(r)})
	next := a.authorizedLoginNext(r, u, r.FormValue("next"))
	// A page inside the app that this user may not open lands on Home with a
	// note (without naming the page). A "next" outside the app is dropped
	// without a note.
	if next == "/" && auth.SafeReturnPath(r.FormValue("next")) != "/" {
		next = "/?login_fallback=1"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// signInAlarm counts one wrong password company-wide. The first one past
// global in a minute logs a warning and writes one "login_alarm" audit line;
// nobody is refused because of it (decision 22).
func (a *App) signInAlarm(r *http.Request, global int, now time.Time) {
	if a.authLimits.bump(loginFailuresKey, time.Minute, now) != global+1 {
		return
	}
	a.log.WarnContext(r.Context(), "sign-in alarm: wrong passwords across the company passed the per-minute limit", "limit", global)
	a.recordAudit(r, store.AuditInput{ActorName: "System", Action: "login_alarm", EntityType: "user",
		Summary: "Sign-in alarm: more than " + strconv.Itoa(global) + " wrong passwords across the company in one minute. Nobody was refused because of it; check the sign-in refusals and failures around this time."})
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
		a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "logout", EntityType: "user", EntityID: &u.ID, Summary: "Logged out", IP: a.clientIP(r)})
	}
	a.auth.Logout(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
