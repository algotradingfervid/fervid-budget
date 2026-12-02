// stranded_work.go answers what a change to a user or a role would leave
// stranded (ruling R3-13): requests waiting on someone who could decide them
// and no longer can, the users who have that person as default approver,
// requests held to pay by someone who could pay them and no longer can, and
// Accounts review left with nobody to review. The Users and Roles screens ask
// for confirmation before such a change.

package store

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// StrandedUser is one person a change leaves unable to act on work they hold.
type StrandedUser struct {
	ID   int64
	Name string
	// Waiting are the requests waiting on them as approver
	// (RequestsAwaitingApprover), and ApproverFor the first ConfirmListLimit
	// active users who have them as default approver, of ApproverForTotal,
	// when the change leaves them unable to approve.
	Waiting OpenRequestList
	// WaitingReturned counts the requests in Waiting that are returned: they
	// wait on their requester now, and on this approver once resubmitted.
	WaitingReturned  int
	ApproverFor      []User
	ApproverForTotal int
	// Held are the requests they hold to pay (reservationsHeldQ) that the
	// change leaves them unable to pay. Whether they can is the Go rule
	// CanPayRequest, so every held request is read to decide it.
	Held []Request
	// Raised are the requests they raised that wait on them as requester
	// (RequestsAwaitingRequester: returned for correction, or on hold for
	// their answer) that the change leaves them unable to act on: deactivated
	// (V-adm-12), or without the grant to correct or answer (br2-B01, the
	// one can-act test).
	Raised OpenRequestList
}

// Stranded is everything one change would leave stranded.
type Stranded struct {
	Users []StrandedUser
	// LastReviewer is set when Accounts review is on and the change leaves
	// nobody but an admin able to review (accountsManagerExistsSQL).
	LastReviewer bool
}

// Any reports whether the change strands anything.
func (st Stranded) Any() bool { return len(st.Users) > 0 || st.LastReviewer }

// UserChangeStrands is what SaveUser(in) would leave stranded. It makes the
// change in a transaction it rolls back, so every rule SaveUser applies is
// applied here too and a refusal SaveUser would give is returned instead.
// The user being edited is the subject: any work they hold that they cannot
// act on after the change is listed, whether or not they could before.
func (s *Store) UserChangeStrands(ctx context.Context, actor User, in UserSaveInput) (Stranded, error) {
	return s.changeStrands(ctx, `u.id=?`, in.ID, true, func(tx *sql.Tx) error {
		return saveUserTx(ctx, tx, actor, in)
	})
}

// RoleChangeStrands is what SaveRole would leave stranded, among the active
// users who hold role id. Only what someone could act on before the change
// and cannot after it is listed, so saving a role leaves alone work that was
// already stuck.
func (s *Store) RoleChangeStrands(ctx context.Context, actor User, id int64, name, description string, grants []Grant, scopes []ScopeGrant) (Stranded, error) {
	return s.changeStrands(ctx, `u.id IN (SELECT user_id FROM user_roles WHERE role_id=?)`, id, false, func(tx *sql.Tx) error {
		if err := updateRoleTx(ctx, tx, actor, id, name, description); err != nil {
			return err
		}
		return updateRolePermissionsTx(ctx, tx, actor, id, grants, scopes)
	})
}

// changeStrands measures the active users matching who (a predicate over
// users u with one ? for arg) before and after apply, inside one transaction
// it rolls back. With subject set the "before" counts as able for everything.
func (s *Store) changeStrands(ctx context.Context, who string, arg int64, subject bool, apply func(*sql.Tx) error) (Stranded, error) {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return Stranded{}, err
	}
	defer tx.Rollback()
	people := `SELECT u.id FROM users u WHERE u.active=1 AND ` + who
	approversBefore, err := idSetTx(ctx, tx, people+` AND `+approverSQL, arg)
	if err != nil {
		return Stranded{}, err
	}
	held, err := reservationsHeldQ(ctx, tx, people, arg)
	if err != nil {
		return Stranded{}, err
	}
	payableBefore, err := payableTx(ctx, tx, held)
	if err != nil {
		return Stranded{}, err
	}
	reviewOn, err := appSetting(ctx, tx, SettingAccountsReview)
	if err != nil {
		return Stranded{}, err
	}
	var staffedBefore, staffedAfter bool
	if err := tx.QueryRowContext(ctx, `SELECT `+accountsManagerExistsSQL).Scan(&staffedBefore); err != nil {
		return Stranded{}, err
	}
	candidates, err := idSetTx(ctx, tx, people, arg)
	if err != nil {
		return Stranded{}, err
	}
	awaiting, err := idSetTx(ctx, tx, `SELECT id FROM payment_requests WHERE requester_id IN (`+people+`) AND `+awaitingRequesterSQL, arg)
	if err != nil {
		return Stranded{}, err
	}
	answerableBefore, err := idSetTx(ctx, tx, strings.ReplaceAll(requesterCanActQ, "%PEOPLE%", people), arg)
	if err != nil {
		return Stranded{}, err
	}

	if err := apply(tx); err != nil {
		return Stranded{}, err
	}

	approversAfter, err := idSetTx(ctx, tx, `SELECT u.id FROM users u WHERE `+approverSQL+` AND `+who, arg)
	if err != nil {
		return Stranded{}, err
	}
	payableAfter, err := payableTx(ctx, tx, held)
	if err != nil {
		return Stranded{}, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT `+accountsManagerExistsSQL).Scan(&staffedAfter); err != nil {
		return Stranded{}, err
	}
	answerableAfter, err := idSetTx(ctx, tx, strings.ReplaceAll(requesterCanActQ, "%PEOPLE%", `SELECT u.id FROM users u WHERE `+who), arg)
	if err != nil {
		return Stranded{}, err
	}
	// The requests each requester raised that the change leaves waiting on
	// them when they cannot act on them.
	raisedBy := map[int64][]int64{}
	if len(awaiting) > 0 {
		rows, err := tx.QueryContext(ctx, `SELECT id, requester_id FROM payment_requests WHERE id IN (SELECT value FROM json_each(?)) ORDER BY id`, idsJSON(awaiting))
		if err != nil {
			return Stranded{}, err
		}
		for rows.Next() {
			var id, requester int64
			if err := rows.Scan(&id, &requester); err != nil {
				rows.Close()
				return Stranded{}, err
			}
			if !answerableAfter[id] && (subject || answerableBefore[id]) {
				raisedBy[requester] = append(raisedBy[requester], id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return Stranded{}, err
		}
	}
	if err := tx.Rollback(); err != nil {
		return Stranded{}, err
	}

	out := Stranded{LastReviewer: reviewOn == "1" && staffedBefore && !staffedAfter}
	byID := map[int64]*StrandedUser{}
	user := func(id int64) *StrandedUser {
		if byID[id] == nil {
			byID[id] = &StrandedUser{ID: id}
		}
		return byID[id]
	}
	order := slices.Sorted(maps.Keys(candidates))
	for _, id := range order {
		if approversAfter[id] || !(subject || approversBefore[id]) {
			continue
		}
		waiting, err := s.RequestsAwaitingApprover(ctx, id)
		if err != nil {
			return Stranded{}, err
		}
		dependants, dependantTotal, err := s.UsersWithDefaultApprover(ctx, id)
		if err != nil {
			return Stranded{}, err
		}
		if waiting.Total+dependantTotal > 0 {
			u := user(id)
			u.Waiting, u.ApproverFor, u.ApproverForTotal = waiting, dependants, dependantTotal
			if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_requests WHERE manager_id=? AND status='returned'`, id).Scan(&u.WaitingReturned); err != nil {
				return Stranded{}, err
			}
		}
	}
	for _, id := range order {
		if len(raisedBy[id]) == 0 {
			continue
		}
		raised, err := s.openRequests(ctx, `requester_id=? AND id IN (SELECT value FROM json_each(?))`, id, idsJSONList(raisedBy[id]))
		if err != nil {
			return Stranded{}, err
		}
		if raised.Total > 0 {
			user(id).Raised = raised
		}
	}
	for i, req := range held {
		if !payableAfter[i] && (subject || payableBefore[i]) {
			u := user(*req.ProcessingBy)
			u.Held = append(u.Held, req)
		}
	}
	for _, id := range order {
		if u := byID[id]; u != nil {
			named, err := s.UserByID(ctx, id)
			if err != nil {
				return Stranded{}, err
			}
			u.Name = named.Name
			out.Users = append(out.Users, *u)
		}
	}
	return out, nil
}

// requesterCanActQ selects the requests raised by %PEOPLE% (a query of user
// ids, one ? for its argument) that wait on their requester
// (awaitingRequesterSQL) and that the requester can act on: correct a
// returned one (canCorrectSQL) or answer a hold (canAnswerSQL), the one
// can-act test.
const requesterCanActQ = `SELECT r.id FROM payment_requests r JOIN users u ON u.id=r.requester_id
 WHERE r.requester_id IN (%PEOPLE%) AND ((r.status='returned' AND ` + canCorrectSQL + `)
  OR (r.status<>'returned' AND ` + canAnswerSQL + `))`

// idsJSON writes a set of ids as a JSON array, for json_each.
func idsJSON(set map[int64]bool) string {
	return idsJSONList(slices.Sorted(maps.Keys(set)))
}

// idsJSONList writes ids as a JSON array, for json_each.
func idsJSONList(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// idSetTx runs query (one ? for arg), which selects ids, as a set.
func idSetTx(ctx context.Context, tx *sql.Tx, query string, arg int64) (map[int64]bool, error) {
	rows, err := tx.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	set := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		set[id] = true
	}
	return set, rows.Err()
}

// payableTx reports, for each request held to pay, whether its holder may
// pay it now: active, and CanPayRequest with the permissions they hold in tx.
func payableTx(ctx context.Context, tx *sql.Tx, held []Request) ([]bool, error) {
	if err := withPastApproversQ(ctx, tx, held); err != nil {
		return nil, err
	}
	out := make([]bool, len(held))
	perms := map[int64]PermissionSet{}
	for i, req := range held {
		holder := *req.ProcessingBy
		ps, ok := perms[holder]
		if !ok {
			var err error
			if ps, err = effectivePermissionsQ(ctx, tx, holder); err != nil {
				return nil, err
			}
			perms[holder] = ps
		}
		out[i] = CanPayRequest(ps, holder, req)
	}
	return out, nil
}
