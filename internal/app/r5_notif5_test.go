package app

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// notif5GoesTo is the "Goes to" cell and the sheet subtitle of one event on
// the rules screen.
func notif5GoesTo(t *testing.T, body, event string) (cell, sub string) {
	t.Helper()
	row := regexp.MustCompile(`(?s)<span class="t-sub">` + event + `</span></td>.*?<td data-label="Goes to">([^<]*)</td>`).FindStringSubmatch(body)
	head := regexp.MustCompile(`(?s)id="ev-` + event + `".*?<span class="sh-sub">([^<]*)</span>`).FindStringSubmatch(body)
	if row == nil || head == nil {
		t.Fatalf("no Goes to for %s on the rules screen", event)
	}
	return row[1], head[1]
}

// INT-05 (R5-5): "Goes to" is built from the switches the rule was saved
// with, on the row and on the sheet. The seeded rule reads as before
// (positive control).
func TestNOTIF5GoesToFollowsTheSavedSwitches(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	if cell, sub := notif5GoesTo(t, s.get("/admin/notifications"), "request_approved"); cell != "Requester &#43; Accounts group" || sub != cell {
		t.Fatalf("seeded Approved rule reads %q / %q, want Requester + Accounts group", cell, sub)
	}
	resp := s.postForm("/admin/notifications/events/request_approved", url.Values{
		"include_accounts": {"on"}, "subject_template": {"{{number}} approved"}, "body_template": {"b"},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	if cell, sub := notif5GoesTo(t, s.get("/admin/notifications"), "request_approved"); cell != "Accounts group" || sub != cell {
		t.Fatalf("after clearing the requester, Approved reads %q / %q, want Accounts group", cell, sub)
	}
}

// INP-05 (R5-5): a refused rule's reason is a sentence in the sheet, and the
// sheet keeps what was typed. A good template still saves (positive control).
func TestNOTIF5RuleSheetRefusalIsASentence(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.postForm("/admin/notifications/events/request_submitted", url.Values{
		"include_manager": {"on"}, "subject_template": {"Hello {{bogus}}"}, "body_template": {"typed body"},
	})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	if !strings.Contains(body, "<p>Unknown template field(s): bogus.</p>") {
		t.Fatal("the refused rule's reason is not shown as a sentence")
	}
	if !strings.Contains(body, `value="Hello {{bogus}}"`) || !strings.Contains(body, ">typed body</textarea>") {
		t.Fatal("the refused sheet lost what was typed")
	}
	resp = s.postForm("/admin/notifications/events/request_submitted", url.Values{
		"include_manager": {"on"}, "subject_template": {"Hello {{number}}"}, "body_template": {"typed body"},
	})
	requireStatus(t, resp, http.StatusSeeOther)
}
