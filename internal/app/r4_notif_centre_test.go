package app

import (
	"net/http"
	"strings"
	"testing"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// r4notifReplacedReminder writes two reminders to the admin about one request
// and returns the id of the first, which the second replaces.
func r4notifReplacedReminder(t *testing.T, s *appTestServer) int64 {
	t.Helper()
	admin := s.admin()
	res, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payment_requests(number,status,treatment,type,amount,purpose,vendor_payee,requester_id,manager_id,submitted_at,urgent)
		VALUES('PR-2026-000480','pending','budget','vendor_invoice',500000,'Rent','Acme',?,?,CURRENT_TIMESTAMP,0)`, admin.ID, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	reqID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	add := func() int64 {
		t.Helper()
		id, err := s.st.AddNotification(s.ctx, store.Notification{UserID: admin.ID, Event: "reminder_pending",
			RequestID: &reqID, Title: "Reminder: PR-2026-000480", Href: "/requests/" + strconvFormat(reqID)})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := add()
	add()
	return first
}

// R4-6 follow-up: opening a reminder that a newer one replaced goes to the
// centre with a sentence, not to a 404.
func TestR4NotifOpeningAReplacedReminderSaysSo(t *testing.T) {
	s := newAppTestServer(t)
	first := r4notifReplacedReminder(t, s)
	s.loginAdmin()
	resp := s.request(http.MethodGet, "/notifications/"+strconvFormat(first)+"/open", nil, "")
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/notifications?replaced=1" {
		t.Fatalf("redirect = %q, want /notifications?replaced=1", loc)
	}
	_ = responseBody(t, resp)
	mustContain(t, "the centre after a replaced reminder", s.get("/notifications?replaced=1"), "That reminder was replaced by a newer one")
}

// Another user's replaced reminder, and an id that never existed, still
// answer 404, so nobody learns which ids belong to someone else.
func TestR4NotifReplacedReminderOfAnotherUserIs404(t *testing.T) {
	s := newAppTestServer(t)
	first := r4notifReplacedReminder(t, s)
	hash, err := auth.HashPassword("EntryPassword123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.CreateUser(s.ctx, "nosy@example.test", "Nosy", hash, "data_entry", true); err != nil {
		t.Fatal(err)
	}
	s.login("nosy@example.test", "EntryPassword123")
	for _, id := range []int64{first, 999999} {
		resp := s.request(http.MethodGet, "/notifications/"+strconvFormat(id)+"/open", nil, "")
		requireStatus(t, resp, http.StatusNotFound)
		_ = responseBody(t, resp)
	}
}

// r4notifSeedMany writes n activity notifications for userID in one statement,
// titled "Notice 00001" (oldest) to "Notice n" (newest).
func r4notifSeedMany(t *testing.T, s *appTestServer, userID int64, n int) {
	t.Helper()
	if _, err := s.st.DB().ExecContext(s.ctx, `WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM k WHERE i<?)
		INSERT INTO notifications(user_id,event,kind,title,body,href)
		SELECT ?, 'request_approved', 'activity', printf('Notice %05d', i), 'detail line', '/requests' FROM k`, n, userID); err != nil {
		t.Fatal(err)
	}
}

// QUA-06: every row of a long inbox can be reached, the oldest included, and
// "Older" is not offered on the last page.
func TestR4NotifCentreReachesTheOldestRows(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	r4notifSeedMany(t, s, admin.ID, 10150)
	s.loginAdmin()

	page := s.get("/notifications?scope=all&offset=10100")
	if n := strings.Count(page, `<a class="notif`); n != 50 {
		t.Fatalf("the page at offset 10100 drew %d rows, want the oldest 50", n)
	}
	mustContain(t, "the last page", page, "Showing 10101–10150 of 10150", "Notice 00001", "Notice 00050", "Newer")
	if strings.Contains(page, "Older") {
		t.Fatal("the last page offers an older page")
	}
}

// QUA-06: a stale offset past the end shows the last page, not an empty one or
// a page that links to itself.
func TestR4NotifCentreStaleOffsetShowsTheLastPage(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	r4notifSeedMany(t, s, admin.ID, 150)
	s.loginAdmin()

	page := s.get("/notifications?scope=all&offset=900")
	if n := strings.Count(page, `<a class="notif`); n != 50 {
		t.Fatalf("a stale offset drew %d rows, want the last page of 50", n)
	}
	mustContain(t, "a stale offset", page, "Showing 101–150 of 150", "50 of 150 shown", "Notice 00001",
		`href="/notifications?scope=all&amp;offset=0"`)
	if strings.Contains(page, "Older") {
		t.Fatal("the last page offers an older page")
	}
}

// Positive control: a middle page offers both directions.
func TestR4NotifCentreMiddlePageOffersBothWays(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	r4notifSeedMany(t, s, admin.ID, 250)
	s.loginAdmin()

	page := s.get("/notifications?scope=all&offset=100")
	mustContain(t, "the middle page", page, "Showing 101–200 of 250", "Newer", "Older",
		`href="/notifications?scope=all&amp;offset=200"`)
}
