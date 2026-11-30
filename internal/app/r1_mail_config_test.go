package app

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// ADM-05: the "Payment modes offered" setting refuses a mode the app cannot
// record, and saves nothing; the known modes, in any accepted spelling, save.
func TestR1MailConfigurationRefusesUnknownPaymentModes(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.postForm("/configuration", url.Values{"payment_modes": {"NEFT, UPI"}})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)

	resp = s.postForm("/configuration", url.Values{"payment_modes": {"NEFT, Wire, Bitcoin"}, "number_prefix": {"BAD"}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refusal", body, "Wire", "Bitcoin")
	settings, err := s.st.AppSettings(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if settings["payment_modes"] != "NEFT, UPI" || settings["number_prefix"] == "BAD" {
		t.Fatalf("a refused save was stored: modes=%q prefix=%q", settings["payment_modes"], settings["number_prefix"])
	}

	resp = s.postForm("/configuration", url.Values{"payment_modes": {"NEFT, Bank transfer, Demand draft, Cheque, cash"}})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if settings, _ = s.st.AppSettings(s.ctx); settings["payment_modes"] != "NEFT, Bank transfer, Demand draft, Cheque, cash" {
		t.Fatalf("known modes not saved: %q", settings["payment_modes"])
	}
}

// slowMailer never answers, like an SMTP server that has stopped responding.
type slowMailer struct{ release chan struct{} }

// SetUp is true: this fake stands in for a mail server that is set up.
func (slowMailer) SetUp(store.MailSettings) bool { return true }

func (m slowMailer) Send(ctx context.Context, _ notify.Message) error {
	select {
	case <-m.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// INT-02 and PERF-09: a workflow action's notification neither waits on the
// mail server nor depends on the web request's context. The handler returns at
// once, and the email is still queued when the client has gone.
func TestR1MailFireQueuesTheEmailWithoutWaitingOrTheRequestContext(t *testing.T) {
	s := newAppTestServer(t)
	actor := s.admin()
	a := s.probeApp()
	release := make(chan struct{})
	defer close(release)
	a.notify = notify.NewService(s.st, slowMailer{release: release})

	for _, event := range []string{notify.EventRequestSubmitted, notify.EventRequestUrgent} {
		cfg, err := s.st.NotificationSetting(s.ctx, event)
		if err != nil {
			t.Fatal(err)
		}
		cfg.EmailEnabled = true
		if err := s.st.SetNotificationSetting(s.ctx, actor, cfg); err != nil {
			t.Fatal(err)
		}
	}
	requester, err := s.st.CreateUser(s.ctx, "r1mail-req@example.test", "Rhea", "h", "data_entry", true)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.st.DB().Exec(`INSERT INTO payment_requests(number,status,treatment,type,amount,purpose,vendor_payee,requester_id,manager_id,submitted_at,urgent)
		VALUES('PR-2026-009001','pending','budget','vendor_invoice',500000,'Rent','Acme',?,?,CURRENT_TIMESTAMP,1)`, requester, actor.ID)
	if err != nil {
		t.Fatal(err)
	}
	reqID, _ := res.LastInsertId()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the client has already disconnected
	r := (&http.Request{}).WithContext(ctx)
	start := time.Now()
	a.fire(r, notify.EventRequestSubmitted, reqID)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("fire took %v, want it not to wait on the mail server", took)
	}
	var queued int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE status='queued' AND to_list LIKE ?`, "%"+strings.ToLower(actor.Email)+"%").Scan(&queued); err != nil {
		t.Fatal(err)
	}
	// The submitted event plus, because the request is urgent, the urgent one.
	if queued != 2 {
		t.Fatalf("queued emails = %d, want 2 (submitted and urgent)", queued)
	}
	var inApp int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE request_id=?`, reqID).Scan(&inApp); err != nil {
		t.Fatal(err)
	}
	if inApp == 0 {
		t.Fatal("the in-app notification was lost with the request context")
	}
}

// INT-03/04/05 on the screen: a refused mail setting is shown on the rules
// screen with the reason, and nothing is saved; valid settings still save.
func TestR1MailSMTPSettingsRefusalIsShownOnTheRulesScreen(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.postForm("/admin/notifications/smtp", url.Values{"base_url": {"https://budget.example.test"}, "management_recipients": {"boss@example.test"}})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)

	resp = s.postForm("/admin/notifications/smtp", url.Values{"base_url": {"budget.example.test/requests"}, "management_recipients": {"boss@example.test"}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "rules screen", responseBody(t, resp), "Base URL must be the site address only", "Save email settings")

	resp = s.postForm("/admin/notifications/smtp", url.Values{"base_url": {"https://budget.example.test"}, "management_recipients": {"boss@example.test, nobody"}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "rules screen", responseBody(t, resp), "Management copy list contains an invalid email address")

	mail, err := s.st.GetMailSettings(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if mail.BaseURL != "https://budget.example.test" || mail.ManagementRecipients != "boss@example.test" {
		t.Fatalf("a refused save changed the settings: %#v", mail)
	}
}
