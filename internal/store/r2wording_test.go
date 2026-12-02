package store

import (
	"strings"
	"testing"
)

// v78 rewrites the cancellation-declined and assigned-to-pay bodies only
// while an administrator has not edited them (r2a-L05, r2d-L05).
func TestR2WordingNoticeWordingMigration(t *testing.T) {
	s := newTestStore(t)
	body := func(event string) string {
		var b string
		if err := s.DB().QueryRow(`SELECT body_template FROM notification_settings WHERE event=?`, event).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	run := func() {
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upNoticeWording(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	for event, old := range v78OldBodies {
		if got := body(event); got == old {
			t.Fatalf("fresh %s body is the old wording", event)
		}
		if _, err := s.DB().Exec(`UPDATE notification_settings SET body_template=? WHERE event=?`, old, event); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if got := body("request_cancellation_declined"); !strings.Contains(got, "It is {{after_decline}}.") {
		t.Errorf("declined body after v78 = %q", got)
	}
	if got := body("request_assigned"); strings.Contains(got, "reviewed") {
		t.Errorf("assigned body after v78 = %q", got)
	}
	if _, err := s.DB().Exec(`UPDATE notification_settings SET body_template='Our own words' WHERE event='request_assigned'`); err != nil {
		t.Fatal(err)
	}
	run()
	if got := body("request_assigned"); got != "Our own words" {
		t.Errorf("edited body after v78 = %q, want it kept", got)
	}
	if !strings.HasPrefix(AfterDecline("approved", true, ""), "back on hold") || !strings.Contains(AfterDecline("processing", false, "Arun"), "Arun") {
		t.Error("AfterDecline does not follow the state")
	}
}

// r2a-L08, r2a-U1 in the store: ReraiseRequest refuses a statutory copy over
// a retired split head or category with ReraiseBlocker's sentence.
func TestR2WordingStatutoryReraiseBlocker(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := seedStatutoryParty(t, s)
	id, err := s.CreateRequest(ctx, p.am, p.epfInput())
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, s, `UPDATE payment_requests SET status='rejected' WHERE id=?`, id)
	req, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, s, `UPDATE heads SET active=0 WHERE id=?`, p.metHead)
	why, err := s.ReraiseBlocker(ctx, req)
	if err != nil || why != "Its budget head Site staff has been retired. Raise a new request against an open head." {
		t.Fatalf("blocker = %q (%v)", why, err)
	}
	if _, _, err := s.ReraiseRequest(ctx, p.am, id, 0, ""); err == nil || !strings.Contains(err.Error(), why) {
		t.Fatalf("re-raise = %v, want %q", err, why)
	}
	execSQL(t, s, `UPDATE heads SET active=1 WHERE id=?`, p.metHead)
	execSQL(t, s, `UPDATE statutory_categories SET active=0 WHERE code='epf'`)
	if why, err := s.ReraiseBlocker(ctx, req); err != nil || !strings.HasPrefix(why, "Its statutory category ") {
		t.Fatalf("category blocker = %q (%v)", why, err)
	}
	execSQL(t, s, `UPDATE statutory_categories SET active=1 WHERE code='epf'`)
	if why, err := s.ReraiseBlocker(ctx, req); err != nil || why != "" {
		t.Fatalf("open blocker = %q (%v)", why, err)
	}
}
