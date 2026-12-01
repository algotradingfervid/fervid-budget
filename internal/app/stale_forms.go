package app

// Stale admin forms (ruling R4-3, V-bud-01). A form that posts a whole record
// or screen back carries the revision it was drawn at and the audit mark read
// just before ("seen"). A save from a form older than what is stored is
// refused by the store with StaleRevisionError and nothing is written;
// staleRefusal turns it into the sentence the form is drawn again with,
// naming who changed what since the form was opened.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// staleChangesNamed is how many of the missed changes a refusal names; any
// earlier ones are counted.
const staleChangesNamed = 3

// formStamp is the revision and audit mark a page's form is drawn at. The
// mark is read first, so a change that lands between the two reads is named
// by a later refusal rather than missed.
func (a *App) formStamp(ctx context.Context, revision func() (string, error)) (string, int64, error) {
	seen, err := a.st.AuditMark(ctx)
	if err != nil {
		return "", 0, err
	}
	rev, err := revision()
	return rev, seen, err
}

// postedSeen is the audit mark a form was drawn at. A missing or unreadable
// mark only means the refusal cannot name the changes, so it reads as 0.
func postedSeen(r *http.Request) int64 {
	seen, err := strconv.ParseInt(r.FormValue("seen"), 10, 64)
	if err != nil || seen < 0 {
		return 0
	}
	return seen
}

// staleRefusal is the sentence for a stale save: lead ("These budgets
// changed since you opened them"), then who changed what since the form was
// drawn, from the audit rows after its mark about entityTypes (row entityID
// when above 0) that describe names, then that nothing was saved, and tail.
// describe returns "" for a row that is not about this form.
func (a *App) staleRefusal(r *http.Request, lead, tail string, describe func(store.AuditEntry) string, entityID int64, entityTypes ...string) (string, error) {
	changes, err := a.st.ChangesSince(r.Context(), postedSeen(r), entityID, entityTypes...)
	if err != nil {
		return "", err
	}
	var named []string
	for _, c := range changes {
		if what := describe(c); what != "" {
			named = append(named, c.ActorName+" "+what)
		}
	}
	msg := lead
	if n := len(named); n > 0 {
		if n > staleChangesNamed {
			earlier := n - staleChangesNamed
			named = append(named[n-staleChangesNamed:], fmt.Sprintf("and %d earlier %s", earlier, plural(earlier, "change", "changes")))
		}
		msg += ": " + strings.Join(named, "; ")
	}
	return msg + ". Nothing was saved. " + tail, nil
}

// summaryPhrase is an audit summary as the end of "<who> …": "Updated head
// Cement" becomes "updated head Cement".
func summaryPhrase(e store.AuditEntry) string {
	s := strings.TrimSpace(e.Summary)
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return "made a change"
	}
	return string(unicode.ToLower(r)) + s[size:]
}

// changedKeys is the "changed A, B and C" phrase for an audit row whose
// after snapshot is a map of keys, naming the keys labels knows; "" when it
// changed none of them.
func changedKeys(e store.AuditEntry, labels map[string]string, order []string) string {
	var after map[string]any
	if err := json.Unmarshal([]byte(e.AfterJSON), &after); err != nil {
		return ""
	}
	var names []string
	for _, k := range order {
		if _, ok := after[k]; ok {
			names = append(names, labels[k])
		}
	}
	if len(names) == 0 {
		return ""
	}
	if len(names) == 1 {
		return "changed " + names[0]
	}
	return "changed " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// budgetChangePhrase names one audited change that moves the Budgets screen
// for month: a head's amount that month (named from heads, head id to
// "Project / Head"), that month's budget plan, or a head or project edit
// (which may retire a box). Any other row is not about the screen.
func budgetChangePhrase(month string, heads map[int64]string) func(store.AuditEntry) string {
	return func(e store.AuditEntry) string {
		switch e.EntityType {
		case "budget":
			var before, after struct {
				HeadID int64
				Month  string
				Amount int64
			}
			if json.Unmarshal([]byte(e.AfterJSON), &after) != nil || after.Month != month {
				return ""
			}
			label := heads[after.HeadID]
			if label == "" {
				label = "a head's budget"
			}
			if e.BeforeJSON == "" || json.Unmarshal([]byte(e.BeforeJSON), &before) != nil {
				return "set " + label + " to " + money.FormatPaise(after.Amount)
			}
			return "changed " + label + " from " + money.FormatPaise(before.Amount) + " to " + money.FormatPaise(after.Amount)
		case "budget_month":
			var after struct{ Month string }
			if json.Unmarshal([]byte(e.AfterJSON), &after) != nil || after.Month != month {
				return ""
			}
			return "saved the budget lines for " + month
		default:
			return summaryPhrase(e)
		}
	}
}
