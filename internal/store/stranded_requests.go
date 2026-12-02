// stranded_requests.go is the one home of "can act" and "stranded work"
// (d-L05, decision 3): an open request waiting on someone who can no longer
// act on its step. Whether a person can act on a step is one test per step,
// below: active, and holding the grant or scope for that step. It drives the
// request page's waiting line and its "(can't act)" mark, the request cards,
// the administrator's Home tile, the /requests?bucket=stranded list, the
// confirmation shown when a user or a role is saved (changeStrands), the
// verbal giver's reassign refusal (VerbalReassignRefusal) and whether an
// action notice still needs its reader (RetireNotices).

package store

// The "can act" test, per step, over the user aliased u and the request
// aliased r. A caller writes EXISTS(SELECT 1 FROM users u WHERE u.id=<who>
// AND <step>).
//
// canApproveSQL is deciding a request as its approver, and recording a
// verbal approval: approverSQL (active, approval:approve, request:view, a
// request scope of assigned or all, which reaches every request routed to
// them).
const canApproveSQL = approverSQL

// canPaySQL is paying a request held to pay: active, payment:process, and
// able to see the request (CanPayRequest's grant and scope).
const canPaySQL = `u.active=1 AND EXISTS(SELECT 1 FROM user_roles ur JOIN role_permissions rp ON rp.role_id=ur.role_id
  WHERE ur.user_id=u.id AND rp.resource='payment' AND rp.action='process') AND ` + canSeeRequestSQL

// canCorrectSQL is correcting a request returned to its requester: active,
// request:edit, and able to see the request.
const canCorrectSQL = `u.active=1 AND EXISTS(SELECT 1 FROM user_roles ur JOIN role_permissions rp ON rp.role_id=ur.role_id
  WHERE ur.user_id=u.id AND rp.resource='request' AND rp.action='edit') AND ` + canSeeRequestSQL

// canAnswerSQL is answering Accounts' hold as the requester: active,
// request:comment, and able to see the request.
const canAnswerSQL = `u.active=1 AND EXISTS(SELECT 1 FROM user_roles ur JOIN role_permissions rp ON rp.role_id=ur.role_id
  WHERE ur.user_id=u.id AND rp.resource='request' AND rp.action='comment') AND ` + canSeeRequestSQL

// canReviewSQL is reviewing a request in Accounts review: active,
// accounts_review:approve, and able to see the request.
const canReviewSQL = `u.active=1 AND ` + userHasGrantSQL + `'accounts_review' AND rp.action='approve') AND ` + canSeeRequestSQL

// canPayVerbalSQL is being told a request may be paid on a verbal approval:
// active, payment:pay_verbal, and able to see the request. Who may in fact
// pay it lives in verbal_pay.go (MayPayVerbalOn).
const canPayVerbalSQL = `u.active=1 AND ` + userHasGrantSQL + `'payment' AND rp.action='pay_verbal') AND ` + canSeeRequestSQL

// canUnholdSQL is lifting Accounts' hold (MayUnhold, holdKeeper): active,
// payment:hold, able to see the request, neither its requester nor its
// approver, and for its status anyone (approved), an Accounts Manager
// (accounts_review) or its holder (processing).
const canUnholdSQL = `u.active=1 AND ` + userHasGrantSQL + `'payment' AND rp.action='hold') AND ` + canSeeRequestSQL + `
 AND r.requester_id<>u.id AND COALESCE(r.approved_by,0)<>u.id
 AND (r.status='approved'
  OR (r.status='accounts_review' AND ` + userHasGrantSQL + `'accounts_review' AND rp.action='approve'))
  OR (r.status='processing' AND r.processing_by=u.id))`

// userHasGrantSQL starts a test that user u holds a grant; the caller closes
// it with "<resource>' AND rp.action='<action>')".
const userHasGrantSQL = `EXISTS(SELECT 1 FROM user_roles ur JOIN role_permissions rp ON rp.role_id=ur.role_id
  WHERE ur.user_id=u.id AND rp.resource=`

// canSeeRequestSQL is CanViewRequest in SQL for user u and request r:
// request:view, and a request scope, over every role u holds, that reaches r
// (RequestInScope).
const canSeeRequestSQL = `EXISTS(SELECT 1 FROM user_roles ur JOIN role_permissions rp ON rp.role_id=ur.role_id
  WHERE ur.user_id=u.id AND rp.resource='request' AND rp.action='view')
 AND EXISTS(SELECT 1 FROM user_roles ur JOIN role_data_scope ds ON ds.role_id=ur.role_id
  WHERE ur.user_id=u.id AND ds.resource='request' AND (ds.scope='` + ScopeAll + `'
   OR (ds.scope='` + ScopeAssigned + `' AND (r.manager_id=u.id OR r.requester_id=u.id))
   OR (ds.scope='` + ScopeOwn + `' AND r.requester_id=u.id)))`

// approverCanActSQL is true while request r's approver may approve it, or
// record its verbal approval. A verbal approval counts only from such an
// approver (verbalPayableSQL); its negation is strandedApproverSQL.
const approverCanActSQL = `EXISTS(SELECT 1 FROM users u WHERE u.id=r.manager_id AND ` + canApproveSQL + `)`

// strandedApproverSQL is true for a request r waiting on its approver (a
// decision while pending, a cancellation to decide, a partial payment to
// review, or a verbal approval still to record) when that approver can no
// longer act on it.
const strandedApproverSQL = `(r.status IN ('pending','cancellation_requested','partial_review') OR (` + rApprovalToRecordSQL + `))
 AND NOT ` + approverCanActSQL

// rApprovalToRecordSQL is approvalToRecordSQLFor("r") as a constant.
const rApprovalToRecordSQL = `r.paid_on_verbal=1 AND r.approval_recorded_at IS NULL AND r.verbal_disputed_at IS NULL AND r.status<>'cancelled'`

// holderInactiveSQL is true when the accountant named as r's holder
// (processing_by) is deactivated, whatever r's status. A cancellation asked
// from processing keeps processing_by, so a decline returns the request to
// this holder (Request.HolderAccountInactive, the decline sheet's wording).
const holderInactiveSQL = `EXISTS(SELECT 1 FROM users shu WHERE shu.id=r.processing_by AND shu.active=0)`

// strandedHolderSQL is true for a request r held to pay, on hold or not, by
// an accountant who can no longer pay it (inactive, or without the grant or
// scope).
const strandedHolderSQL = `r.status='processing' AND r.processing_by IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM users u WHERE u.id=r.processing_by AND ` + canPaySQL + `)`

// strandedRequesterSQL is true for a request r waiting on a requester who
// can no longer act: returned for correction, or on hold for an answer not
// yet given.
const strandedRequesterSQL = `((r.status='returned' AND NOT EXISTS(SELECT 1 FROM users u WHERE u.id=r.requester_id AND ` + canCorrectSQL + `))
 OR (r.on_hold=1 AND r.status IN ('approved','accounts_review','processing') AND NOT ` + holdAnsweredSQL + `
  AND NOT EXISTS(SELECT 1 FROM users u WHERE u.id=r.requester_id AND ` + canAnswerSQL + `)))`

// verbalGiverCannotActSQL is true while r's verbal approval waits to be
// recorded and the person who gave it can no longer approve (inactive, or
// without the grant or scope): its approval may then be reassigned to
// another approver, who records it (VerbalReassignRefusal).
const verbalGiverCannotActSQL = `(` + rApprovalToRecordSQL + `)
 AND NOT EXISTS(SELECT 1 FROM users u WHERE u.id=COALESCE(r.verbal_approver_id, r.manager_id) AND ` + canApproveSQL + `)`

// strandedSQL is any of the three kinds.
const strandedSQL = `((` + strandedApproverSQL + `) OR (` + strandedHolderSQL + `) OR (` + strandedRequesterSQL + `))`

// Stranded reports whether r waits on someone who can no longer act on it
// (strandedSQL): its approver, its holder or its requester.
func (r Request) Stranded() bool {
	return r.ApproverCannotAct || r.HolderCannotAct || r.RequesterCannotAct
}
