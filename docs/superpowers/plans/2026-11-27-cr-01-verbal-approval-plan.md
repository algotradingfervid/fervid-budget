# CR-01 · Paid on verbal approval: implementation plan

**Spec:** `docs/superpowers/specs/2026-11-27-cr-01-verbal-approval-spec.md`. Read it first. Rule ids (B1–B6) refer to it.
**Design:** `mockups/change-requests/cr-01-urgent-early-payment.html` (rev 4). Copy its wording for the screens.
**Branch:** `feat/cr-01-verbal-approval`, cut from `main`. Merge to `main` at the end. Push and deploy only on the user's go-ahead.

## How the work is split

```
T0 foundation (one agent, on the branch)            ── must land first
   │
   ├─ W1-A  Mark as urgent        (B1, B2)   ─┐
   ├─ W1-B  Pay on verbal          (B3, B4)   ├─ parallel, one git worktree each, branched from T0
   ├─ W1-C  Record approval        (B5)       │
   └─ W1-D  Display / ledger / CSV (B6)       ─┘
   │
merge W1-A..D into the branch (director resolves conflicts) → make vet test
   │
   ├─ W2-1  Frontend e2e (Playwright) of the whole flow        ─┐ parallel
   ├─ W2-2  Database + store adversarial tests (migration,     │
   │        races, refusals, IST/UTC days)                     │
   └─ W2-3  App-logic and security review of the diff          ─┘
   │
fixes → full verification (make vet test, both Playwright suites, browser walk-through) → merge to main
```

**Conflict rules for wave 1.** Each wave-1 task works in its own new files where it can:
- store code in `internal/store/verbal_<task>.go`
- handlers in `internal/app/verbal_<task>.go`
- templates in `internal/app/templates/verbal_<task>.html`, holding `{{define}}` blocks (`templates/*.html` is embedded by glob)

Edits to shared files are kept to the minimum: one line each to include a template, register a route, or add a list clause. Shared files likely to be touched by more than one task: `routes.go`, `request_detail.html`, `accounts_queue.go`, `view_helpers.go`. Keep those edits small and in separate places.

**TDD in every task.** Write the failing test, run it and see it fail for the right reason, write the code, then see it pass. Store tests follow the patterns in `internal/store/*_test.go` (helpers in `helpers_test.go`). App tests follow `internal/app/*_test.go` (fixtures in `fixtures_test.go`, `helpers_test.go`). Each task ends with `make vet test` green and one commit on its branch.

---

## T0 · Foundation
**Files:**
- `internal/store/migrations.go`: v21 `verbal_approval`
- `internal/store/migrations_notifications.go`: the two new rules
- `internal/store/permissions.go`: `pay_verbal` in the vocabulary
- `internal/app/permmap.go`: its label
- `internal/notify/events.go`: `EventRequestVerbalApproval = "request_verbal_approval"`, `EventApprovalToRecord = "approval_to_record"`, both appended to `AllEvents`
- `internal/store/models.go`: the `Request` fields and `ApprovalToRecord()`
- `internal/store/requests.go`: `requestSelect` and `scanRequest`, with LEFT JOINs to users for the recorded-by and checked-by names
- the `VerbalApproval` input type, `{How, On, Note string}`, in `internal/store/models.go`, with `validateVerbalApproval(v, submittedLocalDay, todayLocal)`:
  - how is one of `phone`, `in_person`, `message`
  - on is YYYY-MM-DD, not after today and not before the submitted day
  - note is trimmed and at most 500 runes
  - each failure is an `ErrValidation` with a plain message

**Tests first:**
- the migration test (follow `migrations_test.go`):
  - v21 adds the columns with their defaults
  - the grant exists for Accounts and Administrator
  - the two notification rows exist with sort orders after v11's
  - re-running is idempotent
- the permission vocabulary test still passes (`resourceOrder` unchanged)
- `scanRequest` round-trips the new fields
- a table test for `validateVerbalApproval`
- the `notify` `AllEvents` and settings-equivalence tests are extended

**Done:** `make vet test` green, one commit, "feat(cr-01): verbal approval schema, grant, events and request fields".

## W1-A · Mark as urgent (B1, B2)
**Store:** `internal/store/verbal_mark.go`. `func (s *Store) MarkUrgent(ctx, actor User, id int64, reason string, v *VerbalApproval) (wasUrgent bool, err error)`.
- It runs in a write transaction and re-reads with `requestInTx`.
- It refuses:
  - an actor who isn't the requester (`ErrForbidden`)
  - a status other than `pending`
  - a disabled urgency policy (`urgencyMode`), and applies the policy's reason rule (`ErrUrgencyReasonRequired` when required and blank)
  - `v == nil` on a request that is already urgent with an unchanged reason ("already urgent")
- It validates `v` against the local day of `submitted_at`, using the server-local helpers already used for `paid_on`.
- Guarded UPDATE: `WHERE id=? AND status='pending' AND requester_id=?`. It sets urgent, urgency_reason and the verbal fields, with `verbal_recorded_by=actor` when `v` is non-nil. `affectedOne`.
- It writes an audit row, action `mark_urgent`, using the summary wording in the spec, with Before and After.

**App:** `internal/app/verbal_mark.go`.
- `GET /requests/{id}/mark-urgent` renders the sheet. Use `request:edit`, matching how other sheets are fetched (check `request_detail.html` `request_sheets`).
- `POST /requests/{id}/mark-urgent` (write, `request:edit`): parses reason, `verbal`=on, `verbal_how`, `verbal_on`, `verbal_note`. On success it redirects to the request page with the usual flash. It fires `EventRequestVerbalApproval` if `v != nil`, otherwise `EventRequestUrgent` when `!wasUrgent`. Use `a.fire`.
- On a validation error it re-renders the sheet with the message, following existing sheet error patterns.

**Templates:** `verbal_mark.html` holds the sheet, per mock screen A. Add a one-line include in `request_detail.html` for the "Mark as urgent" / "Record verbal approval" button. It shows only for the requester on `pending` when the urgency policy isn't disabled.

**B2:** in the edit handler (`internal/app/requests.go` near line 876), when `!before.Urgent && after.Urgent`, also fire `EventRequestUrgent`.

**Tests:**
- store: each refusal; the success path with and without verbal; the date bounds, including today in IST vs UTC; the audit summary's "(was normal)"
- app: the POST happy path writes the row and queues the right notification (see `notifications_test.go` / `notifier_wiring_test.go`); a non-requester gets 403; the Edit 0→1 switch fires urgent and 1→1 doesn't

## W1-B · Pay on verbal approval (B3, B4)
**Store:** `internal/store/verbal_pay.go`. `func (s *Store) PayOnVerbalApproval(ctx, actor User, id int64, checked bool, v *VerbalApproval, authorized bool) error`.
- It fails closed when `!authorized` and refuses `!checked`.
- It runs `paymentRequestScopeTx` and `requestInTx`, then refuses actor == requester, status ≠ pending, and not urgent.
- If the request has no `verbal_on`, `v` is required and validated. If the request already has one, `v` is ignored.
- One guarded UPDATE as in the spec, `WHERE id=? AND status='pending' AND urgent=1 AND processing_by IS NULL`, followed by `affectedOne`.
- Audit `reserve_verbal`, "<actor> took the request to pay on <approver>'s verbal approval".

**Changes in `accounts_queue.go`:**
- `RecordPaymentForRequest`:
  - also read `paid_on_verbal`, `verbal_on` and `urgent`
  - for `paid_on_verbal=1`, compare `paid_on` with `verbal_on`
  - B4: add `PaymentInput.Verbal *VerbalApproval` and `PaymentInput.VerbalAuthorized bool`. When `Verbal` is non-nil on a request that isn't yet `paid_on_verbal`, require urgent and authorized. Set the verbal fields, `paid_on_verbal=1`, `verbal_recorded_by=verbal_checked_by=actor` and `approval_recorded_at=approved_at` inside the same transaction, then compare with `Verbal.On`.
- `ReleaseRequest`: when `paid_on_verbal=1` and there are no payments, go back to `pending` and clear the stand-in approval, as in the spec. The audit summary says "back to awaiting approval".
- `LinkablePaymentRequests`: new tab `opts.Status == "verbal"` → `r.status='pending' AND r.urgent=1`, plus a `Counts.Verbal` column in the count query and the `LinkableCounts` struct. The rows go to `Unavailable`; they are never "Take for processing". Order by `r.submitted_at, r.id`.

**App:** `internal/app/verbal_pay.go`.
- `GET /requests/{id}/pay-verbal` renders the sheet, per mock screen D's banner and tick box.
- `POST /requests/{id}/pay-verbal`. Route permission `payment:pay_verbal`; pass `authorized` from the permission set as well. On success, redirect to the existing payment entry page for the request: find the URL the normal reserve flow redirects to.
- Fire `EventApprovalToRecord`.

**Templates:**
- `accounts_queue.html`: the new tab (only with the grant) and cards per mock C, with a "Pay on verbal approval" button
- `payment_entry.html`: the warning banner for `paid_on_verbal` requests; for B4, a "Paid earlier on verbal approval" block (how/date/note), shown only to `pay_verbal` holders on urgent approved requests. Parse it in `internal/app/payments.go` / the record-payment handler.

**Tests:**
- store:
  - every refusal, including the race of two accountants: two goroutines, one wins, one gets `ErrRequestRaced`/forbidden (follow `payment_concurrency_test.go`)
  - success sets every column
  - recording a payment dated the verbal day succeeds where the old rule refused (the PR-2026-000026 regression)
  - a payment dated before `verbal_on` is refused
  - release reverts to pending
  - B4 allowed and refused cases
  - the queue tab and its count
- app: POST without the grant → 403; with it → redirect and notification queued; the queue tab is hidden without the grant

## W1-C · Record approval (B5)
**Store:** `internal/store/verbal_record.go`. `func (s *Store) RecordApproval(ctx, actor User, id int64, note string) error`.
- It refuses:
  - actor ≠ `manager_id` (`ErrForbidden`)
  - actor == requester
  - `!ApprovalToRecord()` ("there is no verbal approval waiting to be recorded")
  - status `cancelled`
- It sets `approval_recorded_at=CURRENT_TIMESTAMP`, `approved_by=actor` with a guarded UPDATE `WHERE id=? AND paid_on_verbal=1 AND approval_recorded_at IS NULL AND manager_id=?`.
- Audit `record_approval` with the gap: local today minus `MIN(paid_on)`, or "Recorded before payment". Put the gap computation in a small pure function and test it across the IST midnight boundary.

**Lists, reminders and reassignment:**
- `request_list.go` needs-me: add `OR (r.manager_id=? AND r.paid_on_verbal=1 AND r.approval_recorded_at IS NULL)`
- `reminders.go` `RequestsPendingReminder`: include those rows, measured from `processing_at`
- `request_transitions.go` `ReassignRequest`: also allow a request where `ApprovalToRecord()` is true. `Reassignable` gets a request-aware sibling, `ReassignableRequest(r Request) bool`, for screens.

**App:** `internal/app/verbal_record.go`, `POST /requests/{id}/record-approval` (write, `approval:approve`), plus a sheet per mock F.

**Templates:**
- `verbal_record.html` holds the approver banner and sheet (mock E/F), with a one-line include in `request_detail.html`. In the request's action bar, for this approver, only Record approval is shown while "approval to be recorded".
- The Approvals page card: meta "Paid on <date> on your verbal approval. Record your approval." and a Record approval button.

**Tests:**
- store: refusals; success; the needs-me list includes the request and drops it after recording; the reminder query includes it; reassign works and the new approver can record
- app: the POST happy path and the 403 cases; the Approvals page lists it

## W1-D · Display, ledger, CSV, manual (B6)
**Files:**
- `internal/app/view_helpers.go`: the action dots for `mark_urgent` (warn, "!"), `reserve_verbal` (brand, "◷") and `record_approval` (ok, "✓")
- `display_text.go` / the status pill helper: the "Paid · approval to be recorded" override and the "Paid on verbal approval" pill
- `payments.html`: the payment detail rows (mock H) and the ledger filter option
- the payments store query that backs the ledger filter: find it in `internal/store/payments.go`
- `csv_export.go` (and the requests export if it shares code): the spec's columns
- `docs/manual/reference/error-messages.html:211`: the callout text

**Pills:** add a `.pill.verbal` and `.pill.paidwait` style to `web/static/fervid-ds.css` matching the mock (warn and info soft colours).

**Tests:** the display helpers (table tests); the ledger filter returns only `paid_on_verbal` payments; the CSV has the new header and values for a verbal payment and blanks for an ordinary one; the request history test shows the new dots.

---

## W2 · Verification wave (after merging wave 1)
- **W2-1 Frontend e2e:** a new `tests/e2e/verbal-approval.spec.ts` following `core-workflows.spec.ts` and its fixtures. It drives the full flow as three users:
  1. Employee raises a normal request
  2. Employee marks it urgent with verbal approval
  3. Accounts sees the tab and pays on verbal approval
  4. Accounts records a payment dated the verbal day
  5. Approver sees it in Approvals and records the approval
  6. Check the history entries, the payment detail, the ledger filter and the CSV download

  Also: hidden controls for the wrong roles, the release-back-to-pending path, phone width (390px) screenshots of the new sheets, and no horizontal scroll. Run `make test-e2e`.
- **W2-2 Database and store:** adversarial store tests:
  - migrating a copy of a v20 database with data
  - concurrent `PayOnVerbalApproval` against `ApproveRequest` on the same request
  - concurrent `MarkUrgent` against `WithdrawRequest`
  - local-day edges
  - refusal of every action on every reachable status
  - a scope violation (an accountant without scope over the request)
  - `PRAGMA foreign_key_check` after the flow
- **W2-3 Review:** a code review of the full branch diff against the spec: correctness, the security rules in the spec, CSRF/permission wrappers on every new route, handler/store double checks, and no change to unrelated behaviour. It reports findings only; the director decides on fixes.

## Final gate
- `make vet test`, `make test-e2e`, and the dataset suite if it touches requests (separate database). All green.
- A browser walk-through by the director from the frontend.
- Mock section 5 points to the spec's model.
- Merge `feat/cr-01-verbal-approval` into `main` with `--no-ff`. Don't push or deploy.
