package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Leak fix "forms" (d-L01, d-L02, d-L07): a value a request already holds
// that is no longer offered (an approver who can no longer approve, a retired
// recoverable category, an inactive vendor) is shown and then refused by name,
// never quietly swapped for another.

// ApproverGoneError refuses an edit that keeps the request's approver after
// that person can no longer approve (deactivated, or lost the grant or the
// scope). The edit form shows them marked, so the refusal names them.
type ApproverGoneError struct {
	Name      string
	ChoiceOff bool // allow_approver_choice is off: the requester cannot pick another
}

func (e ApproverGoneError) Error() string {
	if e.ChoiceOff {
		return ErrValidation.Error() + ": " + e.Name + " can no longer approve. Ask an administrator to reassign this request or set your default approver."
	}
	return ErrValidation.Error() + ": " + e.Name + " can no longer approve. Choose another approver."
}

func (e ApproverGoneError) Unwrap() error { return ErrValidation }

// RetiredCategoryError refuses a request whose recoverable category has been
// retired. The forms keep it shown and selected ("EMD (retired)").
type RetiredCategoryError struct{ Name string }

func (e RetiredCategoryError) Error() string {
	return ErrValidation.Error() + ": " + e.Name + " has been retired. Choose another category."
}

func (e RetiredCategoryError) Unwrap() error { return ErrValidation }

// requireKeptApproverTx refuses an edit that keeps the stored approver once
// they can no longer approve. Choosing anybody else is checked as usual by
// validateRequestRefs.
func requireKeptApproverTx(ctx context.Context, q rowQuerier, stored Request, managerID int64) error {
	if managerID <= 0 || managerID != stored.ManagerID {
		return nil
	}
	_, eligible, err := approverStanding(ctx, q, managerID)
	if err != nil || eligible {
		return err
	}
	choice, err := appSetting(ctx, q, "allow_approver_choice")
	if err != nil {
		return err
	}
	return ApproverGoneError{Name: stored.ManagerName, ChoiceOff: choice == "0"}
}

// retiredCategory returns a RetiredCategoryError when code names a retired
// recoverable category, and nil for an active, empty or unknown code (an
// unknown one gets validateRequestInput's own refusal).
func retiredCategory(ctx context.Context, q rowQuerier, code string) error {
	if code == "" {
		return nil
	}
	var name string
	err := q.QueryRowContext(ctx, `SELECT name FROM recoverable_categories WHERE code=? AND active=0`, code).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return RetiredCategoryError{Name: name}
}

// ReraiseBlockedError refuses re-raising a rejected request whose copy would
// name something no longer usable. ReraiseBlocker gives the sentence, and the
// request page shows it in place of the Re-raise button.
type ReraiseBlockedError struct{ Msg string }

func (e ReraiseBlockedError) Error() string { return ErrValidation.Error() + ": " + e.Msg }

func (e ReraiseBlockedError) Unwrap() error { return ErrValidation }

// ReraiseBlocker returns why req cannot be re-raised as it stands, or "".
// It is the one home of that rule: the request page hides Re-raise when it
// returns a reason, and ReraiseRequest refuses with the same sentence. The
// copy keeps the original's vendor, project, head and category (the requester
// cannot change them before it is raised), so any of those retired blocks it.
func (s *Store) ReraiseBlocker(ctx context.Context, req Request) (string, error) {
	return reraiseBlockerQ(ctx, s.db, req)
}

func reraiseBlockerQ(ctx context.Context, q querier, req Request) (string, error) {
	if req.VendorID != nil {
		var name, status string
		err := q.QueryRowContext(ctx, `SELECT name, status FROM vendors WHERE id=?`, *req.VendorID).Scan(&name, &status)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		if err == nil && status != "active" {
			return fmt.Sprintf("Its vendor %s is inactive. Reactivate the vendor to re-raise.", name), nil
		}
	}
	if req.Treatment == "recoverable" {
		var gone RetiredCategoryError
		if err := retiredCategory(ctx, q, req.RecoverableCategory); errors.As(err, &gone) {
			return fmt.Sprintf("Its category %s has been retired. Raise a new request in another category.", gone.Name), nil
		} else if err != nil {
			return "", err
		}
	}
	// A statutory row's project and head only echo its first split line, so
	// its category and every split line are checked instead (r2a-L08, r2a-U1).
	if req.Type == "statutory" {
		return statutoryReraiseBlocker(ctx, q, req)
	}
	if req.HeadID != nil {
		return retiredHeadBlocker(ctx, q, *req.HeadID)
	} else if req.ProjectID != nil {
		var project string
		var active int
		err := q.QueryRowContext(ctx, `SELECT name, active FROM projects WHERE id=?`, *req.ProjectID).Scan(&project, &active)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		if err == nil && active != 1 {
			return fmt.Sprintf("Its project %s has been retired. Raise a new request against an open project.", project), nil
		}
	}
	return "", nil
}

// retiredHeadBlocker is ReraiseBlocker's sentence for a head, or its project,
// retired since; "" while both are open or the head is unknown.
func retiredHeadBlocker(ctx context.Context, q rowQuerier, headID int64) (string, error) {
	var head, project string
	var headActive, projectActive int
	err := q.QueryRowContext(ctx, `SELECT h.name, h.active, p.name, p.active FROM heads h JOIN projects p ON p.id=h.project_id WHERE h.id=?`, headID).
		Scan(&head, &headActive, &project, &projectActive)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if projectActive != 1 {
		return fmt.Sprintf("Its project %s has been retired. Raise a new request against an open project.", project), nil
	}
	if headActive != 1 {
		return fmt.Sprintf("Its budget head %s has been retired. Raise a new request against an open head.", head), nil
	}
	return "", nil
}

// statutoryReraiseBlocker is ReraiseBlocker for a statutory request: its
// category retired, or any split line's head or project retired.
func statutoryReraiseBlocker(ctx context.Context, q querier, req Request) (string, error) {
	var name string
	var active int
	err := q.QueryRowContext(ctx, `SELECT name, active FROM statutory_categories WHERE code=?`, req.StatutoryCategory).Scan(&name, &active)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if err == nil && active != 1 {
		return fmt.Sprintf("Its statutory category %s has been retired. Raise a new request in a category that is still in use.", name), nil
	}
	splits, err := requestSplitsQ(ctx, q, req.ID)
	if err != nil {
		return "", err
	}
	for _, sp := range splits {
		if why, err := retiredHeadBlocker(ctx, q, sp.HeadID); err != nil || why != "" {
			return why, err
		}
	}
	return "", nil
}
