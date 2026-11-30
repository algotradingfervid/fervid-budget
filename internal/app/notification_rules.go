package app

// The admin notification rules screen (/admin/notifications, behind the
// notification permission): the SMTP sender settings, one email rule per
// workflow event, and a test send. It is separate from the user's own
// notification centre (/notifications, notification_centre.go). In-app
// notifications always go out, so email is the only per-event switch here.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// adminNotifications shows the rules screen.
func (a *App) adminNotifications(w http.ResponseWriter, r *http.Request) {
	a.renderAdminNotificationsPage(w, r, http.StatusOK, PageData{})
}

// failedMailShown is how many of the emails given up on the rules screen
// lists; the count above them covers all of them.
const failedMailShown = 5

// renderAdminNotificationsPage loads the event rules and mail settings and
// renders the rules screen with status. pd carries any message (Error or
// Notice, shown in the layout's flash) or a rejected rule draft to reopen.
func (a *App) renderAdminNotificationsPage(w http.ResponseWriter, r *http.Request, status int, pd PageData) {
	settings, err := a.st.AllNotificationSettings(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	saved, err := a.st.GetMailSettings(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	// A refused save brings what the admin typed in pd.MailCfg; otherwise the
	// form shows the saved settings. The warnings are about the saved ones.
	if pd.MailCfg == (store.MailSettings{}) {
		pd.MailCfg = saved
	}
	pd.MailWarnings = a.mailWarnings(saved)
	pd.MailOff = !notify.MailSetUp(saved, a.cfg.SMTPAllowedHosts)
	pd.Title, pd.NotifSettings = "Notification rules", settings
	if pd.MailAdmin, err = a.st.IsBuiltInAdmin(r.Context(), auth.CurrentUser(r).ID); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if pd.FailedMailCount, pd.FailedMail, err = a.st.FailedMail(r.Context(), a.auditReader(auth.CurrentUser(r)), failedMailShown); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	pd.NotifFields = notify.NotifyFieldNames()
	a.renderStatus(w, r, status, "admin_notifications", pd)
}

// mailOffWarning is the rules screen's warning while no SMTP host is saved
// (notify.MailSetUp); mailOffHostWarning names a saved host the operator does
// not allow.
const mailOffWarning = "Email is off: no mail server is set up, so notifications are shown in the app only."

func mailOffHostWarning(host string) string {
	return "Email is off: the saved SMTP host " + host + " is not in FERVID_SMTP_ALLOWED_HOSTS, so no email is sent and notifications are shown in the app only."
}

// mailOffRetryRefusal answers a retry of failed email while mail is not set
// up, with saved the saved settings, naming the host when one is saved.
func mailOffRetryRefusal(saved store.MailSettings) string {
	if host := strings.TrimSpace(saved.SMTPHost); host != "" {
		return "Email is off: the saved SMTP host " + host + " is not in FERVID_SMTP_ALLOWED_HOSTS, so there is nothing to retry."
	}
	return "Email is off: no mail server is set up, so there is nothing to retry."
}

// mailWarnings says what is wrong with the saved mail settings that the
// worker cannot get round (ruling R4-7): mail is not set up (no SMTP host, or
// one the operator does not allow), so no email is queued or sent, or, with a
// host saved, no site address at all, so every link in an email is a bare
// path a mail client cannot open.
func (a *App) mailWarnings(saved store.MailSettings) []string {
	var out []string
	if !notify.MailSetUp(saved, a.cfg.SMTPAllowedHosts) {
		warning := mailOffWarning
		if host := strings.TrimSpace(saved.SMTPHost); host != "" {
			warning = mailOffHostWarning(host)
		}
		out = append(out, warning)
	}
	if saved.SMTPHost != "" && trustedResetBase(a.cfg.BaseURL) == "" && saved.BaseURL == "" {
		if a.cfg.BaseURL != "" {
			out = append(out, "The server operator's FERVID_BASE_URL is not a usable site address, and no base URL is saved here, so links in emails are bare paths that a mail client cannot open. Enter the site address under Base URL for links, or ask the operator to fix FERVID_BASE_URL.")
		} else {
			out = append(out, "No base URL is set, so links in emails are bare paths that a mail client cannot open. Enter the site address under Base URL for links.")
		}
	}
	return out
}

// adminNotificationsSMTP saves the mail settings (sender, management
// recipients, base URL for links). The SMTP host must be one the server
// operator allowed in FERVID_SMTP_ALLOWED_HOSTS, and only the built-in Admin
// may save them (R3-1).
//
// A blank port means 587. A refused value (a port that is not a whole number
// or one the mailer cannot use, a host that is not allowed, a save by someone
// who is not the Admin) is shown on the rules screen with what was typed.
func (a *App) adminNotificationsSMTP(w http.ResponseWriter, r *http.Request) {
	in := store.MailSettings{
		SMTPHost:             r.FormValue("smtp_host"),
		SMTPUsername:         r.FormValue("smtp_username"),
		SMTPFromName:         r.FormValue("smtp_from_name"),
		SMTPFromAddr:         r.FormValue("smtp_from_addr"),
		ManagementRecipients: r.FormValue("management_recipients"),
		BaseURL:              r.FormValue("base_url"),
	}
	if raw := strings.TrimSpace(r.FormValue("smtp_port")); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil {
			a.renderAdminNotificationsPage(w, r, http.StatusBadRequest, PageData{Error: store.MsgSMTPPort, MailCfg: in, MailPortText: raw})
			return
		}
		in.SMTPPort = port
	}
	if in.SMTPHost != "" && !notify.AllowedSMTPHost(in.SMTPHost, a.cfg.SMTPAllowedHosts) {
		a.renderAdminNotificationsPage(w, r, http.StatusBadRequest, PageData{Error: "SMTP host must be authorized in FERVID_SMTP_ALLOWED_HOSTS by the server operator.", MailCfg: in})
		return
	}
	if err := a.st.SetMailSettings(r.Context(), auth.CurrentUser(r), in); err != nil {
		if status := storeErrorStatus(err); status == http.StatusBadRequest || status == http.StatusForbidden {
			// A refused value is shown on the rules screen itself, as a refused
			// rule is, rather than on a bare error page.
			a.renderAdminNotificationsPage(w, r, status, PageData{Error: friendly(err), MailCfg: in})
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/notifications", http.StatusSeeOther)
}

// adminFailedMail retries or dismisses (the path's action) one failed email,
// or every one when the path's id is "all" (R2-22). An email that is no
// longer failed — retried or dismissed in another tab, or pruned — is
// answered on the rules screen with a sentence.
func (a *App) adminFailedMail(w http.ResponseWriter, r *http.Request) {
	user := auth.CurrentUser(r)
	all := r.PathValue("id") == "all"
	var id int64
	if !all {
		var err error
		if id, err = strconv.ParseInt(r.PathValue("id"), 10, 64); err != nil || id <= 0 {
			a.renderAdminNotificationsPage(w, r, http.StatusBadRequest, PageData{Error: "That is not an email in the failed list."})
			return
		}
	}
	if r.PathValue("action") == "retry" {
		// While email is off a retried email would only be dropped unsent,
		// so retry is refused and the failed list is left as it is.
		saved, err := a.st.GetMailSettings(r.Context())
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		if !notify.MailSetUp(saved, a.cfg.SMTPAllowedHosts) {
			a.renderAdminNotificationsPage(w, r, http.StatusConflict, PageData{Error: mailOffRetryRefusal(saved)})
			return
		}
	}
	var err error
	switch action := r.PathValue("action"); {
	case action == "retry" && all:
		err = a.st.RetryAllFailedMail(r.Context(), user, time.Now())
	case action == "retry":
		err = a.st.RetryFailedMail(r.Context(), user, id, time.Now())
	case action == "dismiss" && all:
		err = a.st.DismissAllFailedMail(r.Context(), user)
	case action == "dismiss":
		err = a.st.DismissFailedMail(r.Context(), user, id)
	default:
		http.NotFound(w, r)
		return
	}
	if errors.Is(err, store.ErrValidation) {
		a.renderAdminNotificationsPage(w, r, http.StatusBadRequest, PageData{Error: friendly(err)})
		return
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrRequestRaced) {
		a.renderAdminNotificationsPage(w, r, http.StatusConflict, PageData{Error: "That email is no longer in the failed list. It was already retried or dismissed."})
		return
	}
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if r.PathValue("action") == "retry" {
		a.notify.WakeMailWorker()
	}
	http.Redirect(w, r, "/admin/notifications", http.StatusSeeOther)
}

// adminNotificationEventSave saves the email rule for one event. The subject
// and body templates are checked first, so a typo is reported here instead of
// producing a broken email later. A rejected rule reopens its edit sheet with
// the error (400).
func (a *App) adminNotificationEventSave(w http.ResponseWriter, r *http.Request) {
	event := r.PathValue("event")
	in := store.NotificationSetting{
		Event:            event,
		EmailEnabled:     r.FormValue("email_enabled") == "on",
		ToRecipients:     r.FormValue("to_recipients"),
		CcRecipients:     r.FormValue("cc_recipients"),
		IncludeRequester: r.FormValue("include_requester") == "on",
		IncludeManager:   r.FormValue("include_manager") == "on",
		IncludeAccounts:  r.FormValue("include_accounts") == "on",
		SubjectTemplate:  r.FormValue("subject_template"),
		BodyTemplate:     r.FormValue("body_template"),
	}
	for _, tmpl := range []string{in.SubjectTemplate, in.BodyTemplate} {
		if err := notify.ValidateTemplate(tmpl); err != nil {
			// Reopen the edit sheet with what the admin typed and the reason
			// beside it, rather than the stored rule.
			a.renderAdminNotificationsPage(w, r, http.StatusBadRequest, PageData{NotifDraft: &in, NotifDraftError: err.Error()})
			return
		}
	}
	if err := a.st.SetNotificationSetting(r.Context(), auth.CurrentUser(r), in); err != nil {
		// A refused rule, or a recipient change by someone who is not the
		// Admin (R3-1), reopens the sheet with what was typed. For the
		// recipient refusal, To and Cc show the stored rule instead: they are
		// read-only to this person, so the sheet can then be saved.
		if errors.Is(err, store.ErrForbidden) {
			stored, readErr := a.st.NotificationSetting(r.Context(), event)
			if readErr != nil {
				a.respondStoreError(w, r, readErr)
				return
			}
			in.ToRecipients, in.CcRecipients = stored.ToRecipients, stored.CcRecipients
		}
		if status := storeErrorStatus(err); status == http.StatusBadRequest || status == http.StatusForbidden {
			a.renderAdminNotificationsPage(w, r, status, PageData{NotifDraft: &in, NotifDraftError: friendly(err)})
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/notifications", http.StatusSeeOther)
}

// adminNotificationsTest sends a test email (to test_to, or the admin's own
// address) so the SMTP settings can be checked without waiting for a real
// event. A failed send answers 502 with a message; the details go to the
// server log only.
func (a *App) adminNotificationsTest(w http.ResponseWriter, r *http.Request) {
	user := auth.CurrentUser(r)
	// A test email goes through the stored SMTP settings to any address, so
	// it is the Admin's, like the settings themselves (R3-1).
	admin, err := a.st.IsBuiltInAdmin(r.Context(), user.ID)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if !admin {
		a.renderAdminNotificationsPage(w, r, http.StatusForbidden, PageData{Error: "Only the Admin can send a test email."})
		return
	}
	to := strings.TrimSpace(r.FormValue("test_to"))
	if to == "" {
		to = user.Email
	}
	mail, err := a.st.GetMailSettings(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	err = a.mailer.Send(r.Context(), notify.Message{
		From: notify.FromHeader(mail), To: []string{to},
		Subject: "Fervid Budget test email",
		Body:    "This is a test from the notification rules screen. If you are reading it, SMTP is configured correctly.",
	})
	if err != nil {
		a.log.WarnContext(r.Context(), "test email could not be sent", "error", err)
		a.renderAdminNotificationsPage(w, r, http.StatusBadGateway, PageData{Error: "The test email could not be sent. Check the operator SMTP configuration and server logs."})
		return
	}
	a.renderAdminNotificationsPage(w, r, http.StatusOK, PageData{Notice: "Test email sent to " + to + "."})
}
