package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// a5Request plants a pending request raised by requester and routed to
// manager, with its submit audit row.
func a5Request(t *testing.T, s *Store, seq int, requester, manager User, headID int64) int64 {
	t.Helper()
	id := insertRequestRow(t, s, requestRow{
		"number": fmt.Sprintf("PR-2026-%06d", seq), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": 100000,
		"purpose": "Office rent", "vendor_payee": "Acme Landlord", "requester_id": requester.ID, "manager_id": manager.ID,
		"submitted_at": sqlNow,
	})
	if err := s.RecordAudit(t.Context(), AuditInput{ActorID: &requester.ID, ActorName: requester.Name, Action: "submit",
		EntityType: "payment_request", EntityID: &id, Summary: requester.Name + " submitted the request"}); err != nil {
		t.Fatal(err)
	}
	return id
}

// a5ThreadCounts counts the events and comments of a request's thread.
func a5ThreadCounts(t *testing.T, s *Store, id int64) (events, comments int) {
	t.Helper()
	thread, err := s.RequestThread(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range thread {
		switch e.Kind {
		case "event":
			events++
		case "comment":
			comments++
		}
	}
	return events, comments
}

// QUA-02 (R5-6): the history keeps a request's events however many comments,
// uploads and concerns it has: those rows are left out in SQL, before the cap.
func TestA5ThreadKeepsEventsBehindManyComments(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	id := a5Request(t, s, 1, requester, manager, headID)
	// Positive control: one event and no comments before.
	if e, c := a5ThreadCounts(t, s, id); e != 1 || c != 0 {
		t.Fatalf("before comments: events=%d comments=%d, want 1 and 0", e, c)
	}
	for i := range 210 {
		if _, err := s.AddRequestComment(t.Context(), manager, id, fmt.Sprintf("question %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if e, c := a5ThreadCounts(t, s, id); e != 1 || c != 210 {
		t.Fatalf("after 210 comments: events=%d comments=%d, want the submit event kept and 210 comments", e, c)
	}
	events, err := s.RequestEvents(t.Context(), id, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Action != "submit" {
		t.Fatalf("RequestEvents = %+v, want only the submit row", events)
	}
}

// QUA-02 (R5-6): rows of one second are cut and ordered by id, newest first,
// so the cap keeps the newest events and the thread tells them in order.
func TestA5RequestEventsBreakTiesByID(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	id := a5Request(t, s, 1, requester, manager, headID)
	if _, err := s.DB().Exec(`UPDATE audit_log SET created_at='2026-11-01 10:00:00'`); err != nil {
		t.Fatal(err)
	}
	var want []int64
	for i := range 5 {
		res, err := s.DB().Exec(`INSERT INTO audit_log(actor_id,actor_name,action,entity_type,entity_id,summary,created_at)
			VALUES(?,?,'update','payment_request',?,?,'2026-11-01 10:00:00')`, manager.ID, manager.Name, id, fmt.Sprint("edit ", i))
		if err != nil {
			t.Fatal(err)
		}
		n, _ := res.LastInsertId()
		want = append([]int64{n}, want...)
	}
	for _, read := range []struct {
		name string
		f    func() ([]AuditEntry, error)
	}{
		{"RequestEvents", func() ([]AuditEntry, error) { return s.RequestEvents(t.Context(), id, 3) }},
		{"Audit", func() ([]AuditEntry, error) { return s.Audit(t.Context(), "payment_request", id, 3) }},
	} {
		got, err := read.f()
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, e := range got {
			ids = append(ids, e.ID)
		}
		if !slices.Equal(ids, want[:3]) {
			t.Errorf("%s ids = %v, want the newest three by id %v", read.name, ids, want[:3])
		}
	}
}

// a5FailMail queues an email about request requestID (0 for none), gives up
// on it, and returns its id.
func a5FailMail(t *testing.T, s *Store, requestID int64, subject, event string, at time.Time) int64 {
	t.Helper()
	ctx := context.Background()
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"req@example.com"}, Subject: subject, Event: event, RequestID: requestID}, at); err != nil {
		t.Fatal(err)
	}
	m, ok, err := s.ClaimNextMail(ctx, at, at)
	if err != nil || !ok {
		t.Fatalf("claim %s: %v %v", subject, ok, err)
	}
	if err := s.MarkMailAttemptFailed(ctx, m, at, at, true, "SMTP destination is not public"); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

// a5MailAuditSummaries lists the mail_outbox audit rows reader sees, as
// "summary|before_json".
func a5MailAuditRows(t *testing.T, s *Store, reader *AuditReader) []string {
	t.Helper()
	page, err := s.AuditPage(t.Context(), AuditQuery{EntityType: "mail_outbox", Limit: 50, Reader: reader})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range page.Entries {
		out = append(out, e.Summary+"|"+e.BeforeJSON)
	}
	return out
}

// ACC-02 (R5-6): a mail_outbox audit row about a request's email follows that
// request's audit rule; one about no request is shown to every reader.
func TestA5MailAuditRowsFollowTheRequestRule(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	other := seedUser(t, s, "other@example.com", "Ola Other", "data_entry")
	id := a5Request(t, s, 7, requester, manager, headID)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	about := a5FailMail(t, s, id, "PR-2026-000007 needs your approval — ₹1,000.00 to Acme Landlord", "request_submitted", now)
	reset := a5FailMail(t, s, 0, "Reset your password", MailEventPasswordReset, now.Add(time.Minute))
	if err := s.DismissFailedMail(t.Context(), manager, about); err != nil {
		t.Fatal(err)
	}
	if err := s.DismissFailedMail(t.Context(), manager, reset); err != nil {
		t.Fatal(err)
	}
	a5FailMail(t, s, id, "PR-2026-000007 again", "request_submitted", now.Add(2*time.Minute))
	if err := s.DismissAllFailedMail(t.Context(), manager); err != nil {
		t.Fatal(err)
	}
	seesRequest := func(rows []string) bool {
		return slices.ContainsFunc(rows, func(r string) bool { return strings.Contains(r, "PR-2026-000007") })
	}
	for name, c := range map[string]struct {
		reader *AuditReader
		sees   bool
	}{
		"no request:view":        {&AuditReader{ViewerID: other.ID}, false},
		"own scope, not theirs":  {&AuditReader{ViewerID: other.ID, RequestView: true, RequestScope: ScopeOwn}, false},
		"own scope, the raiser":  {&AuditReader{ViewerID: requester.ID, RequestView: true, RequestScope: ScopeOwn}, true},
		"assigned, the approver": {&AuditReader{ViewerID: manager.ID, RequestView: true, RequestScope: ScopeAssigned}, true},
		"all scope":              {&AuditReader{ViewerID: other.ID, RequestView: true, RequestScope: ScopeAll}, true},
		"whole log (nil reader)": {nil, true},
	} {
		rows := a5MailAuditRows(t, s, c.reader)
		if got := seesRequest(rows); got != c.sees {
			t.Errorf("%s: sees the request's email = %v, want %v\n%v", name, got, c.sees, rows)
		}
		// Rows about no request are shown to everyone: the reset email and Dismiss all.
		if !slices.ContainsFunc(rows, func(r string) bool { return strings.Contains(r, "Reset your password") }) ||
			!slices.ContainsFunc(rows, func(r string) bool { return strings.HasSuffix(r, "dismissed 1 failed email|") }) {
			t.Errorf("%s: rows about no request are missing: %v", name, rows)
		}
	}
}

// ACC-02 (R5-6): the failed-mail list blanks the subject and request of an
// email about a request the reader may not see; the rest is listed as it is.
func TestA5FailedMailBlanksRequestsTheReaderCannotSee(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	other := seedUser(t, s, "other@example.com", "Ola Other", "data_entry")
	id := a5Request(t, s, 8, requester, manager, headID)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	a5FailMail(t, s, id, "PR-2026-000008 needs your approval", "request_submitted", now)
	a5FailMail(t, s, 0, "Reset your password", MailEventPasswordReset, now.Add(time.Minute))
	for name, c := range map[string]struct {
		reader *AuditReader
		hidden bool
	}{
		"no request:view":       {&AuditReader{ViewerID: other.ID}, true},
		"own scope, not theirs": {&AuditReader{ViewerID: other.ID, RequestView: true, RequestScope: ScopeOwn}, true},
		"own scope, the raiser": {&AuditReader{ViewerID: requester.ID, RequestView: true, RequestScope: ScopeOwn}, false},
		"whole log (nil)":       {nil, false},
	} {
		total, list, err := s.FailedMail(t.Context(), c.reader, 10)
		if err != nil {
			t.Fatal(err)
		}
		if total != 2 || len(list) != 2 {
			t.Fatalf("%s: total=%d listed=%d, want 2 and 2", name, total, len(list))
		}
		reset, about := list[0], list[1]
		if reset.Subject != "Reset your password" || reset.RequestHidden {
			t.Errorf("%s: the reset email = %+v, want it listed as it is", name, reset)
		}
		if c.hidden {
			if about.Subject != "" || about.RequestID != 0 || !about.RequestHidden {
				t.Errorf("%s: the request's email = %+v, want subject and request blanked", name, about)
			}
		} else if about.Subject != "PR-2026-000008 needs your approval" || about.RequestID != id || about.RequestHidden {
			t.Errorf("%s: the request's email = %+v, want it listed as it is", name, about)
		}
		// Recipients, error and id stay: the admin still retries or dismisses it.
		if about.ID == 0 || len(about.To) != 1 || about.LastError == "" {
			t.Errorf("%s: the request's email lost its id, recipients or error: %+v", name, about)
		}
	}
}

// a5AuditRow writes an audit row with the given actor.
func a5AuditRow(t *testing.T, s *Store, actorID *int64, actorName any, createdAt string) {
	t.Helper()
	if _, err := s.DB().Exec(`INSERT INTO audit_log(actor_id,actor_name,action,entity_type,summary,created_at) VALUES(?,?,'update','project','x',?)`,
		actorID, actorName, createdAt); err != nil {
		t.Fatal(err)
	}
}

// PERF-05 (R5-6): the actor filter reads the names through the actor index
// and still matches what it matched before: a substring of the stored
// actor_name, ASCII letters folded, rows without an actor id included.
func TestA5AuditActorFilterMatchesAsBefore(t *testing.T) {
	s := newTestStore(t)
	padma := seedUser(t, s, "padma@example.com", "Padma Rao", "admin")
	for i, name := range []any{"Padma Rao", "PADMA Iyer", "Padma Rao (old name)", "Émile Admin", "Fervid Budget", "flood@x.test", nil, ""} {
		var actor *int64
		if i < 3 {
			actor = &padma.ID
		}
		for j := range 3 {
			a5AuditRow(t, s, actor, name, fmt.Sprintf("2026-11-%02d 10:00:00", 1+(i*3+j)%20))
		}
	}
	for _, term := range []string{"padma", "PADMA", "rao (old", "Émile", "émile", "budget", "flood", "a", "nobody"} {
		// The old predicate, run straight against the table, is the answer.
		rows, err := s.DB().Query(`SELECT id FROM audit_log WHERE instr(lower(COALESCE(actor_name,'')),lower(?))>0 ORDER BY created_at DESC, id DESC`, term)
		if err != nil {
			t.Fatal(err)
		}
		var want []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			want = append(want, id)
		}
		rows.Close()
		for _, seek := range []bool{true, false} {
			cond, args := auditWhere(AuditQuery{Actor: term}, seek)
			got := a5IDs(t, s, `SELECT id FROM audit_log WHERE `+cond+` ORDER BY created_at DESC, id DESC`, args...)
			if !slices.Equal(got, want) {
				t.Errorf("actor %q (seek %v) finds %v, want %v", term, seek, got, want)
			}
		}
		page, err := s.AuditPage(t.Context(), AuditQuery{Actor: term, Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != len(want) {
			t.Errorf("actor %q: AuditPage total %d, want %d", term, page.Total, len(want))
		}
	}
}

// a5IDs runs query and returns the ids it lists.
func a5IDs(t *testing.T, s *Store, query string, args ...any) []int64 {
	t.Helper()
	rows, err := s.DB().Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// a5Plan is the query plan of query, one line per step.
func a5Plan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	return strings.Join(vendQueryPlan(t, s, query, args...), "\n")
}

// PERF-05 (R5-6): the actor filter's count, and its page when the matches are
// few, read idx_audit_actor_created instead of the whole log or an entity
// type's whole index. When the matches are many the page walks
// idx_audit_created newest first and stops at the page, as it did before,
// rather than sort them all. The pages are AuditPage's own (auditPageSQL).
func TestA5AuditActorFilterSeeksTheActorIndex(t *testing.T) {
	s := newTestStore(t)
	from := time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local)
	for name, c := range map[string]struct {
		q         AuditQuery
		countSeek string
	}{
		"actor":         {AuditQuery{Actor: "Padma"}, "COVERING INDEX idx_audit_actor_created (actor_name=?)"},
		"actor, entity": {AuditQuery{Actor: "Padma", EntityType: "payment_request"}, "COVERING INDEX idx_audit_actor_created (actor_name=? AND entity_type=?)"},
		"actor, dates":  {AuditQuery{Actor: "Padma", From: from, To: from.AddDate(0, 1, 0)}, ""},
		"actor, action": {AuditQuery{Actor: "Padma", Action: "approve"}, "idx_audit_actor_created (actor_name=?)"},
	} {
		cond, args := auditWhere(c.q, true)
		count := a5Plan(t, s, `SELECT COUNT(*) FROM audit_log WHERE `+cond, args...)
		if strings.Contains(count, "SCAN audit_log") || !strings.Contains(count, c.countSeek) {
			t.Errorf("%s: the count does not seek %q:\n%s", name, c.countSeek, count)
		}
		few, fewArgs := auditPageSQL(c.q, auditActorSortMax)
		page := a5Plan(t, s, few+` LIMIT 100 OFFSET 0`, fewArgs...)
		if !strings.Contains(page, "idx_audit_actor_created (actor_name=?") || strings.Contains(page, "SCAN audit_log") {
			t.Errorf("%s: the page for few matches does not seek the actor index:\n%s", name, page)
		}
		many, manyArgs := auditPageSQL(c.q, auditActorSortMax+1)
		dense := a5Plan(t, s, many+` LIMIT 100 OFFSET 0`, manyArgs...)
		if strings.Contains(dense, "idx_audit_actor_created (actor_name=?") || strings.Contains(dense, "TEMP B-TREE FOR ORDER BY") {
			t.Errorf("%s: the page for many matches does not walk the log in date order:\n%s", name, dense)
		}
	}
}

// a5AuditShapes is every query on audit_log the app runs, other than the
// actor filter, as it builds it, with arguments for a plan.
func a5AuditShapes() map[string]struct {
	query string
	args  []any
} {
	out := map[string]struct {
		query string
		args  []any
	}{
		"Audit, one record":    {auditSelectSQL + ` WHERE entity_type=? AND entity_id=? ORDER BY created_at DESC, id DESC LIMIT ?`, []any{"payment_request", 42, 50}},
		"Audit, entity type":   {auditSelectSQL + ` WHERE entity_type=? ORDER BY created_at DESC, id DESC LIMIT ?`, []any{"payment_request", 50}},
		"Audit, whole log":     {auditSelectSQL + ` ORDER BY created_at DESC, id DESC LIMIT ?`, []any{50}},
		"RequestEvents":        {auditSelectSQL + ` WHERE entity_type='payment_request' AND entity_id=? AND ` + threadEventSQL + ` ORDER BY created_at DESC, id DESC LIMIT ?`, []any{42, 200}},
		"RequestTrail talk":    {auditSelectSQL + ` WHERE entity_type='payment_request' AND entity_id=? AND NOT ` + threadEventSQL + ` ORDER BY created_at DESC, id DESC LIMIT ?`, []any{42, 200}},
		"LastRequestAudit":     {`SELECT COALESCE(MAX(id),0) FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action IN (?,?)`, []any{42, "hold", "approve"}},
		"ApprovalReassignedTo": {`SELECT json_extract(after_json,'$.ManagerID') FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='approval_reassign' AND actor_id=? ORDER BY id DESC LIMIT 1`, []any{42, 3}},
		"LastRequestActorName": {`SELECT COALESCE(actor_name,'') FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action=? ORDER BY created_at DESC, id DESC LIMIT 1`, []any{42, "return"}},
		"holdAnsweredSQL":      {`SELECT r.id FROM payment_requests r WHERE r.id=? AND ` + holdAnsweredSQL, []any{42}},
		"requestEditRevision":  {`SELECT COALESCE(MAX(id),0) FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND NOT ` + talkAuditSQL, []any{42}},
		"changes since":        {`SELECT action,COALESCE(summary,''),COALESCE(before_json,''),COALESCE(after_json,''),COALESCE(actor_name,''),created_at FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND id>? AND NOT ` + talkAuditSQL + ` ORDER BY id LIMIT ?`, []any{42, 7, 50}},
		"upReminderWait": {`UPDATE payment_requests AS r SET reminder_wait_from=(
		  SELECT MAX(a.created_at) FROM audit_log a
		  WHERE a.entity_type='payment_request' AND a.entity_id=r.id
		    AND a.action IN ('update','approval_reassign','accounts_return') AND a.created_at > r.submitted_at)
		WHERE r.status='pending' AND r.reminder_last_sent IS NULL AND r.reminder_wait_from IS NULL
		  AND EXISTS(SELECT 1 FROM audit_log a WHERE a.entity_type='payment_request' AND a.entity_id=r.id
		    AND a.action IN ('update','approval_reassign','accounts_return') AND a.created_at > r.submitted_at)`, nil},
	}
	from := time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local)
	reader := &AuditReader{ViewerID: 3, RequestView: true, RequestScope: ScopeOwn, Payment: PaymentAccess{View: true, Scope: ScopeOwn, ViewerID: 3}}
	for name, q := range map[string]AuditQuery{
		"no filter":      {},
		"entity":         {EntityType: "payment_request"},
		"entity, id":     {EntityType: "vendor", EntityID: 7},
		"action":         {Action: "approve"},
		"dates":          {From: from, To: from.AddDate(0, 1, 0)},
		"entity, dates":  {EntityType: "payment_request", From: from, To: from.AddDate(0, 1, 0)},
		"reader":         {Reader: reader},
		"entity, reader": {EntityType: "mail_outbox", Reader: reader},
	} {
		cond, args := auditWhere(q, true)
		out["AuditPage count, "+name] = struct {
			query string
			args  []any
		}{`SELECT COUNT(*) FROM audit_log WHERE ` + cond, args}
		out["AuditPage page, "+name] = struct {
			query string
			args  []any
		}{auditSelectSQL + ` WHERE ` + cond + ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, append(append([]any{}, args...), 100, 0)}
	}
	return out
}

// PERF-05 (R5-6), CLAUDE.md: a new index changes the plan of every query on
// its table. idx_audit_actor_created changes none of the other audit
// queries' plans: each is the same with the index dropped. One record's
// history and RequestEvents still seek idx_audit_entity_id_created without a
// sort.
func TestA5ActorIndexChangesNoOtherAuditPlan(t *testing.T) {
	s := newTestStore(t)
	shapes := a5AuditShapes()
	with := map[string]string{}
	for name, sh := range shapes {
		with[name] = a5Plan(t, s, sh.query, sh.args...)
	}
	for _, name := range []string{"Audit, one record", "RequestEvents", "RequestTrail talk"} {
		if p := with[name]; !strings.Contains(p, "idx_audit_entity_id_created (entity_type=? AND entity_id=?)") || strings.Contains(p, "TEMP B-TREE") {
			t.Errorf("%s does not read one record's rows newest first:\n%s", name, p)
		}
	}
	if !strings.Contains(with["Audit, whole log"], "idx_audit_created") || strings.Contains(with["Audit, whole log"], "TEMP B-TREE") {
		t.Errorf("Audit over the whole log sorts:\n%s", with["Audit, whole log"])
	}
	if _, err := s.DB().Exec(`DROP INDEX idx_audit_actor_created`); err != nil {
		t.Fatal(err)
	}
	for name, sh := range shapes {
		if without := a5Plan(t, s, sh.query, sh.args...); without != with[name] {
			t.Errorf("%s: the actor index changed its plan\nwith it:\n%s\nwithout it:\n%s", name, with[name], without)
		}
	}
}

// QUA-02, lead's follow-up: the raw trail (mergedTrail's request half) keeps
// both the events and the comment rows, newest first, however many comments.
func TestA5RequestTrailKeepsEventsAndComments(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	id := a5Request(t, s, 1, requester, manager, headID)
	for i := range 210 {
		if _, err := s.AddRequestComment(t.Context(), manager, id, fmt.Sprintf("question %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	trail, err := s.RequestTrail(t.Context(), id, 200)
	if err != nil {
		t.Fatal(err)
	}
	var submits, comments int
	for i, e := range trail {
		switch e.Action {
		case "submit":
			submits++
		case "comment":
			comments++
		}
		if i > 0 && (e.CreatedAt.After(trail[i-1].CreatedAt) || (e.CreatedAt.Equal(trail[i-1].CreatedAt) && e.ID > trail[i-1].ID)) {
			t.Fatalf("trail is not newest first at %d", i)
		}
	}
	if submits != 1 || comments != 200 {
		t.Fatalf("trail has %d submit and %d comment rows, want 1 and the newest 200", submits, comments)
	}
}
