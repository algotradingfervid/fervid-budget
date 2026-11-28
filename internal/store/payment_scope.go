// payment_scope.go holds the payment data scope rule, and the visibility
// re-check that Accounts' write paths run inside their transaction before they
// touch a request.
package store

import (
	"context"
	"database/sql"
)

// paymentScopeReach is the payment data scope rule, the one place it is
// written. "all" reaches every payment; "own" and "assigned" (which has no
// routed-to meaning on payments) reach only the payments the viewer entered;
// "" (the role editor's "None") and any other value reach none.
// paymentScopeSQL applies it in SQL and PaymentScopeReaches to one payment.
func paymentScopeReach(scope string) (every, enteredOnly bool) {
	switch scope {
	case ScopeAll:
		return true, false
	case ScopeOwn, ScopeAssigned:
		return false, true
	default:
		return false, false
	}
}

// paymentScopeSQL is the payment scope rule as a predicate over the payments
// row aliased as alias, with its bound arguments.
func paymentScopeSQL(alias, scope string, viewerID int64) (string, []any) {
	switch every, enteredOnly := paymentScopeReach(scope); {
	case every:
		return `1`, nil
	case enteredOnly:
		return alias + `.entered_by=?`, []any{viewerID}
	default:
		return `0`, nil
	}
}

// PaymentScopeReaches applies the payment scope rule to one payment, so a
// payment the ledger hides cannot be opened by id either.
func PaymentScopeReaches(scope string, viewerID int64, p Payment) bool {
	every, enteredOnly := paymentScopeReach(scope)
	return every || (enteredOnly && p.EnteredBy == viewerID)
}

// paymentRequestScopeTx re-checks, inside the writer transaction, that the actor
// may still see the request they are about to reserve, settle or review. Holding
// a reservation or knowing the id does not preserve visibility after a role or
// activity change, and reading the permissions in the same transaction means a
// permission edit cannot race a payment form that was opened earlier.
//
// A request the actor may not see answers ErrNotFound, exactly as a request that
// does not exist, so the id space cannot be probed.
func paymentRequestScopeTx(ctx context.Context, tx *sql.Tx, actorID, requestID int64) error {
	_, _, err := requestVisibleTx(ctx, tx, actorID, requestID)
	return err
}
