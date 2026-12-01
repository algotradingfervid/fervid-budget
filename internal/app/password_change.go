package app

// Change password (/account/password): any signed-in user sets a new
// password by giving their current one. The change ends every other session
// of theirs and keeps this browser signed in.

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// pwChangeLimit wrong current passwords per user within pwChangeWindow are
// allowed; after that the form answers 429 until the window ends. A right
// current password gives its attempt back.
const (
	pwChangeLimit  = 5
	pwChangeWindow = 15 * time.Minute
)

// pwChangeKey is the authLimits key for one user's wrong current passwords.
func pwChangeKey(userID int64) string { return "pwchange:" + strconv.FormatInt(userID, 10) }

// accountPasswordForm shows the Change password form, with a confirmation
// after a change (?changed=1).
func (a *App) accountPasswordForm(w http.ResponseWriter, r *http.Request) {
	data := PageData{Title: "Change password"}
	if r.URL.Query().Get("changed") == "1" {
		data.Notice = "Your password has been changed. You are still signed in here; every other device has been signed out."
	}
	a.render(w, r, "account_password", data)
}

// accountPasswordPost changes the signed-in user's password. The current
// password must be right (wrong ones are throttled, counted and audited), the
// new one must match its confirmation, pass the password rules and differ
// from the current one. A refusal draws the form again with the reason and
// no password in it. On success every session of the user ends
// (store.ChangeOwnPassword) and this browser gets a new one.
func (a *App) accountPasswordPost(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	refuse := func(message string) {
		a.renderStatus(w, r, http.StatusUnprocessableEntity, "account_password", PageData{Title: "Change password", Error: message})
	}
	now := time.Now()
	key := pwChangeKey(u.ID)
	if !a.authLimits.allowFor(key, pwChangeLimit, pwChangeWindow, now) {
		retry := a.authLimits.retryIn(key, now)
		w.Header().Set("Retry-After", strconv.Itoa(int((retry+time.Second-1)/time.Second)))
		message := "Too many wrong current passwords. Wait " + waitText(retry) + " and try again."
		a.renderStatus(w, r, http.StatusTooManyRequests, "account_password", PageData{Title: "Change password", Error: message})
		return
	}
	current := r.FormValue("current_password")
	if !auth.CheckPassword(u.PasswordHash, current) {
		if err := a.st.RecordFailedLogin(r.Context(), u.Email); err != nil {
			a.log.ErrorContext(r.Context(), "failed to record password change attempt", "request_id", requestID(r), "error", err)
		}
		a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "password_change_failed", EntityType: "user", EntityID: &u.ID, Summary: "Wrong current password when changing password", IP: a.clientIP(r)})
		refuse("Your current password is not correct.")
		return
	}
	a.authLimits.release(key, now)
	next := r.FormValue("new_password")
	if next != r.FormValue("confirm_password") {
		refuse("The new password and its confirmation do not match.")
		return
	}
	if err := auth.ValidatePassword(next); err != nil {
		refuse(err.Error())
		return
	}
	if next == current {
		refuse("Choose a new password that is different from your current one.")
		return
	}
	hash, err := auth.HashPassword(next)
	if err != nil {
		a.respondError(w, r, http.StatusInternalServerError, "The password could not be secured.", err)
		return
	}
	if err := a.st.ChangeOwnPassword(r.Context(), u, u.PasswordHash, hash); err != nil {
		if errors.Is(err, store.ErrValidation) {
			refuse(friendly(err))
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	if !a.reissueSession(w, r, u.ID) {
		return
	}
	http.Redirect(w, r, "/account/password?changed=1", http.StatusSeeOther)
}

// reissueSession signs this browser in again as user id, read back after a
// change that ended all their sessions, so the person who made the change
// stays signed in here. It reports false after answering with an error.
func (a *App) reissueSession(w http.ResponseWriter, r *http.Request, id int64) bool {
	fresh, err := a.st.UserByID(r.Context(), id)
	if err != nil {
		a.respondStoreError(w, r, err)
		return false
	}
	a.auth.Login(w, r, fresh)
	return true
}
