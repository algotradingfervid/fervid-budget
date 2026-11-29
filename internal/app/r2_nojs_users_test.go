package app

import (
	"fmt"
	"strings"
	"testing"
)

// R2-18: without JavaScript the users screen's Edit button asks for
// /users?edit={id}, which serves that user's sheet open with the approver
// list already filled and the saved approver chosen. Without the list, a
// save posted the lone "None" and cleared the default approver.
func TestR2NojsUserEditSheetServedOpenWithApprovers(t *testing.T) {
	s := newAppTestServer(t)
	approver := s.seedManager("r2nojs-apr@example.test", "Nojs Approver", "StrongTestPassword!42")
	subject := s.seedRequester("r2nojs-sub@example.test", "Nojs Subject", "StrongTestPassword!42")
	other := s.seedRequester("r2nojs-oth@example.test", "Nojs Other", "StrongTestPassword!42")
	if err := s.st.SetUserDefaultApprover(s.ctx, s.admin(), subject.ID, approver.ID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()

	body := s.get(fmt.Sprintf("/users?edit=%d", subject.ID))
	mustContain(t, "the edited user's sheet", body,
		fmt.Sprintf(`<div class="overlay" id="user-%d" data-open-on-load>`, subject.ID),
		fmt.Sprintf(`<option value="%d" selected>Nojs Approver</option>`, approver.ID),
		// Its Cancel goes back to the plain page.
		fmt.Sprintf(`<a class="btn outline" href="/users" data-close="user-%d">Cancel</a>`, subject.ID))
	// The user is never offered as their own approver.
	sheet := body[strings.Index(body, fmt.Sprintf(`id="user-%d"`, subject.ID)):]
	sheet = sheet[:strings.Index(sheet, "</select>")]
	mustNotContain(t, "the edited user's approver list", sheet, fmt.Sprintf(`<option value="%d"`, subject.ID))
	// No other user's sheet is drawn (PERF-08): one list per page.
	mustNotContain(t, "another user's sheet", body, fmt.Sprintf(`id="user-%d"`, other.ID))
	if n := strings.Count(body, `name="default_approver_id"`); n != 1 {
		t.Fatalf("%d sheets carry a filled approver list, want 1", n)
	}

	// Positive control: the plain page draws no edit sheet, and each Edit
	// button asks for its own user's.
	plain := s.get("/users")
	mustNotContain(t, "the plain users screen", plain, fmt.Sprintf(`id="user-%d"`, subject.ID), `name="default_approver_id"`, `data-open-on-load>`)
	mustContain(t, "the plain users screen", plain, fmt.Sprintf(`<input type="hidden" name="edit" value="%d">`, subject.ID))
}
