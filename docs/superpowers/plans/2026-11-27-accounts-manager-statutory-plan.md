# Accounts Manager review, deductions and statutory payments: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** add an Accounts review stage in which an Accounts Manager records deductions and assigns each approved request to a colleague. Requests settle at the full (gross) amount. Add a Statutory payment request type that can be split across projects, and a monthly comparison of TDS/TCS deducted against TDS/TCS paid.

**Architecture:**
- A new status `accounts_review` sits between manager approval and the Accounts reservation. A setting switches it on or off.
- Assigning a request is a reservation made on someone else's behalf.
- `payments.amount` stays the gross amount, and `payments.deductions_total` holds the deductions. Every existing sum therefore stays correct.
- Statutory requests reuse the request pipeline, with optional split lines.

**Tech stack:** Go, html/template + htmx, SQLite (migration v22), Playwright.

**Spec:** `docs/superpowers/specs/2026-11-27-accounts-manager-statutory-design.md`. Read it first. Ids D1–D9 and C1–C16 refer to it.

**Mock-up (wording and layout):** `mockups/change-requests/cr-03-05-accounts-manager.html`. Copy its labels, messages and history lines exactly. Use production classes from `web/static/fervid-ds.css`. Put any new CSS at the end of that file under a `/* CR-03/05 */` comment.

**Branch:** `feat/cr-0305-accounts-manager`, cut from `main`. Every wave-1 task branches from T0's commit into its own worktree. The director merges each with `--no-ff`. Merge to `main` at the end. Push and deploy only on the user's go-ahead.

## Global constraints

- Money is integer paise (`int64`). Display uses the existing `money` helpers (₹1,00,000.00).
- Every state change happens in one `beginWriteTx` transaction:
  - Re-read the row with `requestInTx`.
  - Use a guarded `UPDATE … WHERE id=? AND status=?` and check it with `affectedOne`.
  - Read permissions and eligibility inside the transaction.
  - Write one `recordAuditTx` row whose summary starts with the actor's name.
- Handlers resolve the permission and pass `authorized bool` to the store, following CR-01 (`PayOnVerbalApproval`). The store refuses with `ErrForbidden` when it is false.
- Migration v22 is additive only: `addColumnIfMissing`, `CREATE TABLE IF NOT EXISTS`, `INSERT … ON CONFLICT DO NOTHING`. Never reseed roles (`migrations.go:600-603`).
- **Setting `accounts_review_enabled`:** values `"1"` / `"0"`, default `"0"` (C15). While it is `"0"`, every existing test and flow behaves exactly as today.
- Deduction kinds are `tds`, `tcs`, `gst`, `other`.
- **Statutory categories (seeded):**

  | code | period_kind | budget_scope | default authority |
  |---|---|---|---|
  | tds | month | outside | Income Tax Department (TDS) |
  | tcs | month | outside | Income Tax Department (TCS) |
  | gst | month | outside | GST — Government of India |
  | epf | month | split | EPFO |
  | esi | month | split | ESIC |
  | pt | month | split | Professional Tax — State Government |
  | income_tax | quarter_or_fy | outside | Income Tax Department |

- Period formats: `2026-10` (month), `FY2026-27-Q3` (quarter), `FY2026-27` (financial year).
- Every new screen works at 390 px with no sideways scroll.
- TDD everywhere: write the failing test, watch it fail for the right reason, implement, then see it pass. Each task ends with `make vet test` green and one commit.
- Work only in your own worktree and branch. Do not push. Do not touch `deploy.sh`.

## Review focus

1. **No double counting.** A ₹1,00,000 request with ₹2,000 TDS shows exactly ₹1,00,000 in the grid, in the request's paid total and in the vendor's "paid this year". A later TDS statutory payment adds ₹0 to any head. → tests in W1-B and W1-C2.
2. **The switch turned off mid-flight.** A request already in `accounts_review` when an admin turns the setting off must still be reviewable and assignable, not stranded. → W1-A test `TestReviewRowsStillActionableWhenSwitchOff`.
3. **Partial payment, then continue.** Deductions travel only on the first payment. The second payment carries none, and settlement still reaches the gross amount. → W1-B test `TestDeductionsOnlyOnFirstPayment`.
4. **A void.** Voiding a payment with deductions drops both the gross and the deductions from the grid and the comparison, and the request returns to its pre-payment state as today. → W1-B test `TestVoidDropsDeductions`.
5. **A stale review form.** Two Accounts Managers, or a request edited while the review sheet is open: the loser gets "Already decided by X", or the revision error. Nothing is half-written. → W1-A concurrency test.

---

## How the work is split

```
T0 foundation (one agent)                                   ── lands first
  │
  ├─ W1-A  Review & assign: store, handlers, review list, detail panel, "Assigned to me", verbal path, nav
  ├─ W1-B  Deductions on payments: payment entry, settlement, void, detail block, payment register
  ├─ W1-C1 Statutory request type: picker card, form (new and edit), validation, splits, no-head path, duplicates
  ├─ W1-C2 Split payments and grid: payment_splits written on payment, grid charges the split heads
  ├─ W1-D  Reports → Statutory: register, TDS/TCS comparison, drill-down, CSV
  └─ W1-E  Admin: Configuration switch and category master, roles matrix labels, deactivation warning,
           no-AM dashboard warning, notification recipients and stale copy
  │      (all six run in parallel, one worktree each, branched from T0)
merge W1 into the feature branch in order E, D, B, C1, C2, A (director resolves conflicts) → make vet test
  │
  ├─ W2-1 Playwright: the whole flow, phone, and audit-suite count updates
  ├─ W2-2 Store and database adversarial tests (migration on a v21 copy, races, refusals)
  ├─ W2-3 App logic and security review of the whole diff (read-only)
  └─ W2-4 UI review against the mock-up at 1280 and 390 (read-only, screenshots)
  │
fixes (fresh agent) → full verification → narrated demo video → merge to main
```

**Conflict rules for wave 1:**
- Each task puts its new code in its own files:
  - store code in `internal/store/<area>.go`
  - handlers in `internal/app/<area>.go`
  - templates in `internal/app/templates/<area>.html`, as `{{define}}` blocks (the templates are embedded by glob)
- Areas: `accounts_review` (A), `deductions` (B), `statutory_request` (C1), `statutory_splits` (C2), `statutory_reports` (D), `statutory_admin` (E).
- Shared files get one-line hooks only:
  - `routes.go`: one block per task
  - `nav.go`
  - `request_detail.html`: `{{template}}` includes
  - `accounts_queue.html`, `payment_entry.html`, `request_form.html`, `view_helpers.go`
  - `requests.go` (app), `request_validation.go` (store), `grid.go`
- T0 owns every schema, model-field, permission, event and status-vocabulary change, so no wave-1 task edits `migrations.go`, `models.go`, `permissions.go` or `notify/events.go`. If a wave-1 task finds it needs one, it reports this instead of making the edit.

---

### Task T0: Foundation (schema, vocabulary, models)

**Files:**
- Modify:
  - `internal/store/migrations.go` (v22 `accounts_manager_statutory`, plus the comment list at the top)
  - `internal/store/migrations_notifications.go`
  - `internal/store/permissions.go`
  - `internal/app/permmap.go` (labels only)
  - `internal/notify/events.go`
  - `internal/store/models.go`
  - `internal/store/requests.go` (`requestSelect`, `scanRequest`)
  - `internal/store/payments.go` (scan `deductions_total`)
  - `internal/store/request_transitions.go` (`requestStatuses`, `legalTransitions` only)
  - `internal/app/view_helpers.go` (status label and pill for `accounts_review`)
- Create: `internal/store/accounts_manager_types.go` (types and small pure helpers)
- Test:
  - `internal/store/migrations_v22_test.go`
  - `internal/store/accounts_manager_types_test.go`
  - extend `internal/notify` tests and `internal/app/permmap_test.go`

**Interfaces:**
- Produces (store):
  ```go
  type Deduction struct{ Kind, Section, Rate, Note string; Amount int64 }
  func ValidateDeductions(gross int64, ds []Deduction) error // ErrValidation: unknown kind, Amount<=0, sum>=gross ("The deductions leave nothing to transfer.")
  func DeductionsTotal(ds []Deduction) int64
  type Split struct{ ProjectID, HeadID, Amount int64; ProjectName, HeadName string }
  type StatutoryCategory struct{ ID int64; Code, Name, PeriodKind, BudgetScope, DefaultAuthority string; Active bool; SortOrder int }
  func (c StatutoryCategory) CountsInBudget() bool // BudgetScope=="split"
  func ValidPeriod(kind, period string) bool        // month: YYYY-MM; quarter_or_fy: FYyyyy-yy or FYyyyy-yy-Q[1-4], yy == yyyy+1 mod 100
  const SettingAccountsReview = "accounts_review_enabled"
  func (s *Store) AccountsReviewEnabled(ctx context.Context) (bool, error)
  func (s *Store) RequestDeductions(ctx context.Context, requestID int64) ([]Deduction, error)
  func (s *Store) PaymentDeductions(ctx context.Context, paymentID int64) ([]Deduction, error)
  func (s *Store) RequestSplits(ctx context.Context, requestID int64) ([]Split, error)
  func (s *Store) ListStatutoryCategories(ctx context.Context, activeOnly bool) ([]StatutoryCategory, error)
  func (s *Store) StatutoryCategoryByCode(ctx context.Context, code string) (StatutoryCategory, error)
  ```
- New fields on `Request`: `AccountsReviewedBy *int64`, `AccountsReviewedByName string`, `AccountsReviewedAt string`, `AssignedBy *int64`, `AssignedByName string`, `AssignNote string`, `StatutoryCategory string`, `StatutoryPeriod string`, `ChallanRef string`, `PenaltyAmount int64`.
- New fields on `Payment`: `DeductionsTotal int64` and the method `BankAmount() int64` (Amount − DeductionsTotal).
- New fields on `RequestInput`: `StatutoryCategory`, `StatutoryPeriod`, `ChallanRef string`, `PenaltyAmount int64`, `Splits []Split`.
- Status `accounts_review`. `legalTransitions`:
  - `pending→accounts_review`
  - `accounts_review→{pending, cancellation_requested, cancelled}`
  - `cancellation_requested→accounts_review`
- Display labels: "Accounts review"; "With Accounts — assigned to X by Y" when `AssignedBy` is set.
- Permissions:
  - `accounts_review: {approve, return}`
  - `reservation` gains `assign`
  - `request` gains `create_statutory`
  - new resource `statutory_category: {view, edit}`
  - Add the new resources to `resourceOrder`.
- Events, appended to `AllEvents`:
  - `EventAccountsReviewNeeded = "accounts_review_needed"`
  - `EventRequestAssigned = "request_assigned"`
  - `EventRequestSentBack = "request_sent_back"`

**v22 contents:**
- **Columns on `payment_requests`:** `accounts_reviewed_by INTEGER`, `accounts_reviewed_at TEXT`, `assigned_by INTEGER`, `assign_note TEXT NOT NULL DEFAULT ''`, `statutory_category TEXT NOT NULL DEFAULT ''`, `statutory_period TEXT NOT NULL DEFAULT ''`, `challan_ref TEXT NOT NULL DEFAULT ''`, `penalty_amount INTEGER NOT NULL DEFAULT 0`, `pre_cancel_status TEXT NOT NULL DEFAULT ''`.
- **Column on `payments`:** `deductions_total INTEGER NOT NULL DEFAULT 0`.
- **Tables:**
  - `request_deductions(id, request_id FK, kind, section, rate, amount, note, sort_order)`
  - `payment_deductions(id, payment_id FK, kind, section, rate, amount, note)`
  - `request_splits(id, request_id FK, project_id FK, head_id FK, amount, sort_order)`
  - `payment_splits(id, payment_id FK, head_id FK, amount)`
  - `statutory_categories` as in the spec, seeded from the table above.
- **Index:** `payment_requests(type, statutory_category, statutory_period)`.
- **Setting:** `accounts_review_enabled='0'` (insert if missing).
- **Grants:** every new action to Administrator. Role "Accounts Manager" (non-system, editable) is created with:
  - every grant the system Accounts role holds at migration time (copied by `INSERT … SELECT`)
  - plus `accounts_review:approve`, `accounts_review:return`, `reservation:assign`, `reservation:reassign`, `reservation:release`, `request:create_statutory`, `statutory_category:view`
- **Notification rules** for the three events:
  - `accounts_review_needed` → holders of `accounts_review:approve`
  - `request_assigned` → the assignee
  - `request_sent_back` → the approver and the requester

  The recipient kinds must already exist in the rules vocabulary. If one does not, T0 adds it.

- [ ] **Step 1: Failing tests.**
  - `TestMigrationV22AddsColumnsTablesAndSeed`: the columns have their defaults, there are 7 categories with the codes and scopes in the table above, and the setting is `"0"`.
  - `TestMigrationV22IsIdempotent`: run twice, same row counts.
  - `TestMigrationV22LeavesV21RowsUntouched`: seed approved and processing rows at v21, migrate, compare every column.
  - `TestAccountsManagerRoleHasAccountsGrantsPlusReview`.
  - `TestAdministratorHoldsEveryNewAction`.
  - `TestValidateDeductions`, a table test:
    - an unknown kind is refused
    - a zero amount is refused
    - a sum equal to gross is refused with the exact message
    - an empty list is ok
  - `TestValidPeriod`, a table test: `2026-10` ok, `2026-13` no, `FY2026-27-Q3` ok, `FY2026-28` no, `FY2026-27` ok.
  - `TestScanRequestRoundTripsNewFields`.
  - `TestPaymentBankAmount`.
  - Extend the `AllEvents` and permmap coverage tests.
- [ ] **Step 2:** Run `go test ./internal/... -run 'V22|Deduction|ValidPeriod|RoundTrip|BankAmount|Permmap|AllEvents'`. Expected: FAIL (undefined or missing).
- [ ] **Step 3:** Implement the migration, types, scans, vocabulary and labels.
- [ ] **Step 4:** Run `make vet test`. Expected: all green. Existing behaviour is unchanged because the setting is off.
- [ ] **Step 5:** Commit: "feat(cr-0305): v22 schema, vocabulary and types for accounts review and statutory payments".

### Task W1-A: Review and assign

**Files:**
- Create:
  - `internal/store/accounts_review.go`
  - `internal/app/accounts_review.go`
  - `internal/app/templates/accounts_review.html`
- Modify:
  - `store/request_transitions.go`: `ApproveRequest` sets `accounts_review` when the setting is on. `RequestCancellation` also accepts `accounts_review`, and stores the current status in `pre_cancel_status`. `DecideCancellation` decline restores `pre_cancel_status` (`approved` or `accounts_review`; empty means `approved`). `ContinuePartial` returns to `accounts_review` when the setting is on.
  - `store/accounts_queue.go`: `ReleaseRequest` returns to `accounts_review` for a request with `assigned_by` set. Clear `assigned_by` and `processing_by`. Keep the deductions.
  - `store/verbal_pay.go` and `app/verbal_pay.go`: the route also needs `accounts_review:approve` when the setting is on (C11). Pay-on-verbal takes an optional assignee and deductions through the same `AccountsDecision`.
  - `app/routes.go`, `app/nav.go` (an "Accounts review" item with a count for `accounts_review:approve` holders), `store/badges.go`.
  - `templates/request_detail.html` (include `accounts_review_panel`).
  - `templates/accounts_queue.html` (tab label "Assigned to me"; net to transfer; assigned by; note).
- Test: `internal/store/accounts_review_test.go`, `internal/app/accounts_review_test.go`.

**Interfaces:**
- Consumes (T0): `Deduction`, `ValidateDeductions`, `AccountsReviewEnabled`, the Request fields, the events.
- Produces:
  ```go
  type AccountsDecision struct{ AssigneeID int64; Deductions []Deduction; Note, Revision string }
  func (s *Store) AccountsApprove(ctx context.Context, actor User, id int64, d AccountsDecision, authorized bool) error
  func (s *Store) AccountsSendBack(ctx context.Context, actor User, id int64, comment, revision string, authorized bool) error
  type AssigneeLoad struct{ User User; Open, Stale int }
  func (s *Store) AssigneeCandidates(ctx context.Context) ([]AssigneeLoad, error) // active, payment:process, sorted by Open then name
  func (s *Store) AccountsReviewQueue(ctx context.Context, q string) ([]Request, error) // urgent+verbal first, then oldest approved_at
  ```
- Routes:
  - `GET /accounts-review` (`accounts_review:approve`)
  - `GET /requests/{id}/accounts-review` (the panel)
  - `POST /requests/{id}/accounts-approve` (`accounts_review:approve`)
  - `POST /requests/{id}/accounts-send-back` (`accounts_review:return`)
  - `GET /requests/{id}/deductions/row` (htmx: one empty deduction row)

**Rules for `AccountsApprove`:**
- Status must be `accounts_review`. The actor may not be the requester or the approver: `ErrForbidden` "You raised or approved this request, so another Accounts Manager must review it."
- The assignee must be active and hold `payment:process`, checked inside the transaction. The assignee may be the actor.
- Validate the deductions with `ValidateDeductions(approved_amount, ds)`.
- Replace `request_deductions` for the request.
- Set `status='processing'`, `processing_by=assignee`, `processing_at=now`, `assigned_by=actor`, `assign_note`, `accounts_reviewed_by`, `accounts_reviewed_at`.
- Audit action `accounts_approve`, summary "<Actor> approved it for payment[ with TDS ₹2,000.00 (194C)…] and assigned it to <Assignee>" (exact wording from the mock-up). Fire `EventRequestAssigned`.

**Rules for `AccountsSendBack`:**
- A comment of at least 10 characters is required.
- `accounts_review→pending` with the same `manager_id`. Clear `approved_amount`, `approved_by` and `approved_at`. Keep the deductions as a draft.
- Audit `accounts_return`, summary "<Actor> sent the request back to <Approver>: <comment>". Fire `EventRequestSentBack`.

**Other rules:**
- **`ApproveRequest` with the setting on:** fire `EventAccountsReviewNeeded` in place of the Accounts-group part of `request_approved`. The requester is still told it was approved.
- **Pre-filled TDS:** when the request has a vendor with `tds_rate` set, the panel pre-fills one TDS line: section = the vendor's section, amount = round(gross × rate / 100). It is labelled "Suggested from the vendor master".

- [ ] **Step 1: Failing store tests.**
  - `TestApproveGoesToAccountsReviewWhenEnabled` / `…StaysApprovedWhenDisabled`.
  - `TestAccountsApproveAssignsWithDeductions`: status `processing`, `processing_by`, `assigned_by`, 1 deduction stored, and an audit summary containing "assigned it to".
  - `TestAccountsApproveRefusals`, a table test: wrong status; actor is the requester; actor is the approver; inactive assignee; assignee without `payment:process`; deductions ≥ gross; `authorized=false`.
  - `TestAccountsApproveRace`: two goroutines, exactly one succeeds, the other gets `ErrConflict` / "Already decided". Follow `payment_concurrency_test.go`.
  - `TestAccountsSendBackReturnsToApprover`: comment required.
  - `TestReleaseOfAssignedReturnsToReview`.
  - `TestContinuePartialReturnsToReviewWhenEnabled`.
  - `TestCancellationDeclineReturnsToReview`.
  - `TestReviewRowsStillActionableWhenSwitchOff`.
  - `TestVerbalPayNeedsAccountsReviewWhenEnabled`.
  - `TestAccountsReviewQueueOrder`: verbal urgent, then urgent, then oldest.
  - `TestAssigneeCandidatesLoad`.
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Implement the store.
- [ ] **Step 4: Failing app tests.**
  - The route permission matrix for the 5 routes.
  - The review list renders, with the requester block, and the nav count.
  - The panel shows the TDS line pre-filled from the vendor.
  - Posting a bad deduction re-renders it inline with the message.
  - A successful post redirects with a flash.
  - The "Assigned to me" tab shows the net amount and the Accounts Manager's note.
- [ ] **Step 5:** Implement the handlers and templates to the mock-up (screens A, B, C).
- [ ] **Step 6:** Run `make vet test`. Expected: green.
- [ ] **Step 7:** Commit: "feat(cr-0305): accounts review — approve with deductions and assign".

### Task W1-B: Deductions on payments

**Files:**
- Create:
  - `internal/store/deductions.go`
  - `internal/app/deductions.go`
  - `internal/app/templates/deductions.html`
- Modify:
  - `store/accounts_queue.go` (`RecordPaymentForRequest`)
  - `store/payments.go` (`VoidPayment`, `ListPayments` scan)
  - `templates/payment_entry.html`
  - `templates/request_detail.html` (include `request_deductions_block`)
  - `templates/payments.html` (bank amount and deductions columns)
  - the payment page's wording at line 206 ("Deductions such as TDS…" becomes the mock-up's wording)
- Test: `internal/store/deductions_test.go`, `internal/app/deductions_test.go`.

**Interfaces:**
- Consumes (T0): `RequestDeductions`, `PaymentDeductions`, `DeductionsTotal`, `Payment.BankAmount`.
- Produces: `func (s *Store) copyDeductionsToPaymentTx(ctx context.Context, tx *sql.Tx, requestID, paymentID int64) (int64, error)`, plus the template blocks `request_deductions_block` and `payment_deductions_summary`.

**Rules:**
- **Bank amount entry:** on payment entry for a request, the person enters the **bank amount**.
- **First payment** (no earlier non-voided payment on the request): copy the request's deductions into `payment_deductions`, set `deductions_total`, and store `amount = bank amount + deductions_total`.
- **Later payments:** no deductions; `amount` = bank amount.
- **Settlement:** compares the summed `amount` against `approved_amount`, as today, so ₹98,000 bank plus ₹2,000 TDS settles in full with no short-payment reason asked for.
- **Locking:** after any payment exists, the deductions are locked (C14). `AccountsApprove` must refuse to change them (store check, `ErrValidation` "Deductions are fixed once a payment is recorded.").

  > **Rule for W1-A, put here so that W1-A's merge includes it:** this check is implemented in W1-B's store file as `func deductionsLockedTx(ctx context.Context, tx *sql.Tx, requestID int64) (bool, error)`. W1-A calls it. Until the merge, W1-A has a stub with the same signature in its own file. The director deletes the stub at merge time.
- **Void:** voiding drops the payment's deductions, because they are part of `amount`. Nothing else changes.

- [ ] **Step 1: Failing tests.**
  - `TestPaymentWithDeductionsSettlesAtGross`: approved ₹1,00,000, TDS ₹2,000, bank ₹98,000. Expect status `completed`; `payments.amount` 10000000; `deductions_total` 200000; the grid head shows 10000000; the vendor paid this year is 10000000.
  - `TestDeductionsOnlyOnFirstPayment`.
  - `TestVoidDropsDeductions`.
  - `TestDeductionsLockedAfterPayment`.
  - App:
    - the payment entry shows gross, each deduction read-only, and the net to transfer pre-filled as the bank amount
    - the request detail shows the deductions block
    - the payments register shows bank and deductions
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Implement (mock-up screens D and E).
- [ ] **Step 4:** Run `make vet test`. Expected: green.
- [ ] **Step 5:** Commit: "feat(cr-0305): deductions on payments — settle at gross, bank amount shown".

### Task W1-C1: Statutory payment request type

**Files:**
- Create:
  - `internal/store/statutory_request.go`
  - `internal/app/statutory_request.go`
  - `internal/app/templates/statutory_request.html`
- Modify:
  - `store/request_validation.go`: add `statutory` to `requestTypes`. Add a `case "statutory"` that calls `validateStatutoryTx`. Add scrub rules so other types clear the 5 new fields.
  - `store/requests.go` (create and update write the new columns and replace `request_splits`)
  - `app/requests.go` (picker option gated by `request:create_statutory`; form parsing; the `?type=statutory` 403 for others)
  - `app/request_validation.go` (inline messages)
  - `templates/request_form.html` (include the statutory fieldsets on new and edit)
  - `templates/requests_list.html` (card meta "Statutory · TDS · Oct 2026")
  - `app/routes.go` (`GET /requests/new/statutory-fields`, htmx on category change)
- Test: `internal/store/statutory_request_test.go`, `internal/app/statutory_request_test.go`.

**Interfaces:**
- Consumes (T0): `StatutoryCategory`, `ValidPeriod`, `Split`, `RequestSplits`.
- Produces: `func validateStatutoryTx(ctx context.Context, tx *sql.Tx, in *RequestInput) error`, Statutory requests always have treatment `budget` (add `statutory` to `budgetOnlyTypes`). For a category outside the budget, `project_id` and `head_id` are NULL. The store's "a budget request needs a project and head" rule gets one narrowly scoped exception for `type='statutory'` with an outside-the-budget category, and a test pins it.

**Rules:**
- The category must be active.
- The period must match `ValidPeriod(category.PeriodKind)`.
- `vendor_payee` (the authority) is required and pre-filled from `DefaultAuthority`.
- `needed_by` (due date) is required.
- 0 ≤ penalty ≤ amount.
- The challan reference is optional.
- **Categories that count in the budget:** at least one split. Each head belongs to its project and is active. The splits sum to the amount ("The project amounts add up to ₹X; the request is for ₹Y."). Store `project_id`/`head_id` of the first split on the request row for list display. The splits are the source of truth.
- **Categories outside the budget:** no splits allowed, and `project_id` and `head_id` are NULL.
- **Approver:** any active user holding `approval:approve`. For a request without a head, the approver check uses the global grant, not a head's scope (C13).
- **Duplicates:** the same category and period (and, for split categories, the same set of projects) raised again shows the existing duplicate warning, which needs an override reason of at least 10 characters.
- **Visibility:** the picker card and the `?type=statutory` form are only for `request:create_statutory` holders.

- [ ] **Step 1: Failing tests.**
  - `TestValidateStatutory`, a table test:
    - TDS with no project → ok, with NULL head
    - TDS with posted splits → refused
    - EPF with no splits → refused
    - EPF splits summing short → the exact message
    - a split head not in its project → refused
    - bad period → refused
    - penalty > amount → refused
    - retired category → refused
    - blank authority → refused
  - `TestScrubClearsStatutoryFieldsOnOtherTypes`.
  - `TestStatutoryDuplicateWarning`.
  - `TestStatutoryApproverWithoutHead`.
  - App:
    - the picker shows 8 cards to the Accounts Manager and 7 to a requester
    - `GET /requests/new?type=statutory` is 403 for a requester
    - changing the category swaps the fields (TDS: no project section; EPF: split editor)
    - the edit screen round-trips the splits
    - the list card meta line
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Implement (mock-up screens F1, F2, I).
- [ ] **Step 4:** Run `make vet test`. Expected: green.
- [ ] **Step 5:** Commit: "feat(cr-0305): statutory payment request type with project splits".

### Task W1-C2: Split payments and the budget grid

**Files:**
- Create: `internal/store/statutory_splits.go`
- Modify:
  - `store/accounts_queue.go` (in `RecordPaymentForRequest`, after the insert, call `writePaymentSplitsTx`, one line)
  - `store/payments.go` (`validatePayment` allows `head_id` NULL for a statutory request outside the budget; `VoidPayment` needs no change because splits follow the payment's `voided_at`)
  - `store/grid.go` (spend = non-split payments by `py.head_id` + `payment_splits` by `ps.head_id`)
  - any other report that sums by head (search `head_id` in `store/` and `app/reports.go`)
- Test: `internal/store/statutory_splits_test.go`.

**Interfaces:**
- Consumes (T0): `RequestSplits`, `payment_splits`.
- Produces: `func writePaymentSplitsTx(ctx context.Context, tx *sql.Tx, requestID, paymentID, paymentAmount int64) error`. For a request with splits, it allocates `paymentAmount` across the splits in proportion. The rounding remainder goes to the last line, so the lines always sum exactly to the payment.

- [ ] **Step 1: Failing tests.**
  - `TestSplitEPFChargesEachHead`: ₹2,12,300 split ₹82,000 / ₹1,30,300. After payment, the grid shows each head with its share and the company total rises by ₹2,12,300.
  - `TestPartialSplitPaymentProRata`: the remainder goes to the last line.
  - `TestStatutoryTDSPaymentAddsNothingToGrid`.
  - `TestVoidSplitPaymentDropsAllShares`.
  - `TestRecoverablesStillExcluded` (regression).
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `make vet test`. Expected: green. Also run `go test ./internal/store -run Grid`.
- [ ] **Step 5:** Commit: "feat(cr-0305): split statutory payments charge each project head".

### Task W1-D: Reports → Statutory

**Files:**
- Create:
  - `internal/store/statutory_reports.go`
  - `internal/app/statutory_reports.go`
  - `internal/app/templates/statutory_reports.html`
- Modify:
  - `app/routes.go`
  - `templates/reports.html` (a link card "Statutory")
- Test: `internal/store/statutory_reports_test.go`, `internal/app/statutory_reports_test.go`.

**Interfaces:**
- Consumes (T0): the tables. Tests insert rows directly; they do not depend on W1-A/B/C.
- Produces:
  ```go
  type StatutoryRow struct{ RequestID int64; Number, Category, CategoryName, Period, Projects, Authority, DueOn, PaidOn, Reference string; Amount, Penalty int64; State string } // State: paid_on_time|paid_late|due|overdue
  func (s *Store) StatutoryRegister(ctx context.Context, from, to, category string, projectID int64) ([]StatutoryRow, error)
  type ComparisonRow struct{ Period, Kind string; Deducted, Paid, Difference int64 } // Paid excludes penalty
  func (s *Store) DeductionComparison(ctx context.Context, fromMonth, toMonth string) ([]ComparisonRow, error)
  type DeductionDetailRow struct{ PaymentID, RequestID int64; Number, Vendor, Project, Section, PaidOn string; Amount int64 }
  func (s *Store) DeductionDetail(ctx context.Context, period, kind string) ([]DeductionDetailRow, error)
  ```
- Routes:
  - `GET /reports/statutory` (`report:view`)
  - `GET /reports/statutory.csv`
  - `GET /reports/statutory/comparison.csv`
  - `GET /reports/statutory/deductions?period=&kind=` (htmx drill-down)

**Rules:**
- **Deducted:** `payment_deductions` of non-voided payments, grouped by `substr(paid_on,1,7)` and kind (`tds`, `tcs`).
- **Paid:** non-voided payments on completed or partial statutory requests whose category is tds or tcs, grouped by `statutory_period`, minus `penalty_amount`.
- **States:**
  - paid_on_time: paid_on ≤ due date
  - paid_late: paid after the due date
  - due: unpaid, due date ≥ today
  - overdue: unpaid, due date < today
- **Paid date** comes from the settling payment.
- **Reference:** the request's challan reference, otherwise the payment's reference number.

- [ ] **Step 1: Failing tests.**
  - `TestDeductionComparisonByPeriod`: October deductions of ₹1,42,300 against an October-period TDS payment of ₹1,40,100 paid on 06 Nov gives a difference of ₹2,200, and November shows nothing paid.
  - `TestComparisonExcludesPenalty`.
  - `TestComparisonIgnoresVoided`.
  - `TestStatutoryRegisterStates`: all four states.
  - `TestDeductionDetail`.
  - App:
    - the page renders both tables and the summary tiles
    - CSV headers: "Category,Period,Projects,Authority,Due,Paid,Reference,Amount,Interest & penalty,Status"
    - the comparison CSV headers: "Period,Kind,Deducted,Paid to government,Difference"
    - 390 px has no sideways scroll (checked in W2-1)
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Implement (mock-up screen G).
- [ ] **Step 4:** Run `make vet test`. Expected: green.
- [ ] **Step 5:** Commit: "feat(cr-0305): statutory register and TDS/TCS comparison report".

### Task W1-E: Admin, roles, notifications

**Files:**
- Create:
  - `internal/store/statutory_admin.go`
  - `internal/app/statutory_admin.go`
  - `internal/app/templates/statutory_admin.html`
- Modify:
  - `app/configuration.go` and its template (the "Accounts review before payment" switch with its explanatory text, and the categories section)
  - `app/permmap.go` (rows for the new actions in the Roles matrix, if T0 added labels only)
  - `app/deactivation.go` and `store/catalog.go` (list the assigned requests a user holds)
  - `app/dashboard.go` (admin warning: review items exist and no active user holds `accounts_review:approve`)
  - `internal/notify` recipient resolution for the three new events
  - `store/reminders.go` (the stale reminder for an assigned request also goes to `accounts_review:approve` holders)
- Test: `internal/store/statutory_admin_test.go`, `internal/app/statutory_admin_test.go`, plus the notify tests.

**Interfaces:**
- Consumes (T0): `SettingAccountsReview`, `StatutoryCategory`, the events.
- Produces:
  ```go
  func (s *Store) SetAccountsReviewEnabled(ctx context.Context, actor User, on bool) error // audit "turned Accounts review on/off"
  func (s *Store) UpsertStatutoryCategory(ctx context.Context, actor User, id int64, name, defaultAuthority string, active bool, sortOrder int) (int64, error) // code, period_kind and budget_scope are fixed
  func (s *Store) AssignedRequestsHeldBy(ctx context.Context, userID int64) ([]Request, error)
  ```
- Routes:
  - `POST /configuration/accounts-review` (admin)
  - `POST /configuration/statutory-categories/{id}` (`statutory_category:edit`)

**Rules:**
- **Turning the switch on is refused** when no active user other than admins holds `accounts_review:approve`. Message: "Give someone the Accounts Manager role first."

- [ ] **Step 1: Failing tests.**
  - `TestSwitchRefusedWithoutAccountsManager`.
  - `TestSwitchAudited`.
  - `TestUpsertStatutoryCategoryKeepsRulesFixed`.
  - `TestDeactivationListsAssignedRequests`.
  - `TestAdminWarnedWhenNoAccountsManager`.
  - `TestNotifyAccountsReviewNeededGoesToAMs`.
  - `TestNotifyRequestAssignedGoesToAssignee`.
  - `TestStaleAssignedReminderCopiesAMs`.
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Implement (mock-up screen H).
- [ ] **Step 4:** Run `make vet test`. Expected: green.
- [ ] **Step 5:** Commit: "feat(cr-0305): admin switch, statutory category master, notifications".

---

### Wave 2 (after the director has merged wave 1 and `make vet test` is green)

- **W2-1 · Playwright** (`tests/e2e/accounts-manager.spec.ts`, own database):
  - Admin assigns the Accounts Manager role and turns the switch on.
  - A manager approves a vendor request whose vendor has TDS 194C 2%.
  - The Accounts Manager sees the pre-filled ₹2,000 and assigns it to a colleague.
  - The colleague sees "Assigned to me" with net ₹98,000, pays it, and the request is Completed.
  - The variance grid shows ₹1,00,000.
  - The Accounts Manager raises a split EPF statutory payment; management approves; the Accounts Manager assigns; it is paid. Each head is charged its share.
  - A TDS statutory payment; the comparison shows the difference.
  - Send back. Release back to review.
  - Phone at 390 px on review, assigned and statutory screens.
  - Update the audit suites' pinned counts (permissions, events, route gates, matrix entries for the new routes). Run `make test-e2e` and `make test-audit`.
- **W2-2 · Store and database adversarial tests:**
  - migrate a v21 copy with production-shaped data (the CR-01 rehearsal method: `store.Open` on a copy, never the server)
  - races on approve, send back and release
  - switch toggled mid-flight
  - deductions locked
  - void after a split
  - IST/UTC boundaries on `paid_on` month grouping
- **W2-3 · App logic and security review** (read-only):
  - every new route's permission
  - checks done inside the transaction
  - no assignee spoofing through the form
  - CSV injection on authority and reference fields
  - htmx fragments do not leak to unauthorised users
- **W2-4 · UI review against the mock-up** at 1280 and 390 (read-only, screenshots).
- **Fixes:** one fresh agent per cluster of findings.
- **Then:** full verification (`make vet test`, `make test-e2e`, `make test-audit`), a browser walk-through, the narrated demo video `output/demo-videos/CR-0305-accounts-manager-demo.mp4` (see `tests/demo/README.md`), and the merge to `main`.
