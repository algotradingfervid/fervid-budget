package app

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// a5Comments adds n comments to request id as author.
func a5Comments(t *testing.T, s *appTestServer, author store.User, id int64, n int) {
	t.Helper()
	for i := range n {
		if _, err := s.st.AddRequestComment(s.ctx, author, id, fmt.Sprintf("question %d", i)); err != nil {
			t.Fatal(err)
		}
	}
}

// QUA-02 (R5-6): the Accounts Manager's approve-and-assign line keeps its net
// to transfer and quoted note on the request page, and the partial-review
// history keeps its events, however many comments the request has.
func TestA5HistoryKeepsEventsBehindManyComments(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("A5Thread")
	raiser := s.seedRequester("a5.raiser@example.test", "A5 Raiser", "A5RaiserPass1")
	approver := s.seedManager("a5.mgr@example.test", "A5 Approver", "A5ApproverPass1")
	id := s.seedApprovedRequest(51, raiser.ID, approver.ID, headID, 6400000)
	if err := s.st.RecordAudit(s.ctx, store.AuditInput{ActorID: &admin.ID, ActorName: admin.Name, Action: "accounts_approve",
		EntityType: "payment_request", EntityID: &id, Summary: admin.Name + " approved it for payment",
		After: map[string]any{"Amount": 6400000, "AssignNote": "A5-ASSIGN-NOTE"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.st.RecordAudit(s.ctx, store.AuditInput{ActorID: &admin.ID, ActorName: admin.Name, Action: "update",
		EntityType: "payment_request", EntityID: &id, Summary: "A5-EVENT-MARK"}); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	s.seedPartialReview(id, headID, "Vendor short-shipped")
	// Positive control: both show before the comments.
	if body := s.get(fmt.Sprintf("/requests/%d", id)); !strings.Contains(body, "A5-ASSIGN-NOTE") || !strings.Contains(body, "Net to transfer") {
		t.Fatal("fixture: the request page does not show the approve-and-assign body")
	}
	if body := s.get(fmt.Sprintf("/requests/%d/partial-review", id)); !strings.Contains(body, "A5-EVENT-MARK") {
		t.Fatal("fixture: the partial-review history does not show the event")
	}
	a5Comments(t, s, admin, id, 210)
	body := s.get(fmt.Sprintf("/requests/%d", id))
	if !strings.Contains(body, "A5-ASSIGN-NOTE") || !strings.Contains(body, "Net to transfer") {
		t.Error("after 210 comments the request page lost the approve-and-assign body")
	}
	if !strings.Contains(body, "question 209") || !strings.Contains(body, "question 0") {
		t.Error("the request page lost comments")
	}
	if body := s.get(fmt.Sprintf("/requests/%d/partial-review", id)); !strings.Contains(body, "A5-EVENT-MARK") {
		t.Error("after 210 comments the partial-review history lost the event")
	}
}

// a5DismissedRequestMail plants a failed email about request id and, when
// dismiss is set, has admin dismiss it, which audits its subject.
func a5FailedRequestMail(t *testing.T, s *appTestServer, admin store.User, id int64, subject string, dismiss bool) {
	t.Helper()
	at := time.Now().Add(-time.Hour)
	if err := s.st.EnqueueMail(s.ctx, store.OutboxMail{To: []string{"a5.raiser@example.test"}, Subject: subject, Event: "request_submitted", RequestID: id}, at); err != nil {
		t.Fatal(err)
	}
	m, ok, err := s.st.ClaimNextMail(s.ctx, at, at)
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if err := s.st.MarkMailAttemptFailed(s.ctx, m, at, at, true, "SMTP destination is not public"); err != nil {
		t.Fatal(err)
	}
	if dismiss {
		if err := s.st.DismissFailedMail(s.ctx, admin, m.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// ACC-02 (R5-6): /audit hides the audit row of a dismissed email about a
// request from an audit:view holder the request itself refuses.
func TestA5AuditLogHidesMailRowsAboutHiddenRequests(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("A5Mail")
	raiser := s.seedRequester("a5.raiser@example.test", "A5 Raiser", "A5RaiserPass1")
	id := s.seedApprovedRequest(7, raiser.ID, admin.ID, headID, 77777700)
	a5FailedRequestMail(t, s, admin, id, "PR-2026-000007 A5-SECRET-SUBJECT", true)
	s.seedProbeUser("a5.aud@example.test", "A5 Auditor", "A5AuditorPass1", "a5-audit",
		[]store.Grant{{Resource: "audit", Action: "view"}}, nil)
	s.login("a5.aud@example.test", "A5AuditorPass1")
	resp := s.request(http.MethodGet, "/requests/"+strconvFormat(id), nil, "")
	if resp.StatusCode == http.StatusOK {
		t.Fatal("fixture is wrong: the auditor can open the request")
	}
	_ = responseBody(t, resp)
	body := s.get("/audit?entity=mail_outbox")
	if strings.Contains(body, "A5-SECRET-SUBJECT") || strings.Contains(body, "a5.raiser@example.test") {
		t.Fatal("the audit log showed a request's email to a reader the request refuses")
	}
	// Positive control: the administrator, who sees every request, sees it.
	s.loginAdmin()
	if body := s.get("/audit?entity=mail_outbox"); !strings.Contains(body, "A5-SECRET-SUBJECT") {
		t.Fatal("the administrator lost the mail row")
	}
}

// ACC-02 (R5-6): the failed-mail list on the notification rules screen blanks
// the subject of an email about a request the reader may not see.
func TestA5FailedMailListBlanksHiddenRequests(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("A5List")
	raiser := s.seedRequester("a5.raiser@example.test", "A5 Raiser", "A5RaiserPass1")
	id := s.seedApprovedRequest(8, raiser.ID, admin.ID, headID, 88888800)
	a5FailedRequestMail(t, s, admin, id, "PR-2026-000008 A5-SECRET-SUBJECT", false)
	s.seedProbeUser("a5.mv@example.test", "A5 Viewer", "A5ViewerPass1", "a5-notif",
		[]store.Grant{{Resource: "notification", Action: "view"}}, nil)
	s.login("a5.mv@example.test", "A5ViewerPass1")
	body := s.get("/admin/notifications")
	if strings.Contains(body, "A5-SECRET-SUBJECT") {
		t.Fatal("the failed-mail list showed a request's subject to a reader the request refuses")
	}
	if !strings.Contains(body, "An email about a request you cannot open") || !strings.Contains(body, "SMTP destination is not public") {
		t.Fatal("the failed-mail list dropped the hidden email instead of blanking it")
	}
	// Positive control: the administrator sees the subject.
	s.loginAdmin()
	if body := s.get("/admin/notifications"); !strings.Contains(body, "A5-SECRET-SUBJECT") {
		t.Fatal("the administrator lost the failed email's subject")
	}
}

// QUA-02, lead's follow-up: a linked payment's "Full trail, request to
// payment" keeps the request's events and its comment lines, however many
// comments the request has.
func TestA5PaymentFullTrailKeepsEventsAndComments(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("A5Trail")
	raiser := s.seedRequester("a5.raiser@example.test", "A5 Raiser", "A5RaiserPass1")
	approver := s.seedManager("a5.mgr@example.test", "A5 Approver", "A5ApproverPass1")
	id := s.seedApprovedRequest(52, raiser.ID, approver.ID, headID, 6400000)
	if err := s.st.RecordAudit(s.ctx, store.AuditInput{ActorID: &approver.ID, ActorName: approver.Name, Action: "update",
		EntityType: "payment_request", EntityID: &id, Summary: "A5-EVENT-MARK"}); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	s.seedPartialReview(id, headID, "Vendor short-shipped")
	var payID int64
	if err := s.st.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, id).Scan(&payID); err != nil {
		t.Fatal(err)
	}
	a5Comments(t, s, admin, id, 210)
	body := s.get(fmt.Sprintf("/payments/%d", payID))
	if !strings.Contains(body, "Full trail, request to payment") {
		t.Fatal("fixture: the payment page has no full trail")
	}
	if !strings.Contains(body, "A5-EVENT-MARK") {
		t.Error("after 210 comments the full trail lost the request's event")
	}
	if n := strings.Count(body, "Commented on request"); n != 200 {
		t.Errorf("the full trail shows %d comment lines, want the newest 200", n)
	}
}

// Review MINOR 1: a mail_outbox row whose before_json is not JSON neither
// breaks /audit for a scoped reader nor shows to them (fail closed); the
// administrator, who sees the whole log, still loads it.
func TestA5AuditLogSurvivesAMalformedMailRow(t *testing.T) {
	s := newAppTestServer(t)
	for summary, before := range map[string]string{"A5-MALFORMED-MAIL": "not json", "A5-NO-REQUEST-MAIL": `{"RequestID":0}`} {
		if _, err := s.st.DB().Exec(`INSERT INTO audit_log(actor_name,action,entity_type,summary,before_json) VALUES('Test Admin','mail_dismiss','mail_outbox',?,?)`, summary, before); err != nil {
			t.Fatal(err)
		}
	}
	s.seedProbeUser("a5.scoped@example.test", "A5 Scoped", "A5ScopedPass1", "a5-scoped",
		[]store.Grant{{Resource: "audit", Action: "view"}, {Resource: "request", Action: "view"}},
		[]store.ScopeGrant{{Resource: "request", Scope: "own"}})
	s.login("a5.scoped@example.test", "A5ScopedPass1")
	resp := s.request(http.MethodGet, "/audit?entity=mail_outbox", nil, "")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	if strings.Contains(body, "A5-MALFORMED-MAIL") {
		t.Error("a scoped reader sees a mail row whose request cannot be read")
	}
	if !strings.Contains(body, "A5-NO-REQUEST-MAIL") {
		t.Error("a scoped reader lost a mail row about no request")
	}
	s.loginAdmin()
	resp = s.request(http.MethodGet, "/audit?entity=mail_outbox", nil, "")
	requireStatus(t, resp, http.StatusOK)
	if body := responseBody(t, resp); !strings.Contains(body, "A5-MALFORMED-MAIL") {
		t.Error("the administrator lost the malformed mail row")
	}
}
