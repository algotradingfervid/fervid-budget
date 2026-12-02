# Fervid Budget: notes for agents

The app is a Go server with html/template, htmx and SQLite (versioned migrations in `internal/store/migrations.go`).

**Checks:**
- `make vet test`
- `make test-race`
- `npm run typecheck`
- `FERVID_E2E_PORT=<port> make test-e2e`
- `make test-audit`

The audit suite uses fixed ports 4301–4310. Run it alone and never alongside another audit run. The e2e and audit suites must not share a database.

The server serves `/static` relative to the current directory, so start it from the repo root.

## Things that will bite you

These bug classes came up more than once in the bug-hunt rounds (`docs/bughunt/ROUNDS.md`).

**Data and money**
- **Totals over capped lists.** Never sum the rows on screen. A list that pages or caps gets its count and total from SQL over the whole filter.
- **A badge must equal the list it links to.** Count work-queue badges fresh, never from the badge cache. Compute a badge with the page's own count function, never from a rebuilt status list.
- **Repeated rules.** Don't rebuild a rule that already has a home:
  - The spend rule (voided, recoverable, splits) lives in `spendRowsSQL`.
  - The "can see this request" rule lives in `store.CanViewRequest` / `a.userSeesRequest`.
  - The payment visibility rule (payment scope plus, for a request's payment, the request scope) lives in `paymentRuleSQL`; every payment list, the register and the audit reader use it. A copy in `VendorPayments` and the statutory register showed references to people who couldn't open the payment.
  - Who may pay on a verbal approval lives in `store/verbal_pay.go` (`MayPayVerbal`, `MayPayVerbalOn`, `VerbalPayers`; `VerbalPayerRefusal` adds the reverser bar, and the verbal tab and confirm window show its sentence in place of the button). Three copies had already drifted apart.
  - Who a request or payment pays lives in `store/payee.go` (`requestPayeeSQL`, `paymentPayeeSQL`, `paymentPayeeMatchSQL`): a vendor by its current name through `vendor_id`, a reimbursement or employee advance by the requester's current name, else the stored payee text. A vendor's totals and Payments tab follow `payments.vendor_id` only, never the payee text: matching names put deposits and an employee's taxi fare on look-alike vendors and dropped them on rename.
  - "Forget a verbal approval" clears every verbal column (verbal_*, paid_on_verbal, verbal_checked_by, approval_recorded_at) from one helper. A send-back that cleared only some of them let ₹9 lakh count as approved. Withdraw uses it too.
  - Whether a rejected request can be re-raised lives in `store.ReraiseBlocker`: the page hides Re-raise with its sentence and `ReraiseRequest` refuses with the same one.
  - "Can act" is one test per step in `store/stranded_requests.go`: active **and** the grant or scope for the step (`canApproveSQL` for approve and record, `canPaySQL`, `canCorrectSQL`, `canAnswerSQL`, `canReviewSQL`, `canUnholdSQL`). "Waiting on someone who can't act" (`strandedSQL`, `Request.Stranded`: approver incl. a verbal approval to record, holder, requester of a returned or held request), the waiting line's "(can't act)", the admin Home tile, `/requests?bucket=stranded`, the user and role save confirm (`changeStrands`), the verbal giver's reassign refusal (`VerbalGiverCannotAct`) and notice retirement all read it. Checking only `active=0` missed lost roles three times.
  - A pending cancellation is frozen, not gone: anything that counts approved-unpaid work (`awaitingPaymentStatuses`) or work that returns to someone on a decline (deactivation checks) counts `cancellation_requested` too. A request on hold is paused: actionable lists, counts, totals and badges leave it out (`mineToPaySQL`, `accountsReviewWaitingSQL`); it shows under On hold.
  - Where a reversal sent a request (approved, Accounts review, back to its approver, or back awaiting approval after a pay-out on an unrecorded verbal approval, in Urgent · verbal approval only while `VerbalPayable`) is said by `store.AfterReversal` (`Request.AfterReversingPayment` before it happens): the payment page banner, the reverse confirm and the `{{after_reversal}}` notice token. "Back with Accounts" on a request that went to its approver gave the approver two contradictory notices.
  - Whether a request may be paid on a verbal approval at all lives in `Request.VerbalPayable` / `verbalPayableSQL` (`store/verbal_pay.go`): pending, urgent, not barred by a dispute, urgency not Disabled, and its approver may approve it now (`approverCanActSQL`, the stranded rule's other half: a verbal approval from a deactivated approver or one without the grant or scope does not count). The verbal tab, its count and badge, the AM review list and pay-verbal all use it. Rebuilding it as `status='pending' AND urgent=1` let a disputed request be paid again (₹9,000) and kept urgent requests payable with urgency off.
  - A dispute bars the request for good (`verbal_bar_*`, v66), and a re-raised copy carries the bar (`copyDisputeBarSQL`). A lapse is for good too: when the "do not pay" follow-up goes out for a cause outside the request (urgency off, approver can't act), `store.LapseVerbalApproval` forgets the approval, stamps `verbal_lapsed_*` (v74) and writes the reason to the history. Neither is a verbal-approval column: the forget helper keeps both. Ask `Request.VerbalClosed` / `verbalOpenSQL`, never `verbal_bar_at` alone.
  - Money paid on a verbal approval its giver disputed (`Request.DisputedNeedsReversal` / `disputedNeedsReversalSQL`) waits for an administrator's reversal: it is out of the Accounts review waiting rule and badge, approve, send-back and hold refuse with `MsgDisputedNeedsReversal`, the waiting line names an administrator, and `store.DisputedReversals` (`Request.WaitsForReversal` / `waitsForReversalSQL`, any reversible status, review on or off) is the one list of them (the review page and the Home area for `payment:reverse`). Every verbal pill starts from `verbalState` (`app/verbal_display.go`), so disputed wins over "to be recorded".
  - When a verbal approval Accounts were told they may pay on stops standing (`store.VerbalStands`), the follow-up goes from one place: `verbalLapse` inside `fireAction` (`app/notify_hook.go`), which also resolves the old "can be paid" notices. Don't add per-handler notices for it.
  - Whether an actionable notice still needs its reader lives in `store.RetireNotices` (the `actionNotices` table in `store/notice_retire.go`); `fireAction` runs it after every request action. A new actionable event gets a row there, never its own clean-up. `approval_to_record` and `request_cancellation_requested` are rows there too. Every live condition includes "the reader can still act" (`readerCan`, the can-act test), and `RetireNoticesForUsers` runs the same table after a user save, a role save or a deactivation. Retirement follows the live condition both ways, re-evaluated only after request actions and user/role saves: a notice retired only because its reader could not act (`retired_for_reader`) comes back, as the same row, once they can; one retired because the request moved on (moved away, decided, figures edited, verbal resolved) never does. Never send a fresh copy instead. `request_verbal_approval` is retired there too (superseded), but only `ResolveVerbalNotices` resolves it: the lapse follow-up keys on `resolved_at`. What a notice links to, and who still sees request-less (vendor) notices, lives in `notificationAccess`.
  - A search on who a request pays is `requestPayeeMatchSQL`, and on the project and head it charges (split lines included) `requestChargeMatchSQL`. The request list, Accounts queue, Accounts review and recoverables searches use them; matching `COALESCE(v.name, r.vendor_payee)` found renamed people by their old name.
  - Who hears that a hold was answered is `store.HoldLifters` (`MayUnhold`, the Release hold button's test), never the whole Accounts group. Where a declined cancellation sends a request is said by `store.AfterDecline` (`{{after_decline}}`); a notice body that states a destination must come from the state, not fixed text.
  - A refused hold or unhold redraws the request (`refuseHold`): a reason to fix reopens the hold sheet with the text kept; a post from a stale tab goes to `/requests/{id}?already=held|unheld`, whose notice is shown only while the state still matches.
  Wrap the existing one instead.
- **Ids are never reused.** A table whose rows can be deleted, and whose ids the audit log or a form names, is `AUTOINCREMENT` (budgets, budget_lines, roles, recoverable_categories since v76; projects and heads are never deleted). Without it SQLite hands a deleted top id to the next row, and one audit history then covers two records.
- **Which heads a month's grid lists lives in `gridRowRule`** (grid, CSV, reports, Monthly plans figures). A locked month keeps the heads live strictly before it was locked (`heads.live_at`, else `created_at`; a publish in the lock's second is after it); don't add a second row rule for a new surface.
- **Copy paths drop fields.** A re-raise or copy rebuilt from stored columns loses anything never stored (attachments, the duplicate override reason). List every `RequestInput` field the create path reads and say where the copy gets it.
- **A stored override or exception reason belongs to the field values it was given for.** Clear it when those fields change.
- **Separation-of-duties checks ask who ever acted, not who the columns name now.** `approved_by` is overwritten when an approval moves, so "approved" means `Request.PastApprovers` (approve and record-approval audit actors, the verbal approver) as well. It is loaded only where a separation decision is made, never per list row; lists use the SQL form.
- **Bad stored values are shown, then refused on the next save.** Never quietly replace or clear them, for example by dropping an unknown option from a select.

**SQL and performance**
- **`OR` inside a correlated subquery, or `substr(col,…)=?`, defeats the index.** Use separate predicates, a date range (`paid_on >= ? AND paid_on < ?`), or aggregate once and join.
- **Triggers that re-total a whole table run on every row written.** Keep running totals instead.
- **Every list needs a `LIMIT` and paging.** One unbounded tab rendered 83 MB of HTML.
- **A new index changes the plan of every query on that table, not just yours.** SQLite runs no ANALYZE here, so an index matching `ORDER BY created_at` beat `(entity_type, entity_id)` for every one-record audit history (0 ms became 200 ms). When you add an index, add a plan test, with the real driver, for each existing query shape on the table.
- **Bound decode memory by estimating it from the header**, against one budget (`estimatedDecodeBytes`, `maxDecodeBytes`). Capping one format at a time missed 16-bit, CMYK, interlaced and progressive images in turn. A new probe must show estimate ≥ measured peak.

**Time, text and parsing**
- **Dates shown, exported or used in numbers use the app's local time**, not UTC. Request numbers, CSV dates and the financial year all follow this.
- **Don't slice strings by byte.** `s[:1]` breaks ₹ and Indian scripts. Decode runes (`utf8.DecodeRuneInString`).
- **Keep ZWJ and ZWNJ (U+200D, U+200C) in stored text.** They shape Malayalam, Devanagari, Kannada and Urdu words. Strip other format, control and bidi characters with `store.CleanLine`, and ignore joiners only when deciding blank (`IsBlank`), building a match key (`NameKey`) or matching search text. Search matching lives in `store/search_match.go` (`newLikeNeedle`, `likeNeedle.like`): every free-text search builds its LIKE from it, and `request_search` holds joiner-free text (v77), so a word typed with or without a joiner finds both. Stripping all of Cf misspelt real names in round 3.
- **A NUL byte ends an FTS5 query string** and answers 500. Search text with NUL skips the FTS clause; the LIKE re-check keeps results exact.
- **Unrecognised errors refuse.** Only a named, proven-safe error code (checked with `errors.As`, never by matching the text) may let an operation go ahead. A restore once proceeded on a permission error.
- **When you normalise a key at write, normalise the stored rows too, or match exact-then-normalised at read.** Cleaning emails only at sign-in locked out stored addresses that held an invisible character.
- **Never ignore a parse error** (`n, _ := strconv.Atoi(...)`). Bad input became 0 and was saved.
- **Refusals are shown as sentences**, with a capital first letter, in the shell banner and in sheets and forms drawn again (`sentence`). Tests that check refusal text must match case-insensitively. Before you show a store message through `sentence` anywhere new, grep `tests/e2e/audit-*.spec.ts` for its text: lower-case `toContain` checks broke four separate fixes in round 2.
- **Server-rendered amounts must be right with JavaScript off.** Every net or total on a page, including a refused form shown again, must be correct before fervid-app.js runs.
- **CSV exports start with a UTF-8 BOM.** Tests that read the header must expect it.

- **Fixture dates that a date rule checks are relative to today** (`r4TextReturnDate` in Go, `aYearAhead()` in the specs). A fixed date passes today and fails when it expires. To test an overdue case, raise with a future date, then backdate it (`backdateExpectedReturn`).
- **A statutory request's `needed_by` is a due date and may be in the past.** Don't turn a realistic fixture into a convenient one to fit a new rule; a conflict with the spec is a question for the lead.

**Side effects**
- **Don't send mail on the request's context, or synchronously in a request.** Use the outbox (`mail_outbox`). It delivers at least once, and claims are tied to a token.
- **A plan read from a snapshot and applied in later write batches must re-check that nothing changed.** Retry all once double-queued or dropped emails when an admin retried one mid-run. Bump a generation counter on every write to the set, check it in each batch, re-plan when it moved, and bound the re-plans.
- **Record "not done" first, then flip it when the side effect happens.** A reminder pass wrote "emailed" before queueing, so a crash left history claiming mail that never went out.
- **No email is configured on QA or production yet** (the user's choice: the app runs beside their email approvals). In-app notices are the only channel until they say otherwise.

**Working in parallel**
- **A behaviour change must update the audit specs that drive the old behaviour.** Workers can't run `make test-audit`, so grep `tests/e2e/audit-*.spec.ts` for the changed flow before hand-in. A new confirm step on deactivating a vendor broke TC-G-082.
- **Parallel tasks clash on test helper names** in a shared package (`queryPlan` was declared three times). Prefix new test helpers with the task name.
- **Prove every refusal or sanitising test.** Show it failing with the fix reverted before hand-in. A test that loops forever when reverted proves nothing; bound it.
- **Check CSS after merging.** Resolving conflicts in `web/static/fervid-ds.css` once lost a closing `}` and broke the desktop layout. Check that `{` and `}` counts match.
- **Migrations from parallel branches collide on version numbers.** The lead renumbers at merge, so keep each `Up` function self-contained and update the version pins in `migrations_v22_test.go` and `cr0305_migration_adversarial_test.go`. Keep the list in version order when resolving: `migrate()` skips a lower version once a higher one has run, so v52 merged before v51 would leave v51 unapplied on any database that already had v52.
- **Race-suite timeouts are not data races, but they leave tests unchecked.** Check for `DATA RACE` in the log, then re-run the timed-out package alone with a longer limit before you merge. After round 4, `internal/app` alone takes about 60 minutes under `-race`, so `make test-race` allows 90. Timing tests (for example `TestR1VendListVendorsIsQuickOnALargeLedger`) can fail under parallel `-race`; run them alone. Other projects' test runs on the same machine count as load too.
- **Two parallel tasks may build the same feature.** In round 2, ADMFORM and NOJS each built a "refused user edit redraws in place" with different types under one name. When a task adds a mechanism to a shared screen (users, configuration, request detail), name the owner at triage and have the other task build on it.
- **Workers never run the full load test.** The lead runs it at round close on a quiet machine. A worker's load test skews everyone else's timings.
- **Browser checks from parallel tasks use their own host name** (`http://<task>.localhost:<port>`). Cookies are not per port, so tasks on plain `localhost` sign each other out and fail CSRF.
- **Check a reviewer's BLOCKER before sending it back.** Round 5 flagged audit specs as having the admin raise its own requests; the spec wrappers raise with a separate Requester, and a stale comment had misled the reviewer.
- **Two notification events from parallel tasks share a sort order.** When two branches each add an event, the later migration's seed must count the earlier one's settings, and the catalogue counts in `migrations_notifications_test.go`, `events_test.go` and audit-f TC-F-010/010b/034 change together.
- **Run the whole Go suite after each merge, not a `-run` subset.** In round 4, MAIL's SMTP-host allowlist broke a LOGIN test whose host was `localhost`, and the subset after the merge didn't include it. Tests that expect mail queued must save an allowlisted host (`smtp.example.test`).
- **Static files are fingerprinted at startup.** After editing anything under `web/static/`, restart the server. A browser that cached the old fingerprint keeps the old file until then.
