// request_thread.go builds the "History and conversation" panel of a request:
// audit events, comments and uploads merged in time order, with the fields an
// edit changed and people's names in place of user ids.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// initials renders "Arun Mehta" as "AM" for the avatar dot in the history.
// Each initial is a whole character, so a name in an Indian script is not cut
// mid-character (QUA-11).
func initials(name string) string {
	parts := strings.Fields(name)
	if len(parts) == 0 {
		return "?"
	}
	first := func(word string) string {
		r, _ := utf8.DecodeRuneInString(word)
		return string(unicode.ToUpper(r))
	}
	out := first(parts[0])
	if len(parts) > 1 {
		out += first(parts[len(parts)-1])
	}
	return out
}

// threadDiffFields are the fields an edit reports as changes in the history:
// col is the column name shown to the reader (ThreadChange.Field) and key the
// Request field name under which the audit JSON stores it. Other fields change
// too rarely, or too noisily, to be worth a line.
var threadDiffFields = []struct{ col, key string }{
	{"amount", "Amount"}, {"approved_amount", "ApprovedAmount"}, {"needed_by", "NeededBy"},
	{"invoice_no", "InvoiceNo"}, {"invoice_date", "InvoiceDate"}, {"expense_date", "ExpenseDate"},
	{"manager_id", "ManagerID"}, {"short_title", "ShortTitle"}, {"purpose", "Purpose"}, {"urgent", "Urgent"},
	// Who is paid and which budget is charged (V-req-16): the names the
	// snapshot joined in, so no id needs resolving.
	{"vendor", "Vendor"}, {"project", "Project"}, {"head", "Head"}, {"treatment", "Treatment"},
	{"recoverable_category", "RecoverableCategory"}, {"counterparty", "Counterparty"},
	{"expected_return_date", "ExpectedReturnDate"},
}

// verbalVoidedText is the "Now" side of the history line saying a verbal
// approval no longer stands (diffRequestAudit's verbal_approval change).
const verbalVoidedText = "no longer stands"

// verbalSnapshot is the verbal approval in an audit snapshot, as the history
// line names it: "Anita Desai, by phone, 18 Nov 2026", or "" when there is
// none. Snapshots from before v59 have no giver; the approver gave it.
func verbalSnapshot(m map[string]any) string {
	on, _ := m["VerbalOn"].(string)
	if on == "" {
		return ""
	}
	who, _ := m["VerbalApproverName"].(string)
	if who == "" {
		who, _ = m["ManagerName"].(string)
	}
	how, _ := m["VerbalHow"].(string)
	return strings.TrimPrefix(who+", ", ", ") + VerbalHowPhrase(how) + ", " + longDay(on)
}

// diffRequestAudit compares the before and after JSON of one audit row and
// returns the threadDiffFields that changed. It returns nil when either side is
// not a JSON object (for example an event that recorded no snapshot).
func diffRequestAudit(beforeJSON, afterJSON string) []ThreadChange {
	var before, after map[string]any
	if json.Unmarshal([]byte(beforeJSON), &before) != nil || json.Unmarshal([]byte(afterJSON), &after) != nil {
		return nil
	}
	var out []ThreadChange
	for _, f := range threadDiffFields {
		was, now := fmt.Sprint(before[f.key]), fmt.Sprint(after[f.key])
		if before[f.key] == nil && after[f.key] == nil {
			continue
		}
		if was != now {
			out = append(out, ThreadChange{Field: f.col, Was: was, Now: now})
		}
	}
	// A verbal approval the change forgot (V-req-16): the edit, return,
	// send-back or reassignment says so.
	// Only a whole snapshot on both sides can say so.
	if _, whole := after["VerbalOn"]; whole && verbalSnapshot(before) != "" && verbalSnapshot(after) == "" {
		was := verbalSnapshot(before)
		out = append(out, ThreadChange{Field: "verbal_approval", Was: was, Now: verbalVoidedText})
	}
	return out
}

// nameUsersInChanges replaces the user ids in a manager_id change with the
// people's names, so the history reads "Asha → Ravi" rather than "3 → 4". A
// value that cannot be resolved (not an id, or an id nobody has) is left as it
// was, so the change is still shown.
func (s *Store) nameUsersInChanges(ctx context.Context, changes []ThreadChange) ([]ThreadChange, error) {
	for i, c := range changes {
		if c.Field != "manager_id" {
			continue
		}
		for _, side := range []*string{&changes[i].Was, &changes[i].Now} {
			// JSON numbers unmarshal as float64, so the id printed as "3" or as
			// "3e+00" depending on its size; ParseFloat reads both.
			id, err := strconv.ParseFloat(*side, 64)
			if err != nil || id <= 0 {
				continue
			}
			var name string
			err = s.db.QueryRowContext(ctx, `SELECT name FROM users WHERE id=?`, int64(id)).Scan(&name)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			*side = name
		}
	}
	return changes, nil
}

// RequestAuditNote reads the note recorded by this decision, never the request's
// current decision_reason, which later decisions can overwrite. Other actions
// already include their reason in the audit summary. A direct cancellation uses
// cancel_reason and must not accidentally repeat an earlier approval note.
func RequestAuditNote(a AuditEntry) string {
	if a.EntityType != "payment_request" || (a.Action != "approve" && a.Action != "cancel") {
		return ""
	}
	var after struct{ DecisionReason string }
	if json.Unmarshal([]byte(a.AfterJSON), &after) != nil {
		return ""
	}
	if a.Action == "cancel" {
		// Both cancellation paths share an action. The acceptance writer has
		// always used this summary suffix; a direct cancellation may start from
		// the same status but leaves decision_reason untouched.
		if !strings.HasSuffix(a.Summary, " at the requester's asking") {
			return ""
		}
		var before struct{ Status string }
		if json.Unmarshal([]byte(a.BeforeJSON), &before) != nil || before.Status != "cancellation_requested" {
			return ""
		}
	}
	return strings.TrimSpace(after.DecisionReason)
}

// threadEventSQL picks a request's audit rows that its history shows as
// events. The comment, attach and concern rows are left out: the comments
// and uploads they record are drawn from their own tables, and a concern is a
// comment row too (RaiseConcern), so keeping them would double every line.
const threadEventSQL = `action NOT IN ('comment','attach','concern')`

// ThreadEventsMax caps how many events one request's history reads.
const ThreadEventsMax = 200

// RequestEvents returns the newest limit audit rows of payment request
// requestID that are events (threadEventSQL), newest first, ties inside one
// second broken by id. The rows are filtered before the limit, so any number
// of comments, uploads and concerns never crowds out an event (QUA-02).
func (s *Store) RequestEvents(ctx context.Context, requestID int64, limit int) ([]AuditEntry, error) {
	return s.queryAudit(ctx, auditSelectSQL+` WHERE entity_type='payment_request' AND entity_id=? AND `+threadEventSQL+`
 ORDER BY created_at DESC, id DESC LIMIT ?`, requestID, limit)
}

// RequestTrail returns a request's audit trail for the panels that show its
// raw rows (the reservation screens, a linked payment's full trail): its
// newest limit events (RequestEvents) and, read apart, its newest limit
// comment, attach and concern rows, merged newest first, ties broken by id.
// Read apart, any number of comments never crowds out an event (QUA-02), and
// the conversation lines still show.
func (s *Store) RequestTrail(ctx context.Context, requestID int64, limit int) ([]AuditEntry, error) {
	events, err := s.RequestEvents(ctx, requestID, limit)
	if err != nil {
		return nil, err
	}
	talk, err := s.queryAudit(ctx, auditSelectSQL+` WHERE entity_type='payment_request' AND entity_id=? AND NOT `+threadEventSQL+`
 ORDER BY created_at DESC, id DESC LIMIT ?`, requestID, limit)
	if err != nil {
		return nil, err
	}
	out := append(events, talk...)
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// RequestThread merges a request's audit events (RequestEvents), comments and
// uploaded documents into one list, oldest first: the "History and
// conversation" panel on the request page.
func (s *Store) RequestThread(ctx context.Context, requestID int64) ([]ThreadEntry, error) {
	audit, err := s.RequestEvents(ctx, requestID, ThreadEventsMax)
	if err != nil {
		return nil, err
	}
	comments, err := s.RequestComments(ctx, requestID)
	if err != nil {
		return nil, err
	}
	atts, err := s.RequestAttachments(ctx, requestID)
	if err != nil {
		return nil, err
	}
	// RequestEvents returns newest first, and SQLite's CURRENT_TIMESTAMP resolves only
	// to the second, so a whole burst of events shares one timestamp. Re-sort the
	// trail by (created_at, id) ascending before merging: the audit id is the only
	// strictly monotonic record of what happened first, and leaving the order to
	// SQLite's tie-breaking would make the first line of the story arbitrary.
	sort.SliceStable(audit, func(i, j int) bool {
		if !audit[i].CreatedAt.Equal(audit[j].CreatedAt) {
			return audit[i].CreatedAt.Before(audit[j].CreatedAt)
		}
		return audit[i].ID < audit[j].ID
	})
	talkSeq, err := s.requestTalkSeq(ctx, requestID)
	if err != nil {
		return nil, err
	}
	out := make([]ThreadEntry, 0, len(audit)+len(comments)+len(atts))
	for _, a := range audit {
		var actorID int64
		if a.ActorID != nil {
			actorID = *a.ActorID
		}
		changes, err := s.nameUsersInChanges(ctx, diffRequestAudit(a.BeforeJSON, a.AfterJSON))
		if err != nil {
			return nil, err
		}
		out = append(out, ThreadEntry{Kind: "event", Action: a.Action, ActorID: actorID,
			ActorName: a.ActorName, Initials: initials(a.ActorName), Title: a.Summary,
			Body: RequestAuditNote(a), Changes: changes, CreatedAt: a.CreatedAt, seq: a.ID})
	}
	for _, c := range comments {
		seq, ok := talkSeq["comment"][c.ID]
		if !ok {
			seq = math.MaxInt64
		}
		out = append(out, ThreadEntry{Kind: "comment", ActorID: c.AuthorID, ActorName: c.AuthorName,
			Initials: initials(c.AuthorName), Body: c.Body, CreatedAt: c.CreatedAt, seq: seq})
	}
	for _, a := range atts {
		seq, ok := talkSeq["attach"][a.ID]
		if !ok {
			// Attached with the request itself (or copied by a re-raise): no
			// upload row of its own, so it follows the first event of its
			// second, the submit that wrote it.
			seq = math.MaxInt64
			for _, e := range audit {
				if e.CreatedAt.Equal(a.CreatedAt) {
					seq = e.ID
					break
				}
			}
		}
		out = append(out, ThreadEntry{Kind: "attachment", ActorID: a.UploadedBy, Title: "Attachment added",
			FileName: a.OriginalName, FileSize: a.SizeBytes, CreatedAt: a.CreatedAt, seq: seq})
	}
	// Time first; within one second (CURRENT_TIMESTAMP's resolution) the
	// audit id of what wrote each line, so a document attached at submit is
	// not drawn after everything else that happened that second. A line with
	// no audit row of its own comes last in its second, as before.
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].seq < out[j].seq
	})
	return out, nil
}

// requestTalkSeq maps each of a request's comments and uploads to the id of
// the audit row that recorded it ("comment" by comment id, "attach" by
// attachment id), read from those rows' after JSON. At most ThreadEventsMax
// of each are read, newest first; an older one falls back to its time alone.
func (s *Store) requestTalkSeq(ctx context.Context, requestID int64) (map[string]map[int64]int64, error) {
	out := map[string]map[int64]int64{"comment": {}, "attach": {}}
	for _, action := range []string{"comment", "attach"} {
		rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(after_json,'') FROM audit_log
 WHERE entity_type='payment_request' AND entity_id=? AND action=? ORDER BY created_at DESC, id DESC LIMIT ?`, requestID, action, ThreadEventsMax)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var after string
			if err := rows.Scan(&id, &after); err != nil {
				rows.Close()
				return nil, err
			}
			var ref struct {
				CommentID int64 `json:"comment_id"`
				ID        int64 `json:"id"`
			}
			if json.Unmarshal([]byte(after), &ref) != nil {
				continue
			}
			key := ref.CommentID
			if action == "attach" {
				key = ref.ID
			}
			if key > 0 {
				out[action][key] = id
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
