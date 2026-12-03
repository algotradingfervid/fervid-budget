// statutory_admin.go is the administration side of Accounts review and
// statutory payments (CR-03/05): the switch that turns Accounts review on, the
// statutory category master, and the checks that warn an admin when review
// work has nobody to do it.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"unicode/utf8"
)

// accountsManagerExistsSQL is true when an active user holds
// accounts_review:approve through a role other than the system Admin role.
// Admins always hold it, so counting them would make the check meaningless.
// The reviewer must also see the requests (ruling R3-13): request:view with
// request scope all. A narrower scope reaches only requests they raised or
// approve, and nobody may review those (ErrOwnReview).
const accountsManagerExistsSQL = `EXISTS(SELECT 1 FROM users u WHERE ` + accountsManagerSQL + `)`

// accountsManagerSQL is accountsManagerExistsSQL's test on one user u: an
// Accounts Manager who may review requests.
const accountsManagerSQL = `u.active=1
	AND EXISTS(SELECT 1 FROM user_roles ur JOIN roles ro ON ro.id=ur.role_id JOIN role_permissions rp ON rp.role_id=ro.id
	  WHERE ur.user_id=u.id AND rp.resource='accounts_review' AND rp.action='approve'
	  AND NOT (ro.is_system=1 AND lower(ro.name)='admin'))
	AND EXISTS(SELECT 1 FROM user_roles vr JOIN role_permissions vp ON vp.role_id=vr.role_id
	  WHERE vr.user_id=u.id AND vp.resource='request' AND vp.action='view')
	AND EXISTS(SELECT 1 FROM user_roles sr JOIN role_data_scope ds ON ds.role_id=sr.role_id
	  WHERE sr.user_id=u.id AND ds.resource='request' AND ds.scope='` + ScopeAll + `')`

// SetAccountsReviewEnabled turns Accounts review on or off. Turning it on is
// refused while no active user other than an admin can review, so approvals
// never wait on nobody; turning it off is always allowed. A request already in
// Accounts review stays there either way.
func (s *Store) SetAccountsReviewEnabled(ctx context.Context, actor User, on bool) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if on {
		var staffed bool
		if err := tx.QueryRowContext(ctx, `SELECT `+accountsManagerExistsSQL).Scan(&staffed); err != nil {
			return err
		}
		if !staffed {
			return fmt.Errorf("%w: Give someone the Accounts Manager role first.", ErrValidation)
		}
	}
	prev, err := appSetting(ctx, tx, SettingAccountsReview)
	if err != nil {
		return err
	}
	// A save that leaves the switch as it was writes nothing, so the audit
	// log shows only real changes (ADM-11).
	if (prev == "1") == on {
		return nil
	}
	value, word := "0", "off"
	if on {
		value, word = "1", "on"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, SettingAccountsReview, value); err != nil {
		return classify(err)
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "settings", "app_setting", nil,
		actor.Name+" turned Accounts review "+word).withChange(
		map[string]any{SettingAccountsReview: prev}, map[string]any{SettingAccountsReview: value})); err != nil {
		return err
	}
	return tx.Commit()
}

// SetSelfReviewException turns the separation-of-duties exception for
// Accounts review (SettingSelfReviewException) on or off. Only the
// Configuration screen's config:edit route calls it. A save that leaves it
// as it was writes nothing; a change is audited like the other settings.
func (s *Store) SetSelfReviewException(ctx context.Context, actor User, on bool) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	prev, err := appSetting(ctx, tx, SettingSelfReviewException)
	if err != nil {
		return err
	}
	if (prev == "1") == on {
		return nil
	}
	value, word := "0", "off"
	if on {
		value, word = "1", "on"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, SettingSelfReviewException, value); err != nil {
		return classify(err)
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "settings", "app_setting", nil,
		actor.Name+" turned "+word+" the separation-of-duties exception for Accounts review").withChange(
		map[string]any{SettingSelfReviewException: prev}, map[string]any{SettingSelfReviewException: value})); err != nil {
		return err
	}
	return tx.Commit()
}

// UpsertStatutoryCategory saves the editable part of a seeded statutory
// category: its name, default authority, active flag and sort order. The code,
// period kind and budget scope are fixed rules, so there is no way to change
// them here and no way to add a category (id 0 is refused).
//
// The name and authority are cleaned by CleanLine (control, format and bidi
// characters dropped, ZWJ and ZWNJ kept, R5-11), are
// at most MaxNameLength characters, and the name may not be another
// category's once case and spacing are ignored (R3-15): the request form
// offers categories by name.
func (s *Store) UpsertStatutoryCategory(ctx context.Context, actor User, id int64, name, defaultAuthority string, active bool, sortOrder int) (int64, error) {
	return s.UpsertStatutoryCategoryAtRevision(ctx, actor, id, "", name, defaultAuthority, active, sortOrder)
}

// UpsertStatutoryCategoryAtRevision is UpsertStatutoryCategory from a row
// drawn at revision (StatutoryCategory.Revision): a save from a row older
// than the category is refused with StaleRevisionError and nothing is
// written (ruling R4-3). A blank revision is not checked.
func (s *Store) UpsertStatutoryCategoryAtRevision(ctx context.Context, actor User, id int64, revision, name, defaultAuthority string, active bool, sortOrder int) (int64, error) {
	name = CleanLine(name)
	defaultAuthority = CleanLine(defaultAuthority)
	if id == 0 {
		return 0, fmt.Errorf("%w: Statutory categories are fixed. Edit an existing one.", ErrValidation)
	}
	if name == "" {
		return 0, fmt.Errorf("%w: A statutory category needs a name.", ErrValidation)
	}
	if utf8.RuneCountInString(name) > MaxNameLength || utf8.RuneCountInString(defaultAuthority) > MaxNameLength {
		return 0, fmt.Errorf("%w: Keep a statutory category's name and default authority within %d characters each.", ErrValidation, MaxNameLength)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	taken, err := nameTakenTx(ctx, tx, name, `SELECT name FROM statutory_categories WHERE id<>?`, id)
	if err != nil {
		return 0, err
	}
	if taken {
		return 0, fmt.Errorf("%w: Another statutory category is already named %s. Choose a different name.", ErrValidation, name)
	}
	before, err := scanStatutoryCategory(tx.QueryRowContext(ctx, statutoryCategorySelect+` WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if err := requireFormRevision("statutory category", revision, before.Revision); err != nil {
		return 0, err
	}
	after := before
	after.Name, after.DefaultAuthority, after.Active, after.SortOrder = name, defaultAuthority, active, sortOrder
	// A save that changes nothing writes nothing (ADM-11).
	if after == before {
		return id, nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE statutory_categories SET name=?, default_authority=?, active=?, sort_order=? WHERE id=?`,
		name, defaultAuthority, boolInt(active), sortOrder, id)
	if err != nil {
		return 0, classify(err)
	}
	if err := affectedOne(res); err != nil {
		return 0, err
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "update", "statutory_category", &id,
		actor.Name+" saved statutory category "+name).withChange(statutoryCategoryAudit(before), statutoryCategoryAudit(after))); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// statutoryCategoryAudit is a statutory category as its audit row records it,
// with the snake_case keys the other rows use.
func statutoryCategoryAudit(c StatutoryCategory) map[string]any {
	return map[string]any{"id": c.ID, "code": c.Code, "name": c.Name, "period_kind": c.PeriodKind,
		"budget_scope": c.BudgetScope, "default_authority": c.DefaultAuthority, "active": c.Active, "sort_order": c.SortOrder}
}

// reservationsHeldQ lists, through q, the requests held to pay by the users
// that people selects (a query of user ids with one ? for arg), oldest
// first: those an Accounts Manager assigned them (AssignedBy set) and those
// they reserved for themselves. A user change or role change that leaves the
// holder unable to pay lists them so they can be reassigned. A reservation
// frozen by a cancellation request is listed too: it keeps processing_by, and
// a declined cancellation hands it straight back to the holder (a-L04).
func reservationsHeldQ(ctx context.Context, q querier, people string, arg int64) ([]Request, error) {
	rows, err := q.QueryContext(ctx, requestSelect+`
		WHERE (r.status='processing' OR (r.status='cancellation_requested' AND r.pre_cancel_status='processing'))
		AND r.processing_by IN (`+people+`)
		ORDER BY r.processing_at, r.id`, arg)
	if err != nil {
		return nil, err
	}
	return collectRequests(rows)
}

// UnreviewedWithoutAccountsManager counts the requests waiting in Accounts
// review when no active user other than an admin can review them, and is 0
// whenever someone can. The admin dashboard warns on a non-zero count.
func (s *Store) UnreviewedWithoutAccountsManager(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_requests
		WHERE status='accounts_review' AND NOT `+accountsManagerExistsSQL).Scan(&n)
	return n, err
}
