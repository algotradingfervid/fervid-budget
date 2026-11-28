package app

import (
	"bytes"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// Review follow-ups for POLISH-A.

// The Request cancellation button and the lock banner's offer follow
// PageData.MayAskCancellation, the one home of the rule, and nothing else.
func TestR1PolishACancellationButtonFollowsMayAskCancellation(t *testing.T) {
	perms := store.NewPermissionSet(nil, nil) // grants nothing, so only the flag can show it
	req := store.Request{ID: 7, Status: "approved", RequesterID: 3}
	page := func(may bool) string {
		return r1PolishARender(t, "request_detail", PageData{Perms: perms, User: store.User{ID: 3},
			Request2: req, MayAskCancellation: may})
	}
	mustContain(t, "flag set", page(true), `href="/requests/7/cancel">Request cancellation</a>`, "ask for it to be cancelled")
	mustNotContain(t, "flag clear", page(false), `href="/requests/7/cancel"`, "ask for it to be cancelled")
}

// A refused role save shows the posted name only in the name field; the
// card heading and the Copy and Delete dialogs keep the stored name.
func TestR1PolishARefusedRoleSaveKeepsStoredNameInHeadings(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	requireStatus(t, s.postForm("/roles/new", url.Values{"name": {"Site Staff"}}), http.StatusSeeOther)
	roleID := s.roleIDByName(t, "Site Staff")
	resp := s.postForm("/roles", url.Values{"role_id": {roleID}, "name": {"Admin"}, "perm": {"request:view"}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refused rename", body, `id="rname" name="name" value="Admin"`,
		"<h2>Site Staff</h2>", "<h2>Copy Site Staff</h2>", "Delete Site Staff?")
	mustNotContain(t, "refused rename", body, "Delete Admin?", "<h2>Admin</h2>", "Copy Admin")
}

// waitingOn needs the reader's permissions: a template that leaves them out
// fails when it is drawn, so no screen can quietly fall back to the neutral
// wording.
func TestR1PolishAWaitingOnRequiresPermissions(t *testing.T) {
	data := map[string]any{"R": store.Request{Status: "approved"}, "P": store.NewPermissionSet(nil, nil)}
	run := func(text string) error {
		tpl := template.Must(template.New("t").Funcs(templateFuncs()).Parse(text))
		return tpl.Execute(&bytes.Buffer{}, data)
	}
	if err := run(`{{(waitingOn .R 1).Text}}`); err == nil || !strings.Contains(err.Error(), "waitingOn") {
		t.Fatalf("waitingOn without permissions = %v, want an error", err)
	}
	// Positive control: with them it draws.
	if err := run(`{{(waitingOn .R 1 .P).Text}}`); err != nil {
		t.Fatal(err)
	}
}
