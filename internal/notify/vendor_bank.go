package notify

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"fervidbudget/internal/store"
)

// EventVendorBankChanged: a vendor's payment destination (account name,
// account number, IFSC or UPI ID) was changed (V-pay-01, V-adm-13). It is
// about a vendor, not a request, so it has its own sender: the Accounts
// switch tells the Accounts Managers and administrators
// (store.VendorBankWatchers), never the person who made the change; the
// requester and approver switches mean nothing here.
const EventVendorBankChanged = "vendor_bank_changed"

// NotifyVendorBankChanged tells the watchers that vendor v's payment
// destination was changed by actor: an in-app row each, always, and an email
// when the rule's email is on and mail is set up. The notice names the vendor
// and who changed it, never the details.
func (s *Service) NotifyVendorBankChanged(ctx context.Context, v store.Vendor, actor store.User) error {
	cfg, err := s.st.NotificationSetting(ctx, EventVendorBankChanged)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	app, err := s.st.GetMailSettings(ctx)
	if err != nil {
		return err
	}
	var users []store.User
	if cfg.IncludeAccounts {
		if users, err = s.st.VendorBankWatchers(ctx); err != nil {
			return err
		}
		users = slices.DeleteFunc(users, func(u store.User) bool { return u.ID == actor.ID })
	}
	href := fmt.Sprintf("/vendors/%d", v.ID)
	view := RequestView{Payee: v.Name, Link: cmp.Or(s.linkBase, app.BaseURL) + href}
	title, err := renderTemplate(cfg.SubjectTemplate, view)
	if err != nil || strings.TrimSpace(title) == "" {
		title = cmp.Or(cfg.Label, EventVendorBankChanged) + " · " + v.Name
	}
	by := "Changed by " + actor.Name + "."
	body, err := renderInAppBody(cfg.BodyTemplate, view)
	if err != nil {
		body = ""
	}
	inApp := strings.TrimSpace(body + "\n\n" + by)
	for _, u := range users {
		if _, err := s.st.AddNotification(ctx, store.Notification{
			UserID: u.ID, Event: EventVendorBankChanged, Title: title, Body: inApp, Href: href,
		}); err != nil {
			return err
		}
	}
	if !cfg.EmailEnabled || !s.mailSetUp(app) {
		return nil
	}
	to := dedupe(nil, slices.Concat(splitList(cfg.ToRecipients), emails(users)))
	cc := dedupe(to, splitList(cfg.CcRecipients))
	if len(to) == 0 && len(cc) == 0 {
		return nil
	}
	mailBody, err := renderTemplate(cfg.BodyTemplate, view)
	if err != nil {
		return fmt.Errorf("notification %q body: %w", EventVendorBankChanged, err)
	}
	return s.queue(ctx, store.OutboxMail{
		From: FromHeader(app), To: to, Cc: cc, Subject: title, Body: mailBody + "\n\n" + by,
		Event: EventVendorBankChanged,
	})
}
