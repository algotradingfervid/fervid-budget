// stranded_requests.go is the one home of "stranded work" (d-L05): an open
// request waiting on someone who can no longer act on it. Its approver must
// decide it and no longer may (deactivated, or no longer passing approverSQL
// after a role change), or the accountant holding it to pay was deactivated.
// The request page's waiting line, the request cards, the administrator's
// Home area and the /requests?bucket=stranded list all read it from here.

package store

// approverCanActSQL is true while request r's approver may approve it:
// approverSQL holds for them (active, the approval grant, a request scope
// that reaches it). A verbal approval counts only from such an approver
// (verbalPayableSQL); its negation is strandedApproverSQL.
const approverCanActSQL = `EXISTS(SELECT 1 FROM users u WHERE u.id=r.manager_id AND ` + approverSQL + `)`

// strandedApproverSQL is true for a request r waiting on its approver's
// decision (pending, a cancellation to decide, a partial payment to review)
// when that approver may no longer approve: approverSQL fails for them.
const strandedApproverSQL = `r.status IN ('pending','cancellation_requested','partial_review')
 AND NOT ` + approverCanActSQL

// holderInactiveSQL is true when the accountant named as r's holder
// (processing_by) is deactivated, whatever r's status. A cancellation asked
// from processing keeps processing_by, so a decline returns the request to
// this holder (Request.HolderAccountInactive, the decline sheet's wording).
const holderInactiveSQL = `EXISTS(SELECT 1 FROM users shu WHERE shu.id=r.processing_by AND shu.active=0)`

// strandedHolderSQL is true for a request r reserved to pay by an
// accountant whose account is deactivated.
const strandedHolderSQL = `r.status='processing' AND ` + holderInactiveSQL

// strandedSQL is either kind. The status test comes first and on its own, so
// idx_requests_status narrows it to the four open statuses before the OR.
const strandedSQL = `(r.status IN ('pending','cancellation_requested','partial_review','processing')
 AND ((` + strandedApproverSQL + `) OR (` + strandedHolderSQL + `)))`

// Stranded reports whether r waits on someone who can no longer act on it
// (strandedSQL): an approver who may not approve, or an inactive holder.
func (r Request) Stranded() bool { return r.ApproverCannotAct || r.HolderInactive }
