// catalog.go maintains projects and their budget heads, and lists the open
// requests that retiring a project or head, or deactivating an approver, would
// strand.

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// MaxNameLength is the longest name, in characters, a project, head or
// recoverable category may have. The forms cap their inputs at the same length.
const MaxNameLength = 120

// NameTooLongError refuses a name longer than MaxNameLength. It is an
// ErrValidation, and its own type so a form can show it beside the name field.
type NameTooLongError struct{ Kind string }

func (e NameTooLongError) Error() string {
	return fmt.Sprintf("%s: %s name must be at most %d characters", ErrValidation, e.Kind, MaxNameLength)
}

// Is makes errors.Is(err, ErrValidation) true for a NameTooLongError.
func (e NameTooLongError) Is(target error) bool { return target == ErrValidation }

// checkName refuses an empty name (invisible characters count as none), or one longer than MaxNameLength, for the
// record named by kind ("project", "head", "role" …).
func checkName(kind, name string) error {
	if IsBlank(name) {
		return fmt.Errorf("%w: %s name is required", ErrValidation, kind)
	}
	if utf8.RuneCountInString(name) > MaxNameLength {
		return NameTooLongError{Kind: kind}
	}
	return nil
}

// NameKey is the one form of a master's name that every "this name is
// already taken" check compares (R3-15): the CleanToken'd name (invisible
// characters stripped, ZWNJ and ZWJ too, whitespace and NBSP folded) in NFKC,
// with every Unicode dash made "-" (foldDash, as InvoiceKey does) and Unicode
// case folded. So "Acme ₹ Traders", "ACME ₹ TRADERS", "Acme<NBSP>₹ Traders"
// and "Ａｃｍｅ ₹ Traders" are one name, and so are "Ärzte" and "ärzte", which
// SQLite's lower() keeps apart, and "क्<ZWJ>ष" and "क्ष".
//
// Vendors compare on VendorKey, which builds on it.
func NameKey(name string) string {
	s := strings.Map(foldDash, CleanToken(norm.NFKC.String(name)))
	// Folding can leave a string that is not NFKC, so normalise again.
	return norm.NFKC.String(cases.Fold().String(s))
}

// VendorKey is the one form of a vendor's name that the vendor name check
// and the duplicate-invoice guard compare (V-req-14): NameKey, with "&" read
// as "and" and every punctuation mark read as a space, then the spaces folded
// again. So "Deccan Cement & Steel Traders", "Deccan Cement and Steel
// Traders" and "DECCAN CEMENT AND STEEL TRADERS PVT. LTD" against "... Pvt
// Ltd" are one vendor. Other masters keep NameKey: a project "Phase 1.2" is
// not "Phase 1 2".
//
// vendors.name_key stores it, so any change to this function needs a new
// migration that back-fills it, as v60 did.
func VendorKey(name string) string {
	s := strings.Map(func(r rune) rune {
		if r != '&' && unicode.IsPunct(r) {
			return ' '
		}
		return r
	}, NameKey(name))
	s = strings.ReplaceAll(s, "&", " and ")
	return strings.Join(strings.Fields(s), " ")
}

// nameTakenTx reports whether a name listed by query (which selects one name
// column) has the same NameKey as name.
func nameTakenTx(ctx context.Context, tx *sql.Tx, name, query string, args ...any) (bool, error) {
	key := NameKey(name)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			return false, err
		}
		if NameKey(other) == key {
			return true, nil
		}
	}
	return false, rows.Err()
}

// requireNameFreeTx refuses name when nameTakenTx finds it among the names
// query lists. The refusal is an ErrDuplicate, as the unique index's is, so a
// form shows it under the name field.
func requireNameFreeTx(ctx context.Context, tx *sql.Tx, kind, name, query string, args ...any) error {
	taken, err := nameTakenTx(ctx, tx, name, query, args...)
	if err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("%w: another %s already has this name", ErrDuplicate, kind)
	}
	return nil
}

// sameField reports whether a value read back from a json_object snapshot
// (a number, a string or null) is the value v about to be saved. A null due
// day is the same as a blank one.
func sameField(stored any, v any) bool {
	switch x := stored.(type) {
	case nil:
		stored = ""
	case float64:
		stored = int64(x)
	}
	return fmt.Sprint(stored) == fmt.Sprint(v)
}

// UpsertProject creates a project (id 0) or updates one, with an audit row.
// actors is optional: seeding passes none and the audit row then has no actor.
// It returns the project id.
func (s *Store) UpsertProject(ctx context.Context, id int64, name string, active bool, sortOrder int, actors ...User) (int64, error) {
	return s.UpsertProjectAtRevision(ctx, id, "", name, active, sortOrder, actors...)
}

// UpsertProjectAtRevision is UpsertProject for a Projects screen row drawn at
// revision (Project.Revision): an update from a row older than the project is
// refused and nothing is saved (ruling R4-3). A blank revision is not checked.
func (s *Store) UpsertProjectAtRevision(ctx context.Context, id int64, revision, name string, active bool, sortOrder int, actors ...User) (int64, error) {
	name = CleanLine(name)
	if err := checkName("project", name); err != nil {
		return 0, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var before map[string]any
	if id != 0 {
		var raw string
		err = tx.QueryRowContext(ctx, `SELECT json_object('name',name,'active',active,'sort_order',sort_order) FROM projects WHERE id=?`, id).Scan(&raw)
		if err != nil {
			return 0, notFound(err)
		}
		if err = json.Unmarshal([]byte(raw), &before); err != nil {
			return 0, err
		}
		// A Draft's own new project may only be renamed here until the Draft
		// is published; a removed one never changes.
		nameOnly := sameField(before["active"], boolInt(active)) && sameField(before["sort_order"], sortOrder)
		if err := refuseDraftMasterTx(ctx, tx, "projects", id, nameOnly); err != nil {
			return 0, err
		}
		if revision != "" {
			current, err := projectRevisionQ(ctx, tx, id)
			if err != nil {
				return 0, err
			}
			if err := requireFormRevision("project", revision, current); err != nil {
				return 0, err
			}
		}
	}
	if err := requireNameFreeTx(ctx, tx, "project", name, `SELECT name FROM projects WHERE id<>?`, id); err != nil {
		return 0, err
	}
	after := map[string]any{"name": name, "active": boolInt(active), "sort_order": sortOrder}
	// A save that changes nothing writes nothing (R5-11).
	if id != 0 {
		if same, err := sameAudit(before, after); err != nil || same {
			return id, err
		}
	}
	action := "update"
	if id == 0 {
		res, e := tx.ExecContext(ctx, `INSERT INTO projects(name,active,sort_order) VALUES(?,?,?)`, name, boolInt(active), sortOrder)
		if e != nil {
			return 0, classify(e)
		}
		id, e = res.LastInsertId()
		if e != nil {
			return 0, e
		}
		action = "create"
	} else {
		if _, err = tx.ExecContext(ctx, `UPDATE projects SET name=?,active=?,sort_order=? WHERE id=?`, name, boolInt(active), sortOrder, id); err != nil {
			return 0, classify(err)
		}
	}
	actor := User{}
	if len(actors) > 0 {
		actor = actors[0]
	}
	var actorID *int64
	if actor.ID != 0 {
		actorID = &actor.ID
	}
	if err = recordAuditTx(ctx, tx, AuditInput{ActorID: actorID, ActorName: actor.Name, Action: action, EntityType: "project", EntityID: &id, Summary: auditVerb(action) + " project " + name, Before: before, After: after}); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ListProjects returns projects in display order, optionally only active ones.
func (s *Store) ListProjects(ctx context.Context, activeOnly bool) ([]Project, error) {
	// A removed project is never listed. A draft-only one is inactive, so
	// only the full list has it, with its Draft's month.
	q := `SELECT id,name,active,sort_order,created_at,` + draftMonthSQL("projects") + ` FROM projects WHERE removed_at IS NULL`
	if activeOnly {
		q += ` AND active=1`
	}
	q += ` ORDER BY sort_order,name`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		var active int
		if err := rows.Scan(&p.ID, &p.Name, &active, &p.SortOrder, &p.CreatedAt, &p.DraftMonth); err != nil {
			return nil, err
		}
		p.Active = active == 1
		p.Revision = projectRevision(p)
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpsertHead creates a head (id 0) or updates one, with an audit row. A head
// that already has budgets, payments or requests cannot move to another
// project, and no head is added to or moved into an inactive project; one
// already under an inactive project still saves there. actors is optional, as
// for UpsertProject. It returns the head id.
func (s *Store) UpsertHead(ctx context.Context, id, projectID int64, name, dueDay string, active bool, sortOrder int, actors ...User) (int64, error) {
	return s.UpsertHeadAtRevision(ctx, id, "", projectID, name, dueDay, active, sortOrder, actors...)
}

// UpsertHeadAtRevision is UpsertHead for a Heads screen row drawn at revision
// (Head.Revision): an update from a row older than the head is refused and
// nothing is saved (ruling R4-3). A blank revision is not checked.
func (s *Store) UpsertHeadAtRevision(ctx context.Context, id int64, revision string, projectID int64, name, dueDay string, active bool, sortOrder int, actors ...User) (int64, error) {
	name = CleanLine(name)
	dueDay = strings.TrimSpace(dueDay)
	if IsBlank(name) || projectID == 0 {
		return 0, fmt.Errorf("%w: project and head name are required", ErrValidation)
	}
	if err := checkName("head", name); err != nil {
		return 0, err
	}
	if !validDueDay(dueDay) {
		return 0, fmt.Errorf("%w: due day must be a day from 1 to 31", ErrValidation)
	}
	// "05" is stored as "5", as " 5 " already is, so the grid never shows
	// "Upcoming 05" (V-bud-25). validDueDay has just read it as a number.
	if day, err := strconv.Atoi(dueDay); err == nil {
		dueDay = strconv.Itoa(day)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var before map[string]any
	nameOnly := false
	if id != 0 {
		var raw string
		err = tx.QueryRowContext(ctx, `SELECT json_object('project_id',project_id,'name',name,'due_day',due_day,'active',active,'sort_order',sort_order) FROM heads WHERE id=?`, id).Scan(&raw)
		if err != nil {
			return 0, notFound(err)
		}
		if err = json.Unmarshal([]byte(raw), &before); err != nil {
			return 0, err
		}
		nameOnly = sameField(before["project_id"], projectID) && sameField(before["due_day"], dueDay) &&
			sameField(before["active"], boolInt(active)) && sameField(before["sort_order"], sortOrder)
	}
	// Nor does a head of a draft-only or removed project, or one that is
	// draft-only or removed itself, except a draft-only head's new name.
	if err := refuseDraftMasterTx(ctx, tx, "projects", projectID, nameOnly); err != nil {
		return 0, err
	}
	if id != 0 {
		if err := refuseDraftMasterTx(ctx, tx, "heads", id, nameOnly); err != nil {
			return 0, err
		}
		if revision != "" {
			current, err := headRevisionQ(ctx, tx, id)
			if err != nil {
				return 0, err
			}
			if err := requireFormRevision("head", revision, current); err != nil {
				return 0, err
			}
		}
	}
	var oldParent int64
	if id != 0 {
		if err = tx.QueryRowContext(ctx, `SELECT project_id FROM heads WHERE id=?`, id).Scan(&oldParent); err != nil {
			return 0, err
		}
	}
	if oldParent != projectID {
		var projectName string
		var projectActive bool
		err = tx.QueryRowContext(ctx, `SELECT name, active FROM projects WHERE id=?`, projectID).Scan(&projectName, &projectActive)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("%w: choose a project for the head", ErrValidation)
		}
		if err != nil {
			return 0, err
		}
		if !projectActive {
			return 0, fmt.Errorf("%w: %s is inactive. Reactivate the project before adding heads to it.", ErrValidation, projectName)
		}
	}
	if id != 0 && oldParent != projectID {
		var used bool
		used, err = headInUse(ctx, tx, id)
		if err != nil {
			return 0, err
		}
		if used {
			return 0, fmt.Errorf("%w: a head with financial history cannot move between projects; create a new head instead.", ErrValidation)
		}
	}
	if err := requireNameFreeTx(ctx, tx, "head", name, `SELECT name FROM heads WHERE project_id=? AND id<>?`, projectID, id); err != nil {
		return 0, err
	}
	after := map[string]any{"project_id": projectID, "name": name, "due_day": dueDay, "active": boolInt(active), "sort_order": sortOrder}
	// A save that changes nothing writes nothing (R5-11).
	if id != 0 {
		if same, err := sameAudit(before, after); err != nil || same {
			return id, err
		}
	}
	action := "update"
	if id == 0 {
		res, e := tx.ExecContext(ctx, `INSERT INTO heads(project_id,name,due_day,active,sort_order) VALUES(?,?,?,?,?)`, projectID, name, dueDay, boolInt(active), sortOrder)
		if e != nil {
			return 0, classify(e)
		}
		id, e = res.LastInsertId()
		if e != nil {
			return 0, e
		}
		action = "create"
	} else {
		if _, err = tx.ExecContext(ctx, `UPDATE heads SET project_id=?,name=?,due_day=?,active=?,sort_order=? WHERE id=?`, projectID, name, dueDay, boolInt(active), sortOrder, id); err != nil {
			return 0, classify(err)
		}
	}
	actor := User{}
	if len(actors) > 0 {
		actor = actors[0]
	}
	var actorID *int64
	if actor.ID != 0 {
		actorID = &actor.ID
	}
	if err = recordAuditTx(ctx, tx, AuditInput{ActorID: actorID, ActorName: actor.Name, Action: action, EntityType: "head", EntityID: &id, Summary: auditVerb(action) + " head " + name, Before: before, After: after}); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// OpenRequest is one unfinished request, named on a deactivation warning.
// RequesterID and ManagerID decide, through RequestInScope, whether the person
// confirming may see it. SplitLines numbers (from 1) the request's split lines
// on the head or project being retired; it is nil when the request is not
// split.
type OpenRequest struct {
	ID          int64
	Number      string
	Title       string
	Status      string
	OnHold      bool // with Status, whether it reads "On hold" (ruling R4-12)
	Amount      int64
	RequesterID int64
	ManagerID   int64
	SplitLines  []int
}

// ConfirmListLimit caps each list a confirmation page draws; the page says
// how many more there are from the list's Total.
const ConfirmListLimit = 100

// OpenRequestList is one confirmation list: the first ConfirmListLimit
// matching requests, oldest first, and Total, the count of every match.
type OpenRequestList struct {
	Rows  []OpenRequest
	Total int
}

// SplitLineNote says which split lines the request has on the head or project
// being retired, for example "On split line 2", or "" when it is not split.
func (o OpenRequest) SplitLineNote() string {
	switch len(o.SplitLines) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("On split line %d", o.SplitLines[0])
	}
	lines := make([]string, len(o.SplitLines))
	for i, n := range o.SplitLines {
		lines[i] = strconv.Itoa(n)
	}
	return "On split lines " + strings.Join(lines, ", ")
}

// headOpenStatuses are the states in which a request still needs its head to be
// active: every state that can still end in a payment (openStatuses), as SQL.
var headOpenStatuses = "'" + strings.Join(openStatuses, "','") + "'"

// approverOpenStatuses are the states in which a request waits on its approver,
// or will again once its requester resubmits it or the Accounts Manager sends
// it back from Accounts review (ruling R3-13).
const approverOpenStatuses = `'pending','returned','cancellation_requested','partial_review','accounts_review'`

// notFound reports a missing row as ErrNotFound, and classifies anything else.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return classify(err)
}

// HeadIsActive reports whether a head is currently active.
func (s *Store) HeadIsActive(ctx context.Context, id int64) (bool, error) {
	var active int
	err := s.db.QueryRowContext(ctx, `SELECT active FROM heads WHERE id=?`, id).Scan(&active)
	return active == 1, notFound(err)
}

// OpenRequestsForHead lists the requests that deactivating the head would leave
// unpayable, because a payment requires an active head: those filed under it,
// and those with a split line on it (a payment charges every line).
func (s *Store) OpenRequestsForHead(ctx context.Context, headID int64) (OpenRequestList, error) {
	return s.openRequestsWithSplits(ctx, "head_id", headID)
}

// ProjectIsActive reports whether a project is currently active.
func (s *Store) ProjectIsActive(ctx context.Context, id int64) (bool, error) {
	var active int
	err := s.db.QueryRowContext(ctx, `SELECT active FROM projects WHERE id=?`, id).Scan(&active)
	return active == 1, notFound(err)
}

// OpenRequestsForProject lists the requests that retiring the project would
// leave unpayable, because a payment against a head requires an active head
// in an active project: those paid against one of its heads, and those with
// a split line on it.
func (s *Store) OpenRequestsForProject(ctx context.Context, projectID int64) (OpenRequestList, error) {
	return s.openRequestsWithSplits(ctx, "project_id", projectID)
}

// openRequestsWithSplits lists the open requests whose column (head_id or
// project_id, never user input) is id, on the request itself or on one of its
// split lines, and numbers the split lines that match.
func (s *Store) openRequestsWithSplits(ctx context.Context, column string, id int64) (OpenRequestList, error) {
	open, err := s.openRequests(ctx, openOnColumnWhere(column), id, id)
	if err != nil || len(open.Rows) == 0 {
		return open, err
	}
	rows, err := s.db.QueryContext(ctx, splitLinesOnColumnSQL(column), id, id)
	if err != nil {
		return OpenRequestList{}, err
	}
	defer rows.Close()
	index := make(map[int64]int, len(open.Rows))
	for i, o := range open.Rows {
		index[o.ID] = i
	}
	for rows.Next() {
		var requestID int64
		var n int
		if err := rows.Scan(&requestID, &n); err != nil {
			return OpenRequestList{}, err
		}
		if i, ok := index[requestID]; ok {
			open.Rows[i].SplitLines = append(open.Rows[i].SplitLines, n)
		}
	}
	return open, rows.Err()
}

// openOnColumnWhere is openRequestsWithSplits' filter (two ? for the id): the
// open requests that retiring the head or project leaves unpayable. Those are
// the ones paid against a head in it, because validatePaymentTx checks the
// payment's head and its project, and those with a split line on it. A
// request filed under the project with no head (a recoverable, or a
// statutory payment outside the budget) is paid with no head, so retiring
// the project does not stop it and it is not listed (ADM-05).
//
// A request's head is always under its project (request validation refuses
// anything else, and a head with requests cannot move), so "paid against a
// head in the project" is project_id=? with a head.
//
// It is a UNION of two index lookups (v34's idx_requests_head_status or
// idx_requests_project_status, and idx_request_splits_head or
// idx_request_splits_project) rather than an OR, which would scan
// payment_requests.
func openOnColumnWhere(column string) string {
	return `status IN (` + headOpenStatuses + `) AND id IN (
		SELECT id FROM payment_requests WHERE ` + column + `=? AND head_id IS NOT NULL AND status IN (` + headOpenStatuses + `)
		UNION SELECT request_id FROM request_splits WHERE ` + column + `=?)`
}

// splitLinesOnColumnSQL numbers (from 1, in sort order) every split line on
// the head or project (two ? for the id), as request_id, n.
func splitLinesOnColumnSQL(column string) string {
	return `SELECT request_id, n FROM (
			SELECT request_id, ` + column + ` AS matched, ROW_NUMBER() OVER (PARTITION BY request_id ORDER BY sort_order, id) AS n
			FROM request_splits WHERE request_id IN (SELECT request_id FROM request_splits WHERE ` + column + `=?))
		WHERE matched=? ORDER BY request_id, n`
}

// RequestsAwaitingApprover lists the requests that deactivating the user would
// leave with nobody able to decide them, including a verbal approval they have
// still to record (CR-01), whatever its status.
func (s *Store) RequestsAwaitingApprover(ctx context.Context, userID int64) (OpenRequestList, error) {
	return s.openRequests(ctx, `manager_id=? AND (status IN (`+approverOpenStatuses+`)
		OR (`+approvalToRecordSQLFor("")+`))`, userID)
}

// RequestsAwaitingRequester lists the requests userID raised whose next step
// is theirs: returned to them for correction, or on hold for their answer
// (an Accounts hold, heldSQL's statuses). Deactivating them leaves these
// waiting on someone who can no longer sign in (V-adm-12). A hold suspended
// by a cancellation request counts too: RequestCancellation keeps its
// hold_reason and a declined cancellation turns the hold back on (a-L05).
func (s *Store) RequestsAwaitingRequester(ctx context.Context, userID int64) (OpenRequestList, error) {
	return s.openRequests(ctx, `requester_id=? AND `+awaitingRequesterSQL, userID)
}

// awaitingRequesterSQL is RequestsAwaitingRequester's condition over
// payment_requests, without an alias.
const awaitingRequesterSQL = `(status='returned'
		OR (on_hold=1 AND status IN ('approved','accounts_review','processing'))
		OR (status='cancellation_requested' AND COALESCE(hold_reason,'')<>''))`

// UsersWithDefaultApprover lists the first ConfirmListLimit active users
// whose default approver is userID, by name, and counts them all.
// Deactivating userID leaves them without a usable default.
func (s *Store) UsersWithDefaultApprover(ctx context.Context, userID int64) ([]User, int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE default_approver_id=? AND active=1`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, email FROM users WHERE default_approver_id=? AND active=1 ORDER BY name, id LIMIT ?`, userID, ConfirmListLimit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Name, &u.Email); err != nil {
			return nil, 0, err
		}
		out = append(out, u)
	}
	return out, total, rows.Err()
}

// openRequests lists the first ConfirmListLimit requests matching where
// (with its args), oldest first, and counts every match.
func (s *Store) openRequests(ctx context.Context, where string, args ...any) (OpenRequestList, error) {
	var out OpenRequestList
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_requests WHERE `+where, args...).Scan(&out.Total); err != nil {
		return OpenRequestList{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, number, COALESCE(NULLIF(short_title,''), purpose), status, on_hold, COALESCE(approved_amount, amount),
		requester_id, manager_id
		FROM payment_requests WHERE `+where+` ORDER BY id LIMIT ?`, append(args, ConfirmListLimit)...)
	if err != nil {
		return OpenRequestList{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var o OpenRequest
		if err := rows.Scan(&o.ID, &o.Number, &o.Title, &o.Status, &o.OnHold, &o.Amount, &o.RequesterID, &o.ManagerID); err != nil {
			return OpenRequestList{}, err
		}
		out.Rows = append(out.Rows, o)
	}
	return out, rows.Err()
}

// ListHeads returns heads with their project names in display order;
// activeOnly keeps heads that are active in an active project.
func (s *Store) ListHeads(ctx context.Context, activeOnly bool) ([]Head, error) {
	q := `SELECT h.id,h.project_id,p.name,h.name,COALESCE(h.due_day,''),h.active,h.sort_order,h.created_at,` + draftMonthSQL("h") + `
	      FROM heads h JOIN projects p ON p.id=h.project_id WHERE h.removed_at IS NULL`
	if activeOnly {
		q += ` AND h.active=1 AND p.active=1`
	}
	q += ` ORDER BY p.sort_order,p.name,h.sort_order,h.name`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Head
	for rows.Next() {
		var h Head
		var active int
		if err := rows.Scan(&h.ID, &h.ProjectID, &h.Project, &h.Name, &h.DueDay, &active, &h.SortOrder, &h.CreatedAt, &h.DraftMonth); err != nil {
			return nil, err
		}
		h.Active = active == 1
		h.Revision = headRevision(h)
		out = append(out, h)
	}
	return out, rows.Err()
}

// validDueDay reports whether s is empty or a day of the month from 1 to 31.
func validDueDay(s string) bool {
	if s == "" {
		return true
	}
	day, err := strconv.Atoi(s)
	return err == nil && day >= 1 && day <= 31
}

// auditVerb is the word an audit summary opens with for a create or update
// action, so the log reads "Created project X" for a new record and "Updated
// project X" for a changed one.
func auditVerb(action string) string {
	if action == "create" {
		return "Created"
	}
	return "Updated"
}

// headInUseSQL is the one "is this head used" rule: a budget in any month, a
// payment, a request, or a statutory split line (of a request or a payment)
// names it. Its five arguments are the head id.
const headInUseSQL = `SELECT EXISTS(SELECT 1 FROM budgets WHERE head_id=? UNION ALL SELECT 1 FROM payments WHERE head_id=? UNION ALL SELECT 1 FROM payment_requests WHERE head_id=? UNION ALL SELECT 1 FROM request_splits WHERE head_id=? UNION ALL SELECT 1 FROM payment_splits WHERE head_id=?)`

// headInUse reports whether anything uses head id (headInUseSQL).
func headInUse(ctx context.Context, q rowQuerier, id int64) (bool, error) {
	var used bool
	err := q.QueryRowContext(ctx, headInUseSQL, id, id, id, id, id).Scan(&used)
	return used, err
}

// projectInUse reports whether anything uses project id: one of its heads, or
// a request or statutory split line filed under it.
func projectInUse(ctx context.Context, q rowQuerier, id int64) (bool, error) {
	var used bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM heads WHERE project_id=? UNION ALL SELECT 1 FROM payment_requests WHERE project_id=? UNION ALL SELECT 1 FROM request_splits WHERE project_id=?)`, id, id, id).Scan(&used)
	return used, err
}
