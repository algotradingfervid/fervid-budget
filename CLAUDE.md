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
  - The payment scope rule lives in one place too.
  - "Forget a verbal approval" clears every verbal column (verbal_*, paid_on_verbal, verbal_checked_by, approval_recorded_at) from one helper. A send-back that cleared only some of them let ₹9 lakh count as approved.
  Wrap the existing one instead.
- **Copy paths drop fields.** A re-raise or copy rebuilt from stored columns loses anything never stored (attachments, the duplicate override reason). List every `RequestInput` field the create path reads and say where the copy gets it.
- **A stored override or exception reason belongs to the field values it was given for.** Clear it when those fields change.
- **Bad stored values are shown, then refused on the next save.** Never quietly replace or clear them, for example by dropping an unknown option from a select.

**SQL and performance**
- **`OR` inside a correlated subquery, or `substr(col,…)=?`, defeats the index.** Use separate predicates, a date range (`paid_on >= ? AND paid_on < ?`), or aggregate once and join.
- **Triggers that re-total a whole table run on every row written.** Keep running totals instead.
- **Every list needs a `LIMIT` and paging.** One unbounded tab rendered 83 MB of HTML.

**Time, text and parsing**
- **Dates shown, exported or used in numbers use the app's local time**, not UTC. Request numbers, CSV dates and the financial year all follow this.
- **Don't slice strings by byte.** `s[:1]` breaks ₹ and Indian scripts. Decode runes (`utf8.DecodeRuneInString`).
- **Unrecognised errors refuse.** Only a named, proven-safe error code (checked with `errors.As`, never by matching the text) may let an operation go ahead. A restore once proceeded on a permission error.
- **When you normalise a key at write, normalise the stored rows too, or match exact-then-normalised at read.** Cleaning emails only at sign-in locked out stored addresses that held an invisible character.
- **Never ignore a parse error** (`n, _ := strconv.Atoi(...)`). Bad input became 0 and was saved.
- **Refusals are shown as sentences**, with a capital first letter, in the shell banner and in sheets and forms drawn again (`sentence`). Tests that check refusal text must match case-insensitively. Before you show a store message through `sentence` anywhere new, grep `tests/e2e/audit-*.spec.ts` for its text: lower-case `toContain` checks broke four separate fixes in round 2.
- **Server-rendered amounts must be right with JavaScript off.** Every net or total on a page, including a refused form shown again, must be correct before fervid-app.js runs.
- **CSV exports start with a UTF-8 BOM.** Tests that read the header must expect it.

- **A statutory request's `needed_by` is a due date and may be in the past.** Don't turn a realistic fixture into a convenient one to fit a new rule; a conflict with the spec is a question for the lead.

**Side effects**
- **Don't send mail on the request's context, or synchronously in a request.** Use the outbox (`mail_outbox`). It delivers at least once, and claims are tied to a token.

**Working in parallel**
- **A behaviour change must update the audit specs that drive the old behaviour.** Workers can't run `make test-audit`, so grep `tests/e2e/audit-*.spec.ts` for the changed flow before hand-in. A new confirm step on deactivating a vendor broke TC-G-082.
- **Parallel tasks clash on test helper names** in a shared package (`queryPlan` was declared three times). Prefix new test helpers with the task name.
- **Prove every refusal or sanitising test.** Show it failing with the fix reverted before hand-in. A test that loops forever when reverted proves nothing; bound it.
- **Check CSS after merging.** Resolving conflicts in `web/static/fervid-ds.css` once lost a closing `}` and broke the desktop layout. Check that `{` and `}` counts match.
- **Migrations from parallel branches collide on version numbers.** The lead renumbers at merge, so keep each `Up` function self-contained and update the version pins in `migrations_v22_test.go` and `cr0305_migration_adversarial_test.go`.
- **Race-suite timeouts under heavy machine load are not data races.** Check for `DATA RACE` in the log, and re-run when the load is low. The `internal/app` race run alone takes 30–38 minutes, so `make test-race` allows 45. Other projects' test runs on the same machine count as load too.
- **Two parallel tasks may build the same feature.** In round 2, ADMFORM and NOJS each built a "refused user edit redraws in place" with different types under one name. When a task adds a mechanism to a shared screen (users, configuration, request detail), name the owner at triage and have the other task build on it.
- **Static files are fingerprinted at startup.** After editing anything under `web/static/`, restart the server. A browser that cached the old fingerprint keeps the old file until then.
