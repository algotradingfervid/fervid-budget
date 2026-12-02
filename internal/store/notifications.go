// notifications.go holds the typed email settings, the admin-editable
// notification rules, and the lookup of users who hold a given permission
// (how a rule addressed to "Accounts" finds real people).

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// MailSettings is the typed view of the app_settings keys the notification
// layer needs.
//
// The SMTP password is deliberately absent: it comes from the environment
// (config.SMTPPassword) and is never persisted. TestMailSettingsNeverStoreA
// Password pins that no app_settings key ever contains one.
type MailSettings struct {
	SMTPHost             string
	SMTPPort             int
	SMTPUsername         string
	SMTPFromName         string
	SMTPFromAddr         string
	ManagementRecipients string
	// BaseURL makes {{link}} absolute. A relative path is useless in a mail
	// client. Empty means "render the bare path", which is what tests and a
	// not-yet-configured install get.
	BaseURL string
}

const (
	keySMTPHost       = "smtp_host"
	keySMTPPort       = "smtp_port"
	keySMTPUsername   = "smtp_username"
	keySMTPFromName   = "smtp_from_name"
	keySMTPFromAddr   = "smtp_from_addr"
	keyManagementList = "management_recipients"
	keyBaseURL        = "base_url"
)

// GetMailSettings reads the email settings. A missing or blank port reads as
// 0 (the mailer's 587). A stored port that is not a number reads as -1, which
// the mailer refuses and the settings screen refuses on the next save, rather
// than quietly becoming 587.
func (s *Store) GetMailSettings(ctx context.Context) (MailSettings, error) {
	all, err := s.AppSettings(ctx)
	if err != nil {
		return MailSettings{}, err
	}
	port := 0
	if raw := strings.TrimSpace(all[keySMTPPort]); raw != "" {
		if port, err = strconv.Atoi(raw); err != nil {
			port = -1
		}
	}
	return MailSettings{
		SMTPHost:             all[keySMTPHost],
		SMTPPort:             port,
		SMTPUsername:         all[keySMTPUsername],
		SMTPFromName:         all[keySMTPFromName],
		SMTPFromAddr:         all[keySMTPFromAddr],
		ManagementRecipients: all[keyManagementList],
		BaseURL:              all[keyBaseURL],
	}, nil
}

// MsgSMTPPort refuses a port the mailer cannot use: it speaks only STARTTLS
// on 587 and TLS on 465, and a blank port means 587.
const MsgSMTPPort = "SMTP port must be 587 (STARTTLS) or 465 (TLS), or blank for 587."

// The refusals for what only the built-in Admin may change (R3-1). Links in
// every email and the people copied on them are the Admin's to decide, so a
// delegated holder of notification:edit cannot redirect a password-reset
// link or copy themselves on every request (ACC-01).
const (
	MsgMailSettingsAdminOnly   = "Only the Admin can change the email delivery settings: the SMTP server, sender, base URL and management copy list."
	MsgRuleRecipientsAdminOnly = "Only the Admin can change who an event always emails (To and Cc). You can still switch the email on or off and edit the message."
)

// requireBuiltInAdmin refuses, with msg, an actor who is not an active holder
// of the built-in Admin role, read through q (the write's transaction).
func requireBuiltInAdmin(ctx context.Context, q querier, actorID int64, msg string) error {
	admin, err := adminMember(ctx, q, actorID)
	if err != nil {
		return err
	}
	if !admin {
		return fmt.Errorf("%w: %s", ErrForbidden, msg)
	}
	return nil
}

// SetMailSettings saves the email settings (trimmed, base URL without a
// trailing slash) and audits the change. The port, sender name, sender
// address, management list and base URL are checked first, and nothing is
// saved if one is refused. Only the built-in Admin may save them, checked
// inside the write (R3-1).
func (s *Store) SetMailSettings(ctx context.Context, actor User, in MailSettings) error {
	return s.SetMailSettingsAtRevision(ctx, actor, in, "")
}

// MailSettingKeys are the settings the Email delivery form shows and saves,
// for its revision (SettingsRevision).
var MailSettingKeys = []string{keySMTPHost, keySMTPPort, keySMTPUsername, keySMTPFromName, keySMTPFromAddr, keyManagementList, keyBaseURL}

// SetMailSettingsAtRevision is SetMailSettings from an Email delivery form
// drawn at revision (SettingsRevision over MailSettingKeys): when the stored
// settings have changed since, the save is refused with StaleRevisionError
// and nothing is written (ruling R4-3). A blank revision is not checked.
func (s *Store) SetMailSettingsAtRevision(ctx context.Context, actor User, in MailSettings, revision string) error {
	if in.SMTPPort != 0 && in.SMTPPort != 587 && in.SMTPPort != 465 {
		return fmt.Errorf("%w: %s", ErrValidation, MsgSMTPPort)
	}
	in.SMTPFromName = strings.TrimSpace(in.SMTPFromName)
	in.SMTPFromAddr = strings.TrimSpace(in.SMTPFromAddr)
	in.ManagementRecipients = strings.TrimSpace(in.ManagementRecipients)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if err := validateFromName(in.SMTPFromName); err != nil {
		return err
	}
	if strings.Contains(in.SMTPFromAddr, ",") {
		return fmt.Errorf("%w: From address must be a single email address", ErrValidation)
	}
	if err := validateRecipientList("From address", in.SMTPFromAddr); err != nil {
		return err
	}
	if err := validateRecipientList("Management copy list", in.ManagementRecipients); err != nil {
		return err
	}
	if err := ValidateBaseURL(in.BaseURL); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireBuiltInAdmin(ctx, tx, actor.ID, MsgMailSettingsAdminOnly); err != nil {
		return err
	}
	if revision != "" {
		current, err := settingsRevisionQ(ctx, tx, MailSettingKeys)
		if err != nil {
			return err
		}
		if err := requireFormRevision("email delivery setup", revision, current); err != nil {
			return err
		}
	}
	if err := setAppSettingsTx(ctx, tx, actor, map[string]string{
		keySMTPHost:       strings.TrimSpace(in.SMTPHost),
		keySMTPPort:       strconv.Itoa(in.SMTPPort),
		keySMTPUsername:   strings.TrimSpace(in.SMTPUsername),
		keySMTPFromName:   in.SMTPFromName,
		keySMTPFromAddr:   in.SMTPFromAddr,
		keyManagementList: in.ManagementRecipients,
		keyBaseURL:        in.BaseURL,
	}); err != nil {
		return err
	}
	return tx.Commit()
}

// LocalHTTPHost reports whether host names this machine (localhost, 127.0.0.1
// or ::1), the only hosts a base URL may reach over plain http.
func LocalHTTPHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// validateFromName refuses a sender display name that could break out of the
// From header: a control character (a line break would start a new header) or
// one of the characters that delimit an address.
func validateFromName(name string) error {
	if strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || strings.ContainsRune(`<>"`, r) }) {
		return fmt.Errorf(`%w: From name may not contain line breaks, control characters, quotes or angle brackets`, ErrValidation)
	}
	return nil
}

// ValidateBaseURL accepts an empty base URL (links render as bare paths) or an
// absolute http(s) URL naming only a host and optional port: the request path
// is appended to it, so a path, query, fragment or user name would break every
// link in every email. Plain http is only for this machine (LocalHTTPHost),
// so a reset link never travels unencrypted (INT-10). It is the one rule for
// the saved base URL and FERVID_BASE_URL alike.
func ValidateBaseURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("%w: Base URL must be the site address only, such as https://budget.example.com", ErrValidation)
	}
	if u.Scheme == "http" && !LocalHTTPHost(u.Hostname()) {
		return fmt.Errorf("%w: Base URL must start with https://, such as https://budget.example.com. Plain http:// is only for localhost", ErrValidation)
	}
	return nil
}

// NotificationSetting is one admin-configurable event rule.
//
// Label is the human sentence the admin screen shows and Audience is the
// plain-English "Goes to" column. Both are seeded, so the screen never
// hardcodes copy per event and an event added later describes itself.
type NotificationSetting struct {
	Event            string
	Label            string
	Audience         string
	EmailEnabled     bool
	ToRecipients     string
	CcRecipients     string
	IncludeRequester bool
	IncludeManager   bool
	IncludeAccounts  bool
	SubjectTemplate  string
	BodyTemplate     string
	// Revision is the rule sheet's revision (ruling R4-3), set when the rule
	// is read; a refused sheet drawn again keeps the one it posted.
	Revision string
}

const notificationSettingSelect = `SELECT event,label,audience,email_enabled,to_recipients,cc_recipients,
	include_requester,include_manager,include_accounts,subject_template,body_template
	FROM notification_settings`

// scanNotificationSetting reads one notification_settings row; sql.ErrNoRows
// becomes ErrNotFound.
func scanNotificationSetting(sc rowScanner) (NotificationSetting, error) {
	var n NotificationSetting
	var email, req, mgr, acct int
	err := sc.Scan(&n.Event, &n.Label, &n.Audience, &email, &n.ToRecipients, &n.CcRecipients,
		&req, &mgr, &acct, &n.SubjectTemplate, &n.BodyTemplate)
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	n.EmailEnabled, n.IncludeRequester, n.IncludeManager, n.IncludeAccounts = email == 1, req == 1, mgr == 1, acct == 1
	n = n.WithRequiredAudience()
	n.Revision = notificationRuleRevision(n)
	return n, err
}

// Who must act next on an event, for RequiredAudience.
const (
	AudienceRequester = "requester"
	AudienceManager   = "manager"
	AudienceAccounts  = "accounts"
)

// requiredAudience names, for each event that hands a request to one named
// person who must act next, that person's audience switch. It cannot be
// switched off (decision 24): an administrator may add recipients, but the
// approver is always told of a request to decide, the requester of one sent
// back to correct or held for their answer, and the accountant of one
// assigned to them or disputed with them. Notices to a whole group (the
// Accounts group, the Accounts Managers) and reminders, which follow a notice
// already sent, stay the administrator's choice. Every switch here is on in
// the seeded rules.
var requiredAudience = map[string]string{
	"request_submitted":              AudienceManager,
	"request_edited":                 AudienceManager,
	"request_reraised":               AudienceManager,
	"approval_reassigned":            AudienceManager,
	"request_cancellation_requested": AudienceManager,
	"payment_partial_review":         AudienceManager,
	"payment_reversed_review":        AudienceManager,
	"approval_to_record":             AudienceManager,
	"request_sent_back":              AudienceManager,
	"request_returned":               AudienceRequester,
	"request_on_hold":                AudienceRequester,
	"request_assigned":               AudienceAccounts,
	"payment_partial_concern":        AudienceAccounts,
}

// RequiredAudience is the audience switch that cannot be turned off for
// event (AudienceRequester, AudienceManager or AudienceAccounts), or "" when
// every switch may be.
func RequiredAudience(event string) string { return requiredAudience[event] }

// excludedAudience names, for each event whose wording addresses one person
// only, the audience switch that must stay off. approval_to_record says "is
// being paid on your verbal approval — record your approval": it is for the
// approver who gave it, never the requester (V-req-27), though v21 seeded
// its requester switch on.
var excludedAudience = map[string]string{
	"approval_to_record": AudienceRequester,
}

// ExcludedAudience is the audience switch that cannot be turned on for
// event, or "" when every switch may be.
func ExcludedAudience(event string) string { return excludedAudience[event] }

// WithRequiredAudience is n with its event's required audience switch on,
// and its excluded one (ExcludedAudience) off. Every rule read from the store
// and every rule saved goes through it, so the person who must act is told,
// and nobody a rule's words are not for, whatever was stored or posted.
func (n NotificationSetting) WithRequiredAudience() NotificationSetting {
	switch RequiredAudience(n.Event) {
	case AudienceRequester:
		n.IncludeRequester = true
	case AudienceManager:
		n.IncludeManager = true
	case AudienceAccounts:
		n.IncludeAccounts = true
	}
	switch ExcludedAudience(n.Event) {
	case AudienceRequester:
		n.IncludeRequester = false
	case AudienceManager:
		n.IncludeManager = false
	case AudienceAccounts:
		n.IncludeAccounts = false
	}
	return n
}

// NotificationSetting reads the rule for one event, or ErrNotFound.
func (s *Store) NotificationSetting(ctx context.Context, event string) (NotificationSetting, error) {
	return scanNotificationSetting(s.db.QueryRowContext(ctx, notificationSettingSelect+` WHERE event=?`, event))
}

// AllNotificationSettings returns every event in the order the admin screen
// lists them, which is the seeded sort_order.
func (s *Store) AllNotificationSettings(ctx context.Context) ([]NotificationSetting, error) {
	rows, err := s.db.QueryContext(ctx, notificationSettingSelect+` ORDER BY sort_order,event`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NotificationSetting
	for rows.Next() {
		n, err := scanNotificationSetting(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SetNotificationSetting updates the editable columns of one event.
//
// label, audience and sort_order are deliberately not in the SET list: they are
// seeded presentation, not admin input, and the edit sheet never posts them. An
// UPDATE (not an upsert) means an unknown event is rejected rather than
// silently creating a rule nothing will ever fire.
func (s *Store) SetNotificationSetting(ctx context.Context, actor User, in NotificationSetting) error {
	return s.SetNotificationSettingAtRevision(ctx, actor, in, "")
}

// SetNotificationSettingAtRevision is SetNotificationSetting from a rule
// sheet drawn at revision (NotificationSetting.Revision): a sheet older than
// the rule is refused with StaleRevisionError and nothing is written (ruling
// R4-3). A blank revision is a caller that drew no sheet and is not checked;
// in.Revision is ignored.
func (s *Store) SetNotificationSettingAtRevision(ctx context.Context, actor User, in NotificationSetting, revision string) error {
	in = in.WithRequiredAudience()
	if err := validateRecipientList("Always also send To", in.ToRecipients); err != nil {
		return err
	}
	if err := validateRecipientList("Always copy (Cc)", in.CcRecipients); err != nil {
		return err
	}
	if strings.TrimSpace(in.Event) == "" {
		return fmt.Errorf("%w: an event is required", ErrValidation)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	was, err := notificationRuleTx(ctx, tx, in.Event)
	if err != nil {
		return err
	}
	if err := requireFormRevision("notification rule", revision, was.Revision); err != nil {
		return err
	}
	// The fixed recipients are the Admin's to change (R3-1); the switches and
	// templates are anyone's with notification:edit.
	if strings.TrimSpace(in.ToRecipients) != was.ToRecipients || strings.TrimSpace(in.CcRecipients) != was.CcRecipients {
		if err := requireBuiltInAdmin(ctx, tx, actor.ID, MsgRuleRecipientsAdminOnly); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE notification_settings SET
		email_enabled=?, to_recipients=?, cc_recipients=?,
		include_requester=?, include_manager=?, include_accounts=?,
		subject_template=?, body_template=? WHERE event=?`,
		boolInt(in.EmailEnabled), strings.TrimSpace(in.ToRecipients), strings.TrimSpace(in.CcRecipients),
		boolInt(in.IncludeRequester), boolInt(in.IncludeManager), boolInt(in.IncludeAccounts),
		in.SubjectTemplate, in.BodyTemplate, in.Event); err != nil {
		return classify(err)
	}
	now, err := notificationRuleTx(ctx, tx, in.Event)
	if err != nil {
		return err
	}
	// A save that changes nothing rolls back and is not audited.
	before, after := notificationRuleChange(was, now)
	if len(after) == 0 {
		return nil
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "update", "notification_setting", nil,
		"Updated notification rule "+in.Event).withChange(before, after)); err != nil {
		return err
	}
	return tx.Commit()
}

// notificationRuleTx reads one event's notification rule inside tx, or
// ErrNotFound.
func notificationRuleTx(ctx context.Context, tx *sql.Tx, event string) (NotificationSetting, error) {
	return scanNotificationSetting(tx.QueryRowContext(ctx, notificationSettingSelect+` WHERE event=?`, event))
}

// notificationRuleChange is the audit before and after of a notification rule
// edit: only the editable fields that differ, by column name.
func notificationRuleChange(was, now NotificationSetting) (before, after map[string]any) {
	before, after = map[string]any{}, map[string]any{}
	for _, f := range []struct {
		column   string
		was, now any
	}{
		{"email_enabled", was.EmailEnabled, now.EmailEnabled},
		{"to_recipients", was.ToRecipients, now.ToRecipients},
		{"cc_recipients", was.CcRecipients, now.CcRecipients},
		{"include_requester", was.IncludeRequester, now.IncludeRequester},
		{"include_manager", was.IncludeManager, now.IncludeManager},
		{"include_accounts", was.IncludeAccounts, now.IncludeAccounts},
		{"subject_template", was.SubjectTemplate, now.SubjectTemplate},
		{"body_template", was.BodyTemplate, now.BodyTemplate},
	} {
		if f.was != f.now {
			before[f.column], after[f.column] = f.was, f.now
		}
	}
	return before, after
}

// UsersWithPermission resolves a resource/action pair to the active users who
// hold it through any role. It is how an event addressed to "the Accounts
// group" finds real people without naming a role anywhere.
func (s *Store) UsersWithPermission(ctx context.Context, resource, action string) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT u.id,u.email,u.name,u.password_hash,u.role,u.active,u.created_at,u.updated_at,u.default_approver_id,u.session_version
		FROM users u
		JOIN user_roles ur ON ur.user_id=u.id
		JOIN role_permissions rp ON rp.role_id=ur.role_id
		WHERE u.active=1 AND rp.resource=? AND rp.action=?
		ORDER BY u.name`, resource, action)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// PaidDeductions totals, per deduction kind, what was withheld from the
// request's payments that are not voided, in the order the kinds were first
// recorded. The paid notification uses it to say how the gross was made up
// (R2-16).
func (s *Store) PaidDeductions(ctx context.Context, requestID int64) ([]Deduction, error) {
	return queryDeductions(ctx, s.db, `SELECT pd.kind,'','','',SUM(pd.amount) FROM payment_deductions pd
		JOIN payments py ON py.id=pd.payment_id
		WHERE py.request_id=? AND py.voided_at IS NULL
		GROUP BY pd.kind ORDER BY MIN(pd.id)`, requestID)
}
