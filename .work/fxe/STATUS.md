# FX-E: every status set knows `accounts_review`

Branch `feat/cr-0305-fxe` (from `feat/cr-0305-accounts-manager`).
Rule applied: `accounts_review` is approved, unpaid, still open, like `approved`,
except where a set means "an accountant may act on it now" (the Accounts pool)
or "waits on the approver".

Shared helpers (no repeated literals):
- `store.openStatuses` (request_list.go): Open tab bucket, vendor open count (via the bucket), `headOpenStatuses` (now built from it).
- `store.AwaitingPaymentStatuses` + `Request.AwaitingPayment()` (models.go): `approved` + `accounts_review`.

## Sites and decisions

| # | Site | Decision | Done |
|---|------|----------|------|
| 1 | store/request_list.go:16 `requestBuckets["open"]` (/requests Open tab, dashboard "In progress", CSV export) | include | fixed |
| 2 | store/vendors.go:182 vendor "Open requests" count (uses bucket) | include | fixed via #1 |
| 3 | store/catalog.go:180 `headOpenStatuses` (deactivate-head warning) | include | fixed (built from openStatuses) |
| 4 | store/catalog.go:184 `approverOpenStatuses` + request_transitions.go `reassignableStatuses` (deactivate-user warning, reassign) | exclude: does not wait on the approver (same as approved) | guard test |
| 5 | store/request_list.go:63 needs-me bucket | exclude: waits on the Accounts Manager, who has the Accounts review badge | no change |
| 6 | app/requests.go:1270 approvals "Decided" tab | include (manager's decided list) | fixed |
| 7 | app/requests.go:739 `reqStatusExplain` (edit/cancel refusals) | include: "approved and locked" | fixed |
| 8 | app/requests.go:1192 requester cancel form | already included; now uses `AwaitingPayment()` | refactor |
| 9 | app/requests.go:727 requester edit lock (pending/returned only) | already locked | test |
| 10 | store WithdrawRequest (canTransition) | already refused; `statusPhrase` now reads "a request in Accounts review" (was "a accounts review request") | fixed |
| 11 | request_detail.html:157 requester "Approved requests are locked" banner | include | fixed |
| 12 | request_detail.html:334 requester "Request cancellation" | already included; now `AwaitingPayment` | refactor |
| 13 | request_detail.html:345 approver "Cancel with reason"; :681/:737 cancellation screen action + outright sheet | include (store already allowed accounts_review -> cancelled; UI hid it) | fixed |
| 14 | request_detail.html:364/370/422 hold, Record payment | exclude: Accounts acts only after the Accounts Manager assigns | no change |
| 15 | app/view_helpers.go:151 `statusPill` "Paid · approval to be recorded" | include (installment on a verbal-paid request returns to accounts_review) | fixed |
| 16 | app/view_helpers.go:53 `waitingOn`, :98/:118 pill class/label | already handled | no change |
| 17 | payments.html:136-137 installment receipt | include (installment with switch on lands in accounts_review; read "completed") | fixed |
| 18 | recoverables.html:245 no-payment copy | include: "Approved but not yet paid." | fixed |
| 19 | store/accounts_queue.go:698-746 queue counts/tabs, dashboard.go:110 + nav.go:195 "Approved, unclaimed" | exclude: the Accounts pool; accounts_review is not claimable | no change |
| 20 | app/linking.go:97-108 `conflictCause` | exclude: falls to "not-approved" + status pill, correct | no change |
| 21 | app/deductions.go:141 pending deductions on request page | exclude (deliberate: Accounts review screen shows the draft) | no change |
| 22 | store/reminders.go pending/stale reminders | exclude: approver reminder is for pending; stale is for processing; verbal clause already status-agnostic | no change |
| 23 | store/request_transitions.go legalTransitions, :630 RequestCancellation SQL, ContinuePartial, DecideCancellation | already handled | no change |
| 24 | statutory_reports.go `statutoryUnlisted`, recoverables.go `recoverableBaseWhere`, request_list.go:256 / request_validation.go:481 / statutory_request.go:181 duplicate checks | NOT IN terminal statuses: already include it | no change |
| 25 | Budget/variance "commitments" | none exist: grid.go and reports use actual payments only (spec §3) | n/a |
| 26 | web/static/*.js | no status sets | n/a |
| 27 | accounts_queue.html:83/98 "remaining approved" | rows never in accounts_review | no change |

## Tests (internal/store/cr0305_fxe_test.go, internal/app/cr0305_fxe_test.go)

Each has an `approved` (or switch-off) positive control run first.

### Red (before the fix)
```
store: TestFxeEveryStatusIsOpenOrClosed   status "accounts_review": open=false closed=false, want exactly one
store: TestFxeOpenBucketIncludesAccountsReview   open count = 1, want 2 (approved + accounts_review)
store: TestFxeVendorOpenRequestsCountsAccountsReview   OpenRequests = 1, want 2
store: TestFxeHeadDeactivationListsAccountsReview   OpenRequestsForHead = [2], want [1 2]
store: TestFxeApproverDeactivationSkipsAccountsReview   PASS (guard: keep excluded)
store: TestFxeWithdrawRefusalNamesAccountsReview   "a accounts review request cannot be withdrawn"
app: TestFxeApprovalsDecidedListsAccountsReview   decided tab missing "PR-2026-000141"
app: TestFxeRequestsOpenTabListsAccountsReview   open tab missing "PR-2026-000141"
app: TestFxeRequesterSeesAccountsReviewLocked   requester detail missing "Approved requests are locked"
app: TestFxeApproverCancelsAccountsReviewOutright   approver detail missing Cancel with reason link
app: TestFxePaidWaitPillInAccountsReview   statusPill = {review Accounts review}, want paidwait
app: TestFxeStatusExplainAccountsReview   reqStatusExplain(accounts_review) = "It is accounts review."
app: TestFxeRecoverableCopyForAccountsReview   missing "Approved but not yet paid."
app: TestFxeInstallmentReceiptWithAccountsReview   receipt (switch on=true) missing "still payable for the remaining balance"
```
Controls (approved / switch off) passed in every test before the fix.

### Green
All 14 TestFxe* pass. `make vet test`: ok app, auth, config, money, notify, store, migrate.
