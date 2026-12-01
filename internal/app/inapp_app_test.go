package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// A notification body keeps its line breaks and escapes its text, but does
// not show the request's web address: the whole row is already the link that
// opens the request, so the "Open it: https://…" line the email needs is
// dropped and a visible "Open request →" stands in for it. It is a span, not
// an <a>: links cannot nest.
func TestNotificationCentreRendersBodyLinesAndLink(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO notifications(user_id,event,kind,title,body,href) VALUES(?,?,?,?,?,?)`,
		admin.ID, "request_submitted", "activity", "PR-2026-000005 needs your approval",
		"Rhea raised PR-2026-000005 <b>now</b>.\n\nProject: Ops / Rent\n\nOpen it: https://budget.test/requests/5.", "/requests/5"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := s.get("/notifications")
	want := `<p>Rhea raised PR-2026-000005 &lt;b&gt;now&lt;/b&gt;.<br><br>Project: Ops / Rent</p><span class="n-open btn small outline">Open request →</span>`
	if !strings.Contains(body, want) {
		t.Fatalf("notification body not rendered with its lines and open button; want %s", want)
	}
	if strings.Contains(body, "budget.test/requests/5") {
		t.Fatal("the notification centre still shows the request's web address")
	}
}

func TestNotifBodyOnlyHidesTheRowsOwnTarget(t *testing.T) {
	cases := []struct{ name, body, href, want string }{
		{"full address on an Open it line", "Rhea raised PR-1.\n\nOpen it: https://budget.test/requests/1", "/requests/1", `Rhea raised PR-1.`},
		{"stored short path", "Rhea raised PR-1.\n\nOpen it: /requests/1", "/requests/1", `Rhea raised PR-1.`},
		{"address alone on its line", "Approved.\nhttps://budget.test/requests/1\n\n", "/requests/1", `Approved.`},
		{"dropped line in the middle", "a\n\nOpen it: /requests/1\n\nb", "/requests/1", `a<br><br>b`},
		{"mid-sentence address", "See https://budget.test/requests/1 for details.", "/requests/1", `See this request for details.`},
		{"mid-sentence short path", "Check /requests/1, then reply.", "/requests/1", `Check this request, then reply.`},
		{"request list target", "Your requests: /requests", "/requests", ``},
		{"request list mid-sentence", "Go to /requests now.", "/requests", `Go to your requests now.`},
		// /requests/10 is a different request: no partial match.
		{"different request", "See /requests/10", "/requests/1", `See /requests/10`},
		// An address that is not where the row goes stays as plain text.
		{"unrelated address", "Policy: https://intranet.test/p", "/requests/1", `Policy: https://intranet.test/p`},
		{"escaped", "<i>x</i> https://budget.test/requests/1 & y", "/requests/1", `&lt;i&gt;x&lt;/i&gt; this request &amp; y`},
		{"line breaks", "a\r\nb", "/requests/1", `a<br>b`},
	}
	for _, tc := range cases {
		if got := string(notifBody(tc.body, tc.href)); got != tc.want {
			t.Errorf("%s: notifBody(%q) = %q, want %q", tc.name, tc.body, got, tc.want)
		}
	}
}

func TestNotifOpenLabelNamesTheTarget(t *testing.T) {
	for href, want := range map[string]string{"/requests/7": "Open request →", "/requests": "Open requests →", "/elsewhere": "Open →", "": ""} {
		if got := notifOpenLabel(href); got != want {
			t.Errorf("notifOpenLabel(%q) = %q, want %q", href, got, want)
		}
	}
}

func TestNotificationCentreRendersFilterStripAndMarksRead(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	returned := seedNotification(t, s, admin.ID, "request_returned", "mention", "Kavita Rao returned PR-2026-000131", "/requests/1")
	seedNotification(t, s, admin.ID, "reminder_pending", "reminder", "PR-2026-000134 has waited 3 days", "/requests/2")
	seedNotification(t, s, admin.ID, "request_approved", "activity", "Kavita Rao approved PR-2026-000128", "/requests/3")
	s.loginAdmin()

	body := s.get("/notifications")
	mustContain(t, "notification centre", body,
		"Kavita Rao returned PR-2026-000131", "PR-2026-000134 has waited 3 days",
		`class="segmented"`, `class="notif-list"`, `class="notif unread"`, `class="n-ico"`, `class="n-main"`,
		"All", "Unread", "Mentions", "Reminders",
	)
	if strings.Contains(body, `class="badge`) {
		t.Fatal("templates must use .pill, never .badge (D5)")
	}

	// The bell badge carries the unread count.
	if !strings.Contains(body, `<span class="dot">3</span>`) {
		t.Fatal("the shell bell does not show the unread count")
	}

	// Scope filters narrow the list.
	mentions := s.get("/notifications?scope=mentions")
	if !strings.Contains(mentions, "Kavita Rao returned") || strings.Contains(mentions, "has waited 3 days") {
		t.Fatal("scope=mentions did not narrow the list")
	}

	// Opening one marks it read and forwards to where it points.
	resp := s.request(http.MethodGet, "/notifications/"+strconvFormat(returned)+"/open", nil, "")
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/requests/1" {
		t.Fatalf("redirect = %q, want the notification's own href", loc)
	}
	_ = responseBody(t, resp)
	unread, err := s.st.UnreadNotificationCount(s.ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unread != 2 {
		t.Fatalf("unread after marking one = %d, want 2", unread)
	}

	// Mark all read.
	resp = s.postForm("/notifications/read", url.Values{})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if unread, err = s.st.UnreadNotificationCount(s.ctx, admin.ID); err != nil {
		t.Fatal(err)
	} else if unread != 0 {
		t.Fatalf("unread after mark-all = %d, want 0", unread)
	}
}

// The centre needs a session and nothing more, but it must not leak another
// user's rows — the store scopes every read to the caller.
func TestNotificationCentreNeverShowsAnotherUsersRows(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	adminsRow := seedNotification(t, s, admin.ID, "request_approved", "activity", "Admin only secret", "/requests/1")

	hash, err := auth.HashPassword("EntryPassword123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.CreateUser(s.ctx, "nosy@example.test", "Nosy", hash, "data_entry", true); err != nil {
		t.Fatal(err)
	}
	s.login("nosy@example.test", "EntryPassword123")

	body := s.get("/notifications")
	if strings.Contains(body, "Admin only secret") {
		t.Fatal("the centre leaked another user's notification")
	}
	// And it cannot be opened or marked read by guessing its id.
	resp := s.request(http.MethodGet, "/notifications/"+strconvFormat(adminsRow)+"/open", nil, "")
	requireStatus(t, resp, http.StatusNotFound)
	_ = responseBody(t, resp)
	unread, err := s.st.UnreadNotificationCount(s.ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unread != 1 {
		t.Fatal("another user's notification was marked read through the handler")
	}
}

// The destination comes from the stored row, never from the request, so a
// query string cannot aim the redirect anywhere.
func TestNotificationOpenRedirectsToTheStoredHrefOnly(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	id := seedNotification(t, s, admin.ID, "request_approved", "activity", "Row", "/requests/1")
	s.loginAdmin()
	resp := s.request(http.MethodGet, "/notifications/"+strconvFormat(id)+"/open?href=https://evil.test/steal", nil, "")
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/requests/1" {
		t.Fatalf("redirect = %q, want the stored href", loc)
	}
	_ = responseBody(t, resp)
}

func TestNotificationCentreRequiresASession(t *testing.T) {
	s := newAppTestServer(t)
	resp := s.request(http.MethodGet, "/notifications", nil, "")
	if resp.StatusCode != http.StatusSeeOther && resp.StatusCode != http.StatusFound {
		t.Fatalf("signed-out status = %d, want a redirect to login", resp.StatusCode)
	}
	_ = responseBody(t, resp)
}

func TestAdminNotificationsScreenSavesAndBlocksUnprivileged(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()

	body := s.get("/admin/notifications")
	if !strings.Contains(body, "The mail server password is set on the server by whoever installed DOSA") {
		t.Fatal("the rules screen must document the server-only SMTP password")
	}
	// The screen names no setting of the server's (FIX3): "Fervid" is not
	// the product's name on screen.
	if strings.Contains(body, "FERVID_SMTP_PASSWORD") {
		t.Fatal("the rules screen must not show the server's variable name")
	}
	if strings.Contains(body, `type="password"`) {
		t.Fatal("the rules screen must not render a password input")
	}
	mustContain(t, "rules screen event", body,
		"request_submitted", "request_edited", "request_returned", "request_rejected",
		"request_approved", "request_urgent", "request_on_hold", "request_cancellation_requested",
		"payment_settled", "payment_partial_review", "reminder_pending", "reminder_stale_reservation",
	)
	mustContain(t, "rules screen design-system markup", body,
		`class="t-cards"`, `class="pill good no-dot"`, `data-label="In-app"`, `data-label="Goes to"`,
		`data-label="Fixed To / CC"`, `class="overlay"`, `class="sheet"`, `class="sh-head"`,
		`class="sh-body stack-12"`, `class="sh-foot"`, `class="checkline"`, `class="hint"`,
		"Send a test email",
	)
	if strings.Contains(body, `class="badge`) {
		t.Fatal("templates must use .pill, never .badge (D5)")
	}
	// require_attachments and the reminder thresholds live on Configuration.
	for _, gone := range []string{`name="require_attachments"`, `name="reminder_pending_days"`} {
		if strings.Contains(body, gone) {
			t.Fatalf("%s belongs to the Configuration screen, not the rules screen", gone)
		}
	}
	assertTCardsLabelled(t, body)

	// Saving a rule round-trips.
	resp := s.postForm("/admin/notifications/events/request_approved", url.Values{
		"email_enabled": {"on"}, "include_requester": {"on"}, "to_recipients": {"ops@example.test"},
		"subject_template": {"{{number}} approved"}, "body_template": {"{{approved_amount}} to {{payee}}"},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	got, err := s.st.NotificationSetting(s.ctx, "request_approved")
	if err != nil {
		t.Fatal(err)
	}
	if !got.EmailEnabled || !got.IncludeRequester || got.ToRecipients != "ops@example.test" {
		t.Fatalf("saved rule = %#v", got)
	}

	// A typo in a template is refused at save time, not stored.
	resp = s.postForm("/admin/notifications/events/request_approved", url.Values{
		"subject_template": {"{{nope}}"}, "body_template": {"b"},
	})
	requireStatus(t, resp, http.StatusBadRequest)
	_ = responseBody(t, resp)
	after, err := s.st.NotificationSetting(s.ctx, "request_approved")
	if err != nil {
		t.Fatal(err)
	}
	if after.SubjectTemplate != "{{number}} approved" {
		t.Fatalf("a rejected template was stored anyway: %q", after.SubjectTemplate)
	}

	// SMTP settings save, and no password key is ever written.
	resp = s.postForm("/admin/notifications/smtp", url.Values{
		"smtp_host": {"smtp.example.test"}, "smtp_port": {"465"}, "base_url": {"https://budget.example.test"},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	mail, err := s.st.GetMailSettings(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if mail.SMTPHost != "smtp.example.test" || mail.SMTPPort != 465 {
		t.Fatalf("smtp settings = %#v", mail)
	}
}

// Each result on the notification rules screen is shown once, worded for what
// actually happened (a failed test email is not a failed save), and a rule
// refused for a bad field reopens its sheet with what the admin typed.
func TestAdminNotificationsShowsEachResultOnceAndKeepsARefusedRule(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()

	// No SMTP host is configured, so the test send fails: one error, no
	// "did not save" heading for something that was never a save.
	resp := s.postForm("/admin/notifications/test", url.Values{"test_to": {"x@example.test"}})
	body := responseBody(t, resp)
	if n := strings.Count(body, "The test email could not be sent"); n != 1 {
		t.Fatalf("the test-email failure is shown %d times, want once", n)
	}
	if strings.Contains(body, "That did not save") {
		t.Fatal("a failed test email is reported as a failed save")
	}

	// A refused rule: one message, inside the sheet, which comes back open with
	// the admin's own text in it; the stored rule and the other sheets are
	// untouched.
	resp = s.postForm("/admin/notifications/events/request_approved", url.Values{
		"email_enabled": {"on"}, "to_recipients": {"ops@example.test"},
		"subject_template": {"Hello {{numbr}}"}, "body_template": {"typed body {{number}}"},
	})
	requireStatus(t, resp, http.StatusBadRequest)
	body = responseBody(t, resp)
	if n := strings.Count(strings.ToLower(body), "unknown template field(s): numbr"); n != 1 {
		t.Fatalf("the refused-rule error is shown %d times, want once", n)
	}
	if !strings.Contains(body, `<div class="overlay" id="ev-request_approved" data-open-on-load>`) {
		t.Fatal("the refused rule's sheet is not served open")
	}
	if !strings.Contains(body, `<div class="overlay" id="ev-request_submitted" popover>`) {
		t.Fatal("another event's sheet was reopened too")
	}
	for _, want := range []string{`value="Hello {{numbr}}"`, `typed body {{number}}</textarea>`, `value="ops@example.test"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("the reopened sheet lost what the admin typed: missing %s", want)
		}
	}
	stored, err := s.st.NotificationSetting(s.ctx, "request_approved")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored.SubjectTemplate, "numbr") || stored.ToRecipients == "ops@example.test" {
		t.Fatalf("a refused rule was stored: %#v", stored)
	}
}

func TestAdminNotificationsBlocksUnprivileged(t *testing.T) {
	s := newAppTestServer(t)
	hash, err := auth.HashPassword("EntryPassword123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.CreateUser(s.ctx, "noadmin@example.test", "No Admin", hash, "data_entry", true); err != nil {
		t.Fatal(err)
	}
	s.login("noadmin@example.test", "EntryPassword123")
	resp := s.request(http.MethodGet, "/admin/notifications", nil, "")
	requireStatus(t, resp, http.StatusForbidden)
	_ = responseBody(t, resp)
	post := s.postForm("/admin/notifications/events/request_approved", url.Values{"email_enabled": {"on"}})
	requireStatus(t, post, http.StatusForbidden)
	_ = responseBody(t, post)
}

// The hooks are the part most likely to rot: a handler can be refactored and
// quietly stop notifying anyone. This drives the real approve route and asserts
// the requester ends up with an in-app row.
func TestApprovingARequestNotifiesTheRequester(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	_, headID := s.seedHead("Notify")
	projectID := projectOf(t, s, headID)
	hash, err := auth.HashPassword("EntryPassword123")
	if err != nil {
		t.Fatal(err)
	}
	requesterID, err := s.st.CreateUser(s.ctx, "rq@example.test", "Rhea", hash, "data_entry", true)
	if err != nil {
		t.Fatal(err)
	}
	requester, err := s.st.UserByID(s.ctx, requesterID)
	if err != nil {
		t.Fatal(err)
	}
	reqID, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{
		Treatment: "budget", Type: "reimbursement", ShortTitle: "Team lunch",
		ProjectID: projectID, HeadID: headID, Amount: 50000, Purpose: "team lunch",
		ExpenseDate: "2026-07-21", ManagerID: admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The seeded rule addresses the requester; email stays off so this proves
	// the in-app channel on its own.
	if err := s.st.SetNotificationSetting(s.ctx, admin, store.NotificationSetting{
		Event: "request_approved", IncludeRequester: true,
		SubjectTemplate: "{{number}} approved", BodyTemplate: "{{approved_amount}}",
	}); err != nil {
		t.Fatal(err)
	}

	s.loginAdmin()
	resp := s.submitScreen(fmt.Sprintf("/requests/%d/approve", reqID), url.Values{
		"approved_amount": {"500.00"}, "note": {"ok"},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)

	rows, err := s.st.ListNotifications(s.ctx, store.NotificationFilter{UserID: requesterID})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("requester in-app rows after approval = %d, want 1 — the approve hook is not firing", len(rows))
	}
	if !strings.Contains(rows[0].Title, "approved") {
		t.Fatalf("in-app title = %q", rows[0].Title)
	}
}

// The notification centre pages its list and says how many rows it is showing
// out of the total, so a long list is never cut off without notice.
func TestNotificationCentreNeverTruncatesInSilence(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	const total = 105
	for i := 1; i <= total; i++ {
		seedNotification(t, s, admin.ID, "request_approved", "activity",
			fmt.Sprintf("Notice %03d", i), fmt.Sprintf("/requests/%d", i))
	}
	s.loginAdmin()

	first := s.get("/notifications")
	if n := strings.Count(first, `<a class="notif`); n != notificationPageSize {
		t.Fatalf("the first page drew %d rows, want %d", n, notificationPageSize)
	}
	for _, want := range []string{
		"100 of 105 shown",
		"Showing 1–100 of 105",
		`href="/notifications?scope=all&amp;offset=100"`,
		"Older",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("the centre does not admit its cap: %q missing from %s", want, firstLines(first))
		}
	}
	if strings.Contains(first, "Newer") {
		t.Fatal("the first page offers a newer page")
	}
	// Ordered newest first, so the five oldest are the ones held back.
	if strings.Contains(first, "Notice 001") || !strings.Contains(first, "Notice 105") {
		t.Fatal("the first page is not the newest 100")
	}

	rest := s.get("/notifications?scope=all&offset=100")
	if n := strings.Count(rest, `<a class="notif`); n != 5 {
		t.Fatalf("the second page drew %d rows, want 5", n)
	}
	mustContain(t, "the second page", rest, "Showing 101–105 of 105", "Notice 001", "Notice 005", "Newer")
	if strings.Contains(rest, "Older") {
		t.Fatal("the last page offers an older page")
	}
	// The scope rides along, so a page boundary never widens the filter. Every
	// row seeded here is activity, so mentions has none of them and says so
	// without a pager at all.
	mentions := s.get("/notifications?scope=mentions")
	if strings.Contains(mentions, "Showing ") {
		t.Fatalf("an uncapped list rendered a pager: %s", firstLines(mentions))
	}
}
