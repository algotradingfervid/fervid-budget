// users.go creates, reads and saves user accounts, keeps the older users.role
// column in step with the assigned roles, and tracks failed logins.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// CreateUser creates a user and lets the legacy role string decide their first
// role, as it always has. Seeding and the tests use this shape.
func (s *Store) CreateUser(ctx context.Context, email, name, hash, role string, active bool) (int64, error) {
	return s.CreateUserWithRoles(ctx, email, name, hash, role, active, nil)
}

// CreateUserWithRoles creates a user and gives them exactly the roles named.
// With no roles named, the role string decides the first role
// (assignDefaultRoleTx), which is how seeding and tests create users.
func (s *Store) CreateUserWithRoles(ctx context.Context, email, name, hash, role string, active bool, roleIDs []int64) (int64, error) {
	return s.createUserWithRoles(ctx, User{}, email, name, hash, role, active, roleIDs)
}

// CreateManagedUser creates a user from the Users screen. At least one role is
// required, and actor may only grant roles within their own permissions (the
// delegation ceiling), checked in the same transaction as the insert, which
// also writes the audit row.
func (s *Store) CreateManagedUser(ctx context.Context, actor User, email, name, hash string, active bool, roleIDs []int64) (int64, error) {
	if len(roleIDs) == 0 {
		return 0, ErrValidation
	}
	return s.createUserWithRoles(ctx, actor, email, name, hash, "data_entry", active, roleIDs)
}

// createUserWithRoles inserts the user and their roles in one transaction.
// An actor with id 0 means an internal caller (seeding, tests): no delegation
// check, no duplicate-name check, no audit row, and role decides users.role.
// Otherwise users.role follows the granted roles, a name another user has is
// refused (R5-11), and the creation is audited in the same transaction.
func (s *Store) createUserWithRoles(ctx context.Context, actor User, email, name, hash, role string, active bool, roleIDs []int64) (int64, error) {
	email = strings.ToLower(CleanToken(email))
	name = CleanLine(name)
	if err := validateUserFields(email, name, role); err != nil {
		return 0, err
	}
	if role == "" {
		role = "data_entry"
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if actor.ID != 0 {
		if err := requireRoleCeiling(ctx, tx, actor.ID, roleIDs); err != nil {
			return 0, err
		}
	}
	if actor.ID != 0 {
		if role, err = legacyRoleTx(ctx, tx, roleIDs); err != nil {
			return 0, err
		}
		if err := requireUserNameFreeTx(ctx, tx, 0, name); err != nil {
			return 0, err
		}
	}
	if err := requireEmailUnusedTx(ctx, tx, email, 0); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO users(email,name,password_hash,role,active) VALUES(?,?,?,?,?)`,
		email, name, hash, role, boolInt(active))
	if err != nil {
		return 0, classify(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	wanted := dedupeIDs(roleIDs, true)
	if len(wanted) == 0 {
		if err := assignDefaultRoleTx(ctx, tx, id, role); err != nil {
			return 0, err
		}
	} else {
		for _, rid := range wanted {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO user_roles(user_id,role_id) VALUES(?,?) ON CONFLICT(user_id,role_id) DO NOTHING`,
				id, rid); err != nil {
				return 0, classify(err)
			}
		}
	}
	if actor.ID != 0 {
		// The same fields the edit row records, so the roles granted at
		// creation are on record (ADM-04).
		roleIDs, err := userRoleIDs(ctx, tx, id)
		if err != nil {
			return 0, err
		}
		slices.Sort(roleIDs)
		if err := recordAuditTx(ctx, tx, auditBy(actor, "create", "user", &id, "Created user "+email).withChange(nil,
			map[string]any{"email": email, "name": name, "role": role, "active": active, "role_ids": roleIDs})); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// UserRoleSets maps every user who holds a role to the set of role ids they
// hold, in one query: the Users and Roles screens read it instead of asking
// for each user's roles in turn.
func (s *Store) UserRoleSets(ctx context.Context) (map[int64]map[int64]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id,role_id FROM user_roles`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sets := map[int64]map[int64]bool{}
	for rows.Next() {
		var userID, roleID int64
		if err := rows.Scan(&userID, &roleID); err != nil {
			return nil, err
		}
		if sets[userID] == nil {
			sets[userID] = map[int64]bool{}
		}
		sets[userID][roleID] = true
	}
	return sets, rows.Err()
}

// requireEmailUnusedTx refuses (ErrDuplicate) a new email that equals a stored
// one, other than user exceptID's own, once that is cleaned too. Emails
// stored before CleanToken may still hold an invisible character, which the
// unique index cannot see past. Creating a user and correcting a user's email
// (saveUserTx) are the writers that run it.
func requireEmailUnusedTx(ctx context.Context, tx *sql.Tx, cleaned string, exceptID int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,email FROM users`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var stored string
		if err := rows.Scan(&id, &stored); err != nil {
			return err
		}
		if id == exceptID {
			continue
		}
		if strings.ToLower(CleanToken(stored)) == cleaned {
			return fmt.Errorf("%w: a user with this email already exists", ErrDuplicate)
		}
	}
	return rows.Err()
}

// EnsureUser creates the user unless one with this email already exists.
func (s *Store) EnsureUser(ctx context.Context, email, name, hash, role string) error {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE email=?`, strings.ToLower(email)).Scan(&id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = s.CreateUser(ctx, email, name, hash, role, true)
	return err
}

// UserByEmail looks a user up by email (case-insensitive), or ErrNotFound.
// The email as typed is tried first, so an account stored before emails were
// cleaned (with an invisible character in it) still signs in, and a twin that
// differs only by that character keeps its own account; then the cleaned email
// (CleanToken), so a pasted invisible character still finds its user.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := ErrNotFound
	for _, key := range emailKeys(email) {
		u, err = scanUser(s.db.QueryRowContext(ctx, `SELECT id,email,name,password_hash,role,active,created_at,updated_at,default_approver_id,session_version FROM users WHERE email=?`, key))
		if !errors.Is(err, ErrNotFound) {
			break
		}
	}
	return u, err
}

// emailKeys are the stored forms an email typed at sign-in is looked up by,
// in order: as typed (lower-cased and trimmed), then cleaned, when that
// differs.
func emailKeys(email string) []string {
	exact, cleaned := strings.ToLower(strings.TrimSpace(email)), strings.ToLower(CleanToken(email))
	if cleaned == exact {
		return []string{exact}
	}
	return []string{exact, cleaned}
}

// updateByEmail runs query, whose only argument is an email, for the first of
// emailKeys(email) that matches a user, as UserByEmail looks users up.
func (s *Store) updateByEmail(ctx context.Context, query, email string) error {
	for _, key := range emailKeys(email) {
		res, err := s.db.ExecContext(ctx, query, key)
		if err != nil {
			return classify(err)
		}
		if n, err := res.RowsAffected(); err != nil || n > 0 {
			return err
		}
	}
	return nil
}

// UserByID looks a user up by id, or ErrNotFound.
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,email,name,password_hash,role,active,created_at,updated_at,default_approver_id,session_version FROM users WHERE id=?`, id)
	return scanUser(row)
}

// ListUsers returns every user, active or not, ordered by name.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,email,name,password_hash,role,active,created_at,updated_at,default_approver_id,session_version FROM users ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpdateUser rewrites a user's name, users.role, active flag and (when
// passwordHash is not empty) password, and leaves their roles alone. Only tests
// call it, for example to deactivate a signed-in user. Screens save users with
// SaveUser: UpdateUser checks the last-active-administrator rule outside its
// transaction, so two concurrent calls could both pass it.
func (s *Store) UpdateUser(ctx context.Context, id int64, name, role string, active bool, passwordHash string) error {
	name = CleanLine(name)
	if err := validateUserFields("placeholder@example.invalid", name, role); err != nil {
		return err
	}
	if err := s.RequireAnotherActiveAdmin(ctx, id, role, active); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if passwordHash != "" || !active {
		if _, err = tx.ExecContext(ctx, `UPDATE users SET session_version=session_version+1 WHERE id=?`, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM password_resets WHERE user_id=?`, id); err != nil {
			return err
		}
	}
	// An empty passwordHash keeps the current password.
	if _, err = tx.ExecContext(ctx, `UPDATE users SET name=?, role=?, active=?, password_hash=COALESCE(NULLIF(?,''),password_hash), updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		name, role, boolInt(active), passwordHash, id); err != nil {
		return classify(err)
	}
	return tx.Commit()
}

// UserSaveInput is one submission of the Users screen's edit sheet: the profile,
// the role assignment and the default approver together. They arrive together
// because they are saved together — see SaveUser.
type UserSaveInput struct {
	ID     int64
	Name   string
	Role   string
	Active bool
	// PasswordHash is empty when the sheet was submitted without a new password.
	PasswordHash string
	// RoleIDs replaces the user's entire role assignment. A nil slice clears it,
	// which is what unticking every box means.
	RoleIDs []int64
	// DefaultApproverID is 0 to clear the field.
	DefaultApproverID int64
	// Email is the sign-in email the sheet posted. Blank, or equal to the
	// stored one once both are cleaned, keeps it. A different one corrects it
	// (decision 25): only an administrator may, it is cleaned and checked as
	// on create, and it ends the user's sessions and reset links.
	Email string
	// Revision is the UserRevision the sheet was drawn at; a save from an
	// older sheet is refused (ruling R4-3). Blank is not checked.
	Revision string
}

// SaveUser saves the Users screen's edit sheet — profile, roles and default
// approver — and its audit row in one transaction, so a refused save changes
// nothing. Before any write it checks that the sheet is not older than the
// user (in.Revision), the profile fields, that actor may grant
// these roles (the role ceiling), that every role exists, that the last active
// administrator is not removed, and that nobody is their own default approver.
// A new password or a deactivation also ends the user's sessions and cancels
// their password-reset links.
func (s *Store) SaveUser(ctx context.Context, actor User, in UserSaveInput) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveUserTx(ctx, tx, actor, in); err != nil {
		return err
	}
	return tx.Commit()
}

// saveUserTx is SaveUser inside tx. UserChangeStrands runs it too, in a
// transaction it rolls back.
func saveUserTx(ctx context.Context, tx *sql.Tx, actor User, in UserSaveInput) error {
	name := CleanLine(in.Name)
	if err := validateUserFields("placeholder@example.invalid", name, in.Role); err != nil {
		return err
	}
	// Zero stays in, so the role check below rejects it as an unknown role.
	roleIDs := dedupeIDs(in.RoleIDs, false)

	if in.Revision != "" {
		current, err := userRevisionQ(ctx, tx, in.ID)
		if err != nil {
			return err
		}
		if err := requireFormRevision("user", in.Revision, current); err != nil {
			return err
		}
	}

	var err error
	if err := protectUserChange(ctx, tx, actor.ID, in.ID, roleIDs, in.Active); err != nil {
		return err
	}
	if in.Role, err = legacyRoleTx(ctx, tx, roleIDs); err != nil {
		return err
	}

	// The current profile and roles, read inside the transaction, are the
	// audit "before".
	var currentRole, currentName, email string
	var currentActive int
	var currentApprover int64
	if err := tx.QueryRowContext(ctx, `SELECT role,active,name,email,COALESCE(default_approver_id,0) FROM users WHERE id=?`, in.ID).
		Scan(&currentRole, &currentActive, &currentName, &email, &currentApprover); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	currentRoleIDs, err := userRoleIDs(ctx, tx, in.ID)
	if err != nil {
		return err
	}
	slices.Sort(currentRoleIDs)
	// The email is corrected only when the posted one differs from the stored
	// one once both are cleaned, so a stored email that still holds an
	// invisible character is kept as it is by an ordinary save.
	newEmail := email
	if posted := strings.ToLower(CleanToken(in.Email)); posted != "" && posted != strings.ToLower(CleanToken(email)) {
		isAdmin, err := adminMember(ctx, tx, actor.ID)
		if err != nil {
			return err
		}
		if !isAdmin {
			return fmt.Errorf("%w: only an administrator can change a user's sign-in email", ErrForbidden)
		}
		if err := validateUserFields(posted, name, in.Role); err != nil {
			return err
		}
		if err := requireEmailUnusedTx(ctx, tx, posted, in.ID); err != nil {
			return err
		}
		newEmail = posted
	}
	emailChanged := newEmail != email
	// A rename may not take another user's name (R5-11); each of a stored pair
	// of twins can still be saved under the name it has.
	if NameKey(name) != NameKey(currentName) {
		if err := requireUserNameFreeTx(ctx, tx, in.ID, name); err != nil {
			return err
		}
	}
	var approver any
	// A leaver raises nothing more, so deactivating them neither asks for a
	// usable default approver nor changes the stored one, whatever was posted
	// (ruling R3-13). Reactivating them checks it again. requireDefaultApproverTx
	// also refuses a user as their own default approver.
	if in.Active {
		if err := requireDefaultApproverTx(ctx, tx, in.ID, in.DefaultApproverID); err != nil {
			return err
		}
	} else {
		in.DefaultApproverID = currentApprover
	}
	if in.DefaultApproverID != 0 {
		approver = in.DefaultApproverID
	}
	// A save that changes nothing writes nothing, audit row included (R5-11).
	if !emailChanged && name == currentName && in.Role == currentRole && in.Active == (currentActive == 1) && in.PasswordHash == "" &&
		in.DefaultApproverID == currentApprover && slices.Equal(slices.Sorted(slices.Values(roleIDs)), currentRoleIDs) {
		return nil
	}

	// An empty PasswordHash keeps the current password.
	if _, err := tx.ExecContext(ctx, `UPDATE users SET email=?, name=?, role=?, active=?, password_hash=COALESCE(NULLIF(?,''),password_hash), default_approver_id=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		newEmail, name, in.Role, boolInt(in.Active), in.PasswordHash, approver, in.ID); err != nil {
		return classify(err)
	}
	// Administrator password changes, email corrections and deactivation end
	// every session and supersede email reset links already issued.
	// Re-activation must not resurrect an old credential.
	if in.PasswordHash != "" || !in.Active || emailChanged {
		if _, err = tx.ExecContext(ctx, `UPDATE users SET session_version=session_version+1 WHERE id=?`, in.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM password_resets WHERE user_id=?`, in.ID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_roles WHERE user_id=?`, in.ID); err != nil {
		return err
	}
	for _, id := range roleIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_roles(user_id,role_id) VALUES(?,?)`, in.ID, id); err != nil {
			return classify(err)
		}
	}
	// This is the edit's only audit row, so it carries the whole change. Role
	// ids are sorted on both sides, so an unchanged set never reads as a change,
	// no default approver is null (shown as "None"), and "password_changed" is
	// written only when a new password was set (V-adm-20).
	before := map[string]any{"email": email, "name": currentName, "role": currentRole, "active": currentActive == 1,
		"role_ids": currentRoleIDs, "default_approver_id": nullableID(currentApprover)}
	after := map[string]any{"email": newEmail, "name": name, "role": in.Role, "active": in.Active,
		"role_ids": slices.Sorted(slices.Values(roleIDs)), "default_approver_id": nullableID(in.DefaultApproverID)}
	if in.PasswordHash != "" {
		after["password_changed"] = true
	}
	summary := "Updated user " + name
	if emailChanged {
		summary += ": sign-in email changed from " + email + " to " + newEmail + ", and they were signed out everywhere"
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "update", "user", &in.ID, summary).withChange(before, after)); err != nil {
		return err
	}
	return nil
}

// RequireAnotherActiveAdmin prevents disabling or demoting the final active
// administrator. It is deliberately public so callers can surface a useful
// validation message before displaying a confirmation form.
func (s *Store) RequireAnotherActiveAdmin(ctx context.Context, userID int64, nextRole string, nextActive bool) error {
	var currentRole string
	var currentActive int
	if err := s.db.QueryRowContext(ctx, `SELECT role,active FROM users WHERE id=?`, userID).Scan(&currentRole, &currentActive); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if currentRole != "admin" || currentActive != 1 || (nextRole == "admin" && nextActive) {
		return nil
	}
	var others int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='admin' AND active=1 AND id<>?`, userID).Scan(&others); err != nil {
		return err
	}
	if others == 0 {
		return fmt.Errorf("%w: at least one active administrator is required", ErrValidation)
	}
	return nil
}

// RecordFailedLogin adds one to a known user's failed sign-in count. Unknown
// email addresses record nothing and report nothing, to avoid account
// enumeration. Nothing locks the account: sign-in throttling limits guessing.
func (s *Store) RecordFailedLogin(ctx context.Context, email string) error {
	return s.updateByEmail(ctx, `UPDATE users SET attempt_count=attempt_count+1, last_attempt=CURRENT_TIMESTAMP, updated_at=CURRENT_TIMESTAMP WHERE email=?`, email)
}

// ResetLoginFailures is the email-oriented companion for login handlers that
// do not retain a user ID after authentication has succeeded.
func (s *Store) ResetLoginFailures(ctx context.Context, email string) error {
	return s.updateByEmail(ctx, `UPDATE users SET attempt_count=0,last_attempt=NULL,updated_at=CURRENT_TIMESTAMP WHERE email=?`, email)
}

// scanUser reads one users row selected as id,email,name,password_hash,role,
// active,created_at,updated_at,default_approver_id,session_version.
func scanUser(scanner rowScanner) (User, error) {
	var u User
	var active int
	var approver sql.NullInt64
	err := scanner.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.Role, &active, &u.CreatedAt, &u.UpdatedAt, &approver, &u.SessionVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.Active = active == 1
	u.DefaultApproverID = approver.Int64
	return u, err
}

// requireUserNameFreeTx refuses name when a user other than id has the same
// NameKey (R5-11): the approver pickers show names alone, so two people with
// one name could not be told apart there. When every twin is deactivated the
// refusal says so, since the admin may mean to reactivate that person.
func requireUserNameFreeTx(ctx context.Context, tx *sql.Tx, id int64, name string) error {
	activeTwin, err := nameTakenTx(ctx, tx, name, `SELECT name FROM users WHERE id<>? AND active=1`, id)
	if err != nil {
		return err
	}
	if activeTwin {
		return fmt.Errorf("%w: another user already has this name. Add an initial or a surname, so the two can be told apart wherever an approver is chosen", ErrValidation)
	}
	inactiveTwin, err := nameTakenTx(ctx, tx, name, `SELECT name FROM users WHERE id<>? AND active<>1`, id)
	if err != nil || !inactiveTwin {
		return err
	}
	return fmt.Errorf("%w: a deactivated user already has this name. Reactivate them, or add an initial or a surname to tell them apart", ErrValidation)
}

// validateUserFields checks the email, name and users.role value ("" means
// the default). The email must be one bare address (R3-15), as a vendor's
// is: the mailer drops anything else without a word. A name of invisible
// characters alone is blank (R4-4).
func validateUserFields(email, name, role string) error {
	if strings.TrimSpace(email) == "" || !strings.Contains(email, "@") || IsBlank(name) {
		return fmt.Errorf("%w: email and name are required", ErrValidation)
	}
	if !validOneEmail(email) {
		return fmt.Errorf("%w: enter one email address, such as rani@example.com", ErrValidation)
	}
	if utf8.RuneCountInString(strings.TrimSpace(name)) > MaxNameLength {
		return NameTooLongError{Kind: "user"}
	}
	if role != "" && role != "admin" && role != "data_entry" {
		return fmt.Errorf("%w: invalid user role", ErrValidation)
	}
	return nil
}

// dedupeIDs returns ids without repeats, keeping first-seen order. With
// dropZero it also leaves out 0 (an unticked or empty form value).
func dedupeIDs(ids []int64, dropZero bool) []int64 {
	out := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if (dropZero && id == 0) || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// legacyRoleTx returns the users.role value these roles imply: "admin" when
// any of them is the system Admin role, otherwise "data_entry". The column is
// kept in step with the roles so it never contradicts them.
func legacyRoleTx(ctx context.Context, tx *sql.Tx, roleIDs []int64) (string, error) {
	role := "data_entry"
	for _, id := range roleIDs {
		var admin bool
		if err := tx.QueryRowContext(ctx, `SELECT is_system=1 AND name='Admin' FROM roles WHERE id=?`, id).Scan(&admin); err != nil {
			return "", err
		}
		if admin {
			role = "admin"
		}
	}
	return role, nil
}

// UserListOptions is one page of the users screen: the users whose name or
// email holds Query (ignoring ASCII case), Limit of them (100 when unset)
// from Offset.
type UserListOptions struct {
	Query  string
	Limit  int
	Offset int
}

// ListUsersPage returns one page of the users opt matches, ordered by name,
// how many users match in all, counted over the whole filter (PERF-08), and
// the offset the page starts at: the last page's when opt.Offset is past the
// end (R5-7).
func (s *Store) ListUsersPage(ctx context.Context, opt UserListOptions) (users []User, total, offset int, err error) {
	where, args := ``, []any{}
	// Joiners are ignored when matching (decision 7, search_match.go).
	if n := newLikeNeedle(opt.Query); n.text != "" {
		where = ` WHERE ` + n.like("name") + ` OR ` + n.like("email")
		args = append(args, n.pattern, n.pattern)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`+where, args...).Scan(&total); err != nil {
		return nil, 0, 0, err
	}
	if opt.Limit <= 0 {
		opt.Limit = 100
	}
	offset = PageOffset(opt.Offset, total, opt.Limit)
	rows, err := s.db.QueryContext(ctx, `SELECT id,email,name,password_hash,role,active,created_at,updated_at,default_approver_id,session_version
		FROM users`+where+` ORDER BY name, id LIMIT ? OFFSET ?`, append(args, opt.Limit, offset)...)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, 0, err
		}
		users = append(users, u)
	}
	return users, total, offset, rows.Err()
}
