package store

// A request whose head or project was retired after it was raised (decision
// 15, V-bud-02): approving it stays allowed with a warning, but Accounts may
// not take it for processing until an administrator reactivates what it
// charges. This file is the one home of that rule.

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// retiredChargeSQL is true when request r charges a retired head or project:
// its own head, its own project, or any split line's head (a head whose
// project is retired counts as retired). It needs payment_requests as r.
const retiredChargeSQL = `(EXISTS(SELECT 1 FROM heads rch JOIN projects rcp ON rcp.id=rch.project_id WHERE rch.id=r.head_id AND (rch.active=0 OR rcp.active=0))
 OR EXISTS(SELECT 1 FROM projects rcp2 WHERE rcp2.id=r.project_id AND rcp2.active=0)
 OR EXISTS(SELECT 1 FROM request_splits rcs JOIN heads rcsh ON rcsh.id=rcs.head_id JOIN projects rcsp ON rcsp.id=rcsh.project_id
   WHERE rcs.request_id=r.id AND (rcsh.active=0 OR rcsp.active=0)))`

// RetiredCharge is one retired project/head a request charges. ProjectRetired
// says the whole project was retired (the head itself may still be ticked
// active); HeadRetired says the head itself was.
type RetiredCharge struct {
	Project, Head  string
	ProjectRetired bool
	HeadRetired    bool
}

// Phrase names what was retired: "the project Pune Metro" when the project
// was, otherwise "the head Pune Metro / Subcontractor bills".
func (c RetiredCharge) Phrase() string {
	if c.ProjectRetired {
		return "the project " + c.Project
	}
	return "the head " + c.Project + " / " + c.Head
}

// RetiredChargesText is the charges as one phrase with its verb:
// "the head A / B was retired", "the project A and the head C / D were retired".
// It is "" for none. Each project is named once.
func RetiredChargesText(charges []RetiredCharge) string {
	seen := map[string]bool{}
	var parts []string
	for _, c := range charges {
		p := c.Phrase()
		if !seen[p] {
			seen[p] = true
			parts = append(parts, p)
		}
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0] + " was retired"
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1] + " were retired"
}

// RetiredCharges lists the retired projects and heads request id charges, in
// name order; empty when it charges none.
func (s *Store) RetiredCharges(ctx context.Context, id int64) ([]RetiredCharge, error) {
	return retiredChargesQ(ctx, s.db, id)
}

func retiredChargesQ(ctx context.Context, q querier, id int64) ([]RetiredCharge, error) {
	rows, err := q.QueryContext(ctx, `SELECT p.name, h.name, p.active=0, h.active=0
		FROM (SELECT head_id FROM payment_requests WHERE id=? AND head_id IS NOT NULL
		      UNION SELECT head_id FROM request_splits WHERE request_id=?) x
		JOIN heads h ON h.id=x.head_id JOIN projects p ON p.id=h.project_id
		WHERE h.active=0 OR p.active=0 ORDER BY p.name, h.name`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RetiredCharge
	for rows.Next() {
		var c RetiredCharge
		if err := rows.Scan(&c.Project, &c.Head, &c.ProjectRetired, &c.HeadRetired); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// refuseRetiredCharge refuses taking request id for processing while it
// charges a retired head or project, with a sentence that says who must act.
func refuseRetiredCharge(ctx context.Context, q querier, id int64) error {
	charges, err := retiredChargesQ(ctx, q, id)
	if err != nil || len(charges) == 0 {
		return err
	}
	text := RetiredChargesText(charges)
	it := "it"
	if strings.HasSuffix(text, " were retired") {
		it = "them"
	}
	return retiredChargeError(fmt.Sprintf("%s. An administrator must reactivate %s before this request can be taken for processing.", upperFirstASCII(text), it))
}

// ErrRetiredCharge marks the refusal to take a request for processing while
// it charges a retired head or project. The error is also ErrValidation, so
// it is shown as its sentence wherever a validation refusal is.
var ErrRetiredCharge = errors.New("the request charges a retired head or project")

// retiredChargeError is refuseRetiredCharge's error: its sentence, matching
// both ErrRetiredCharge and ErrValidation.
type retiredChargeError string

func (e retiredChargeError) Error() string { return ErrValidation.Error() + ": " + string(e) }

func (e retiredChargeError) Is(target error) bool {
	return target == ErrRetiredCharge || target == ErrValidation
}

// upperFirstASCII capitalises a leading ASCII letter (the phrases above start
// with "the").
func upperFirstASCII(s string) string {
	if s != "" && s[0] >= 'a' && s[0] <= 'z' {
		return string(s[0]-'a'+'A') + s[1:]
	}
	return s
}
