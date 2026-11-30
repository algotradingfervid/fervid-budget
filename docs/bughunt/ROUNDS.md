# Bug-hunt rounds

The loop runs up to 5 rounds of hunting and fixing, started 2026-11-28 on main b3f7614 (after CR-0305).

**Stop rule:** after round 3, stop at the first round that has no critical findings and whose real findings (critical + high + medium) fell by less than 15% from the round before. Never run more than 5 rounds.

**Load targets:** pages p95 < 500 ms and p50 < 200 ms; writes p95 < 300 ms; bulk p95 < 1 s; errors < 1%. Measured with 150k seeded requests at 10, 25 and 40 users (`scripts/loadtest.sh`).

**Hunt areas:** each round has nine hunters, one per area:
- access and scope
- input handling
- data integrity
- integrations
- background jobs
- user screens
- admin screens
- code quality
- load

## Baseline (before round 1, branch tools/loadtest)

| Users | Pages p50 / p95 | Writes p95 | Bulk p95 | Errors |
|---:|---|---:|---:|---:|
| 10 | 45 / 519 ms | 61 ms | 3,691 ms | 0% |
| 25 | 1,119 / 2,168 ms | 365 ms | 31,559 ms | 0% |
| 40 | 1,827 / 3,528 ms | 1,596 ms | 53,969 ms | 0% |

## Round 1

Hunted on main 7405fd9. Raw notes: `.work/bughunt/r1-raw.md` (not committed).

Status: closed (see "Round 1 close" below).

### Triage

Merged duplicates: JOB-01 = INT-01; JOB-02 = INT-06; QUA-02 = DAT-03; QUA-04 = DAT-04; DAT-05 = INP-04 = INT-07 (date); DAT-07 = ADM-01 (raised to high); INP-02 folded into ADM-04 (vendor save) and F (review screen). Dropped: PERF-08 (full CSV export is unlimited by design).

| Area | Critical | High | Medium | Low | Total |
|---|---:|---:|---:|---:|---:|
| Access / scope (ACC) | 0 | 0 | 2 | 1 | 3 |
| Input (INP) | 0 | 0 | 1 | 1 | 2 |
| Data integrity (DAT) | 0 | 3 | 1 | 2 | 6 |
| Integrations (INT) | 0 | 1 | 2 | 2 | 5 |
| Background jobs (JOB) | 0 | 1 | 3 | 1 | 5 |
| User screens (USR) | 0 | 1 | 4 | 6 | 11 |
| Admin screens (ADM) | 0 | 0 | 3 | 3 | 6 |
| Code quality (QUA) | 0 | 1 | 3 | 2 | 6 |
| Load (PERF) | 2 | 4 | 1 | 1 | 8 |
| **Total** | **2** | **11** | **20** | **19** | **52** |

**Real findings (critical + high + medium): 33.**

Load at hunt time (main 7405fd9, second run, other hunters running alongside):

| Users | Pages p50 / p95 | Writes p95 | Bulk p95 | Errors |
|---:|---|---:|---:|---:|
| 10 | 38 / 658 ms | 193 ms | 1,637 ms | 0% |
| 25 | 1,041 / 4,779 ms | 938 ms | 4,825 ms | 0% |
| 40 | 1,709 / 7,070 ms | 2,059 ms | 5,679 ms | 0% |

### Rulings

- **R1-1 (JOB-05):** requests waiting in `accounts_review` are reminded, on the approval-reminder schedule, to active users holding `accounts_review:approve`.
- **R1-2 (INT-02, JOB-01, PERF-09):** email goes through a persistent outbox, sent by a background worker with retry and backoff. Saving a request never waits on SMTP or depends on the web request's context. One failed message never blocks others. An in-app reminder is recorded once per due reminder, not on every retry.
- **R1-3 (JOB-03):** a reminder whose recipients are all inactive goes to the other active holders of the same permission. If nobody qualifies it is recorded as undelivered, not as sent.
- **R1-4 (ADM-04, INP-02, INP-03):** vendor fields are validated on save. Empty is allowed.
  - PAN: `^[A-Z]{5}[0-9]{4}[A-Z]$`
  - IFSC: `^[A-Z]{4}0[A-Z0-9]{6}$`
  - Account number: 9–18 digits
  - TDS rate: a finite decimal from 0 to 100
  - Payment terms: an integer from 0 to 365
  - Upper-case PAN and IFSC before checking. Existing bad values are shown, then refused on the next save. The TDS suggestion ignores a rate that isn't valid.
- **R1-5 (QUA-01, QUA-02, PERF-02):** lists page through their rows instead of silently capping. Totals come from SQL over the whole filter, never from the displayed rows. Paid-queue tab: newest 200 per page.
- **R1-6 (QUA-04, DAT-05, INT-07):** the request-number year and every date shown or exported use the app's local timezone (the one approval dates already use). CSV exports start with a UTF-8 BOM.
- **R1-7 (DAT-01, DAT-02):** a request can be re-raised once. A second attempt, even a concurrent one, returns the existing re-raised request. A re-raise copies the attachments and runs the same checks as a new request.
- **R1-8 (DAT-07/ADM-01, ACC-01, ACC-02):** retiring a project or head, or deactivating a user, shows a confirm step that counts the open requests affected. It lists them only to someone with `request:view` in scope. The role-ceiling check runs before anything is shown.
- **R1-9 (DAT-08):** releasing a verbal pay-out back to pending removes that pay-out's payment-side deductions. The request's own deductions stay. A later payment must succeed with them.
- **R1-10 (USR-01):** on re-review after an instalment, the amount and net to transfer are based on the remaining unpaid balance. Deductions already applied to earlier payments are shown read-only as history. Deductions entered now apply to the next payment, and are never shown and then dropped.
- **R1-11 (QUA-03):** a vendor's paid-this-year total and its Payments tab use one shared matching rule.
- **R1-12 (ADM-03):** locking or unlocking a month never creates a plan and never moves the default month. Unlocking a month that isn't locked is refused.
- **R1-13 (USR-04, USR-05):** status text matches the actions really available. A verbal pay-out awaiting its recorded approval shows that as pending to the manager. The partly-paid banner offers only the actions that exist.
- **R1-14 (PERF-07, QUA-06):** the money-cap check stays in the database, but must not re-total a whole table on each row written. The cap uses `money.MaxAmount`.

**Clarifications made during the fixes:**
- **R1-9:** releasing a verbal pay-out to pending deletes every pending deduction line on the request. Under R1-10, those are only the lines the pay-out set.
- **Duplicate override reason:** it is stored on the request, back-filled from the audit trail, and cleared when an edit changes the vendor, invoice number, invoice date, statutory category or statutory period. It is carried over on re-raise.
- **Months:** months that the old code turned into empty plans on existing databases are left as they are.
- **Badges:** the Accounts queue badge is counted fresh on every page. The other badges are cached per user for 15 s.

### Fixes

Wave 1 had ten tasks, each built test-first in its own worktree, reviewed by a fresh reviewer and merged one at a time after the full gate: vet, test, race, typecheck, e2e and the audit suite. A polish wave of two tasks then cleared the reviewers' minor points.

| Task | Findings | Merge |
|---|---|---|
| BACKUP | JOB-02/INT-06, INT-minor | 33fa1ff |
| LIST | PERF-05, QUA-01, QUA-02, QUA-04, DAT-05/INT-07, USR-06 | 6da0a2a (migration v23) |
| ADMIN | DAT-07/ADM-01, ACC-01, ACC-02, ADM-02, ADM-06, ADM-07, DAT-06, the QA-docs lockout note | 97a4171 |
| VEND | PERF-01, QUA-03, ADM-04, INP-02, INP-03, ADM-05 | 2cef598 |
| QUEUE | PERF-02, PERF-03, PERF-04, USR-02, USR-03, QUA-05, USR-08 | 5a37633 (v24) |
| UX | USR-04, USR-05, USR-07, USR-09, USR-10, USR-11 | d5e6871 |
| MONTH | PERF-06, PERF-07, QUA-06, ADM-03 | 1ee549f (v25) |
| MAIL | INT-02, JOB-01, PERF-09, JOB-03, JOB-04, JOB-05, INT-03, INT-04, INT-05, ADM-05 (settings) | 15a8c70 (v26) |
| RERAISE | DAT-01, DAT-02 | d1eec51 (v27) |
| REVIEW | USR-01, DAT-08, INP-01, INP-02 (review side) | a61fb9d |
| POLISH-B | the reviewers' back-end minors: one payment-scope rule, indexed month filters, lockout writes removed, SQL assigned total | 95521a4 |
| POLISH-A | the reviewers' UI minors: labels, plurals, cancellation offers, re-raise link, kept forms, rate parsing, sort-order refusals | fee7af6 |

All 52 findings were fixed, except PERF-08, which was dropped as by design. The reviewers sent eight of the ten tasks back at least once. The issues they caught before merge were:
- rupee and Indian-script text broken by byte slicing
- a cached work badge that disagreed with its list
- stored vendor modes that were silently cleared
- duplicate-override reasons that were lost or went stale
- a duplicated spend rule
- duplicate sends across processes

### Carried over
- **Search is still a full scan.** `/requests` text search is a `LIKE '%x%'` over every row, taking about 450 ms at 150k. It needs a full-text index, which is a design decision.
- **Queue tab counts.** The ten-column tab-count query costs about 90 ms on queue pages.
- **`/months`.** It takes about 260 ms at 150k (the recoverable-deposit join), down from about 560 ms.
- **Backups from the command line.** A `--backup` run and the server share no lock, so they can collide on "database is locked". Their folders no longer clash.
- **Before any deploy:** check QA and prod for role, user, project and head names over 120 characters (`SELECT … WHERE length(name)>120`).

### Round 1 close

**Checks on main:** the full gate passed on the last merge (fee7af6): vet, test, race (no data race), typecheck, e2e (226 passed), and all nine audit areas green.

**Load** (main fee7af6, fresh 150k seed, quiet machine at load 1.2):

| Users | Pages p50 / p95 | Writes p95 | Bulk p95 | Errors | Result |
|---:|---|---:|---:|---:|---|
| 10 | 15 / 165 ms | 8 ms | 153 ms | 0% | all targets met |
| 25 | 20 / 407 ms | 9 ms | 892 ms | 0% | all targets met |
| 40 | 107 / 2,737 ms | 21 ms | 2,931 ms | 0% | pages p95 and bulk p95 miss |

These compare with the round-1 hunt run (38/658, 1,041/4,779 and 1,709/7,070 ms pages; writes p95 193, 938 and 2,059 ms) and the baseline (45/519, 1,119/2,168 and 1,827/3,528 ms).
- Throughput rose from about 15 to about 40 requests/s.
- Writes improved roughly 100-fold.
- 10 and 25 users now meet every target.

The slowest endpoints at 40 users, carried into round 2's load hunt:
- the full requests CSV export (19 s, unbounded by design)
- `/requests` text search (p95 8.2 s)
- `/months` (5.6 s)
- `/requests` filters (4.8 s)
- the 12-month reports (about 3 s)
- `/accounts-queue` (3.4 s)
- `/payments` month (3.2 s)

**Lessons:** written to the repo's `CLAUDE.md`, under "Things that will bite you".

## Round 2

Main at 1fdd937, after round 1 and CR-06. Fresh hunters worked in 9 areas without seeing round 1's findings, and each reproduced every finding. The raw reports are in `.work/bughunt/r2/<AREA>.md`; repro scripts and evidence are in each hunter's worktree (`.work/r2-<AREA>/`).

Status: fixes merged (main 65484c9); round close in progress.

### Triage

| Area | Critical | High | Medium | Low |
|---|---|---|---|---|
| ACC | 0 | 0 | 3 | 0 |
| INP | 0 | 1 | 4 | 8 |
| DAT | 1 | 1 | 4 | 2 |
| INT | 0 | 0 | 5 | 7 |
| JOB | 0 | 0 | 4 | 1 |
| USR | 0 | 1 | 9 | 5 |
| ADM | 0 | 1 | 7 | 6 |
| QUA | 0 | 0 | 7 | 5 |
| PERF | 0 | 2 | 6 | 4 |
| **Raw** | **1** | **6** | **49** | **38** |

That is 94 raw findings.

Seventeen duplicates were merged, with the primary id kept:
- QUA-01 = INT-01
- JOB-03 = INT-02
- QUA-02 = INT-03 = ADM-09 = INP-07
- ADM-01 = INT-05
- QUA-04 = ADM-03
- QUA-03 = USR-09
- QUA-09 = USR-08 = PERF-05
- QUA-06 = INP-02, with QUA-07 folded in
- QUA-08 = PERF-01, raised to high
- QUA-10 = INT-07
- QUA-11 = INP-09
- ADM-02 = DAT-08
- ADM-14 = INT-11

**Real findings: 77** (1 critical, 6 high, 38 medium, 32 low), against 33 in round 1. No finding was ruled "by design".

Load at hunt time (150k seed): pages p50/p95 were 12/155 ms at 10 users, 15/242 ms at 25 users and 101/2,499 ms at 40 users. Bulk p95 was 137, 401 and 3,038 ms. 40 users still fails. The cause is PERF-02: `lower()` and `substr()` allocate memory for every row, and the SQLite driver's allocator takes a lock shared by the whole process.

The critical is DAT-05. If the requester edits the amount after Accounts opens the pay-on-verbal confirmation, confirming pays the new amount and credits it to the manager's verbal approval. It was reproduced through to a completed ₹9,00,000 payment.

### Rulings

- **R2-1 (INP-01). The lifetime running-total cap must never block normal use.**
  - Raise each table's cap to the largest value that still cannot overflow int64 in any query that adds tables together.
  - Throttle request creation to 30 per user per 10 minutes, refused with a sentence.
  - Reword "Financial limit exceeded." so the user can act on it.
- **R2-2 (ACC-01/02). People can only be given work on requests they can see.**
  - An assignee or reservation holder must have a request scope that reaches the request.
  - An approver must hold `request:view` with a scope of assigned or all.
  - Enforce this in the pickers and in the store, with one helper.
- **R2-3 (ACC-03). Recoverable category grants are checked like projects and heads.** `recoverable_category:create` gates creating, `:edit` gates editing and `:view` gates the list.
- **R2-4 (USR-01). Requesters can search every active vendor.**
  - Holders of `request:create` may search active vendors, getting id and name only.
  - The form uses this search for everyone.
  - The no-JS select comes with a GET search box.
- **R2-5 (DAT-05/02/07). Verbal approvals must still match the request.**
  - Every verbal confirm or pay-out carries the revision it showed, and is refused if the request changed.
  - Changing the amount, vendor or payee, approver or urgency voids a recorded verbal approval.
  - Sending a request back to the approver clears its verbal approval.
- **R2-6 (ADM-01). Request numbers never clash.**
  - Number generation skips numbers already taken.
  - Configuration refuses a format that would repeat issued numbers, and says why.
  - A clash is reported as a request-number clash.
- **R2-7 (INP-03). Request text has length limits, counted in characters.**
  - Title 200, purpose 4,000, comments 4,000, reasons and notes 2,000, invoice number 64, reference 120.
  - Multipart posts get the large cap for the file part only.
- **R2-8 (INP-11). Dates must fall in a sensible range.**
  - Invoice and expense dates: 2000-01-01 to today, in local time.
  - Required-by: today to today plus 5 years.
- **R2-8a (added during the fixes). A statutory request's due date may be in the past.** Statutory `needed_by` is the statutory due date, so a late payment with a penalty is allowed. The required-by lower bound doesn't apply to statutory requests; the 5-year upper bound does. Re-raise also skips the lower bound.
- **R2-9 (INP-12). Invisible characters don't count as content.** Unicode format characters (Cf) are stripped and whitespace folded in references, emails and invoice numbers before the blank and duplicate checks.
- **R2-10 (QUA-06/07/08, PERF-01/09). Duplicate invoices are matched on one stored key.**
  - A stored, indexed, normalised invoice key: NFKC, whitespace and Cf removed, Unicode case-folded.
  - The warning and the save check share it.
  - `DuplicateInvoices` and `SimilarRequests` run in SQL on indexes, with a LIMIT.
  - The override reason length counts characters.
- **R2-11 (INP-04). A file within the stated limit is accepted.**
  - Re-encode at a quality that keeps the file no larger than the original.
  - If it is still over the limit, return a 400 and keep the form.
- **R2-12 (INP-05). Uploads are capped per user at 200 MiB per rolling 24 hours.** The quota messages give the limit.
- **R2-13 (QUA-03). The receipts-missing badge is removed.**
- **R2-14 (USR-12). The Approvals badge equals the "Needs me" count on /approvals.**
- **R2-15 (USR-15). The list subtitle describes the sort order the list actually uses.**
- **R2-16 (USR-14). The paid notification and the history line show the amount transferred and any deductions as well as the gross.**
- **R2-17 (USR-03). Comments don't change a request's revision.**
  - The revision covers decision fields only.
  - An edit refused as stale is shown again with the typed values, the current revision, and what changed.
- **R2-18 (USR-10). Every sheet action works without JavaScript.**
- **R2-19 (ADM-08). Deactivating a vendor asks for confirmation and counts its open requests.**
  - Request, review and payment screens show "Vendor inactive".
  - Payment is not blocked.
- **R2-20 (ADM-02/04/07). Deactivation confirm pages show everything the change affects.**
  - They list held reservations, the users who have this person as default approver, and split lines on the head or project.
  - The payment refusal names the inactive split line.
- **R2-21 (DAT-06). An instalment equal to the balance is refused with "Pay the balance as a full settlement."**
- **R2-22 (INT-10). Admins can retry or dismiss failed emails.**
- **R2-23 (JOB-01). A reminder is claimed with a conditional update before anyone is notified.**
- **R2-24 (JOB-03, INT-09). Restore refuses while the database is open elsewhere.** The Backups page shows the deployed binary's restore command.
- **R2-25 (PERF-02/03). Search must not call `lower()` or `substr()` on every row.**
  - Use plain LIKE, or a stored lower-case search column.
  - Count all tabs in one pass.
- **R2-26 (PERF-08). CSV exports stream rows to the response.**
- **R2-27 (PERF-10). Static files get a version-stamped URL and a long max-age; HTML keeps no-store.** Responses are gzipped.

### Fixes

There were fifteen tasks in two waves. Each task was built test-first in its own worktree and reviewed by a fresh reviewer, with revert checks. The lead merged them one at a time after the full gate: vet, test, race, typecheck, e2e and the audit suite. Migrations from parallel branches were renumbered at merge, giving v28–v34.

| Task | Findings | Merge |
|---|---|---|
| JOBS | JOB-01, JOB-03/INT-02, JOB-04, INT-09 | 2f92d6b |
| VERBAL (critical) | DAT-05, DAT-02, DAT-07, DAT-04, INP-08 | b01f779 |
| DEACT | ADM-02/DAT-08, ADM-04, ADM-07, ADM-08, ADM-10, ADM-12, ADM-13, LEAD-01, LEAD-02 | 3e857e3 (v28) |
| QUEUE | QUA-03/USR-09, USR-11, USR-12, DAT-06, QUA-05 | b94078d |
| REQIN | INP-03, INP-10, INP-11, INP-12, INP-13, DAT-01, DAT-03, USR-04 | 0f57c60 (v29) |
| MAIL | QUA-01/INT-01, QUA-02, INT-04, INT-06, QUA-10, INT-08, INT-10, INT-12, JOB-02, JOB-05, USR-14 | f474efc (v30) |
| VENDORS | QUA-04/ADM-03, USR-01, ADM-08 (UI side), the GSTIN and vendor-email checks | be4f46b |
| ADMFORM | ADM-05, ADM-06, ADM-11, ADM-14/INT-11, INP-06 | cd81c0d |
| RECOV | QUA-09/USR-08/PERF-05, PERF-04, PERF-11 (recoverables part) | 9b1a93a (v31) |
| CAPS | INP-01, ADM-01/INT-05, INP-04, INP-05 | 46aec25 (v32) |
| DUPINV | QUA-06/INP-02, QUA-07, QUA-08/PERF-01, USR-13, PERF-09 | 90a68c1 (v33) |
| ELIGIBLE | ACC-01, ACC-02, ACC-03 | 4eb15d8 |
| FLOW | USR-02, USR-03, USR-05, USR-06, USR-07 | b1a7823 (v34) |
| NOJS | USR-10 | 9981942 |
| LISTS | PERF-02, PERF-03, PERF-08, PERF-10, USR-15, QUA-12, QUA-11/INP-09 | 65484c9 |

All 77 real findings were fixed. The reviewers sent 13 of the 15 tasks back at least once. Issues they caught before merge include:
- a send-back that cleared only some verbal columns, which let ₹9 lakh count as approved;
- a restore that went ahead on a permission error;
- sign-in that locked out stored emails containing an invisible character, and new users that could duplicate them;
- part headers that got round the form-size cap;
- stale forms coming back with the old amount or a ticked verbal check, one click from a decision the user never saw;
- a stale edit overwriting another person's change, such as a reassigned approver;
- refusals that redrew a screen for someone without view rights;
- a load-test seed that never wrote the new invoice key;
- an export cut off mid-way that looked complete to clients that don't take gzip;
- actions with no non-JS path: reservation reassign, extra deduction lines and statutory split lines.

The reviewers and implementers also found and fixed:
- an inactive requester's initials failing colour contrast;
- a no-JS user edit that silently cleared the default approver;
- the Mark urgent fields hidden without JavaScript.

### Carried over
- **Bulk p95 at 40 users** is 1,138 ms against a 1 s target. The two causes are the full requests CSV export (3.5 s for 150k rows, unbounded by design and streamed; it took 19 s in round 1) and the 12-month reports (1.1–1.3 s).
- **`/months`** takes about 190 ms idle and 2 s at 40 users. A running per-month total would need a second copy of the spend rule; decide this in round 3 using these numbers.
- **Search is still a full scan.** Request search p95 is 1.7 s at 40 users, and `/vendors` search 1.3 s. A full-text index is a design decision.
- **Admin's empty vendor-invoice form** takes 152 ms, against 11 ms for other forms (noted by DUPINV).
- **The logo URL inside `fervid-ds.css`** is not fingerprinted, so it is revalidated on each use.
- **Before any deploy:** check QA and prod for names over 120 characters. Also check that production does not set `FERVID_REQUEST_LIMIT_PER_USER`, which the tests raise.

### Round 2 close

**Checks on main:** the last merge (65484c9) has the same tree that LISTS passed through the full gate: vet, test, race (no data race), typecheck, e2e (258 passed) and all nine audit areas green. A stress run then ran the concurrency tests three times under the race detector (`-race -count=3`, store, app and notify): all passed, with no data race.

**Load** (main 65484c9, the hunt's 150k seed, quiet machine at load 3.3):

| Users | Pages p50 / p95 | Writes p95 | Bulk p95 | Errors | Result |
|---:|---|---:|---:|---:|---|
| 10 | 8 / 95 ms | 8 ms | 125 ms | 0% | all targets met |
| 25 | 9 / 109 ms | 9 ms | 211 ms | 0% | all targets met |
| 40 | 19 / 251 ms | 12 ms | 1,138 ms | 0% | bulk p95 misses |

Pages at 40 users now meet the target: p95 is 251 ms, against 2,499 ms at hunt time and 2,737 ms at round 1 close. Throughput is about 77 requests/s, against about 40 in round 1.

**Count for the stop rule:** round 2 had 77 real findings, against 33 in round 1. Round 3 is the first round where the stop rule applies.

**Lessons:** written to the repo's `CLAUDE.md`:
- refusal sentences in audit specs;
- the race time limit and other projects' load;
- two tasks building the same feature;
- static fingerprints read at startup.

## Round 3

Main at 3cbdf11, after round 2. Nine fresh hunters worked without round 2's findings, and every finding was reproduced. Raw reports: `.work/bughunt/r3/<AREA>.md`. Repro scripts are in each hunter's worktree (`.work/r3-<AREA>/`).

Status: closed. Both batches merged to main; round 4 runs (criticals found).

### Triage

| Area | Critical | High | Medium | Low |
|---|---|---|---|---|
| ACC | 0 | 1 | 1 | 0 |
| INP | 0 | 1 | 4 | 6 |
| DAT | 0 | 1 | 3 | 3 |
| INT | 0 | 1 | 2 | 9 |
| JOB | 0 | 0 | 5 | 4 |
| USR | 0 | 0 | 6 | 7 |
| ADM | 0 | 0 | 4 | 11 |
| QUA | 0 | 0 | 3 | 3 |
| PERF | 0 | 1 | 5 | 2 |
| **Raw** | **0** | **5** | **33** | **45** |

That is 83 raw findings. Eight duplicates were merged, keeping the primary id:
- DAT-04 = ADM-02 (approval blocked by the needed-by month's lock)
- JOB-06 = INT-07 (stale reservation fixed at 24 h)
- JOB-08 = INT-04 (reset email sent after its link expired)
- ADM-09 = INT-08 = INP-09 (unchecked Configuration selects; INP-09's prefix part folds into ADM-08)
- ADM-07 = INP-06 (user emails not checked as addresses)
- INP-03 = ADM-14 (vendor-name twins)
- INT-03 = USR-12 (verbal-approval tab and notice under Accounts review)

Two severities were raised:
- **ACC-01, high to critical.** A non-admin holding `notification:edit` can point password-reset links at their own host and take over the Admin account. The brief counts a security breach as critical.
- **INT-01, high to critical.** A restore from a backup copy that has no `attachments/` folder deletes every live attachment and keeps no old copy. That is data loss with no recovery.

**Unique findings: 75** (2 critical, 3 high, 32 medium, 38 low). Round 2 had 77 (1, 6, 38, 32).
- Counting critical, high and medium, as the stop rule does: 37 against 45, which is 18% fewer.
- Round 3 has criticals, so the stop rule does not apply and round 4 runs.

Load at hunt time (150k seed, on a machine shared with the other hunters):
- 10 users: pages p95 97 ms, bulk p95 130 ms. Passes.
- 25 users: pages p95 109 ms, bulk p95 294 ms. Passes.
- 40 users: pages p95 307 ms, bulk p95 1,494 ms. Fails on bulk.

### Rulings

- **R3-1 (ACC-01).** Only the built-in Admin can save mail settings: the SMTP fields, the base URL, the management list, and each rule's extra To/Cc recipients. A holder of `notification:edit` who is not an Admin can still turn events and in-app delivery on and off, and edit templates. Their save of a protected field is refused with a sentence. Reset links use `FERVID_BASE_URL` when it is set, and the stored base URL otherwise.
- **R3-2 (INT-01, INT-05).**
  - A restore refuses, before touching anything live, when the backup has no `attachments/` folder or a stored attachment has no file in the staged copy.
  - The old attachment folder is kept until the restore succeeds.
  - After a restore, outbox rows that were queued or sending are marked failed, so the admin retries or dismisses them on the Notifications screen. Nothing is resent by itself.
- **R3-3 (DAT-01).** The approver, or Accounts with `payment:settle`, can close a partly paid approved request with "Close: the balance will not be paid" and a reason of at least 10 characters. The request becomes `completed_partial`. The close is audited, it leaves every payable queue and total, and no payment is invented.
- **R3-4 (DAT-04).** Approval no longer checks the lock of the needed-by month; this applies to approve, verbal pay and record approval. A payment's month is its `paid_on`, and the payment-entry lock is unchanged.
- **R3-5 (ACC-02).** No one may reserve, be assigned or pay a request they raised or approved. This is the rule `payOnVerbal` already applies. The store refuses with a sentence, and the reservation and assignee pickers leave those people out.
- **R3-6 (QUA-02).** A payment's page, its attachments and audit rows need the payment scope to reach the payment (`PaymentScopeReaches`) as well as the request to be visible. That makes one rule with the ledger and the statutory register.
- **R3-7 (PERF-01).** The narrowed audit log applies its scope in SQL, with LIMIT/OFFSET and a SQL count.
- **R3-8 (PERF-02).** Predicates on `voided_at IS NULL` are written `+py.voided_at IS NULL`, so month queries read `idx_payments_paid_on`. Add an `EXPLAIN` test for each query.
- **R3-9 (JOB-03, JOB-04).**
  - The server refuses to start when the database's `user_version` is newer than the newest migration it knows.
  - `deploy.sh` polls the health check until a 25 s deadline. When it rolls back after the new binary has migrated, it restores the pre-deploy backup.
  - The deploy.sh change is reviewed by the user before the next deploy, and the agents never run it.
- **R3-10 (USR-01).** With Accounts review on, the assigned accountant can hold a `processing` request and the Accounts Manager can hold an `accounts_review` request, as accountants can hold an `approved` one with review off. The "ask the requester" flow is the same in both modes.
- **R3-11 (INP-01).** PDF validation is bounded: at most 32 MiB decoded per stream, 128 MiB decoded in total, and 10 s per file. Refused uploads count against a per-user limit of 20 refused uploads per hour, refused with a sentence.
- **R3-12 (DAT-02, DAT-03, DAT-06).** A field the form does not show keeps its stored value on save: urgency, urgency reason, verbal approval and counterparty. A save never clears a value it did not display.
- **R3-13 (QUA-01, ADM-01, ADM-03, ADM-05, ADM-13). Deactivation and role changes must not strand work.**
  - A role or grant change that would leave someone unable to decide or pay work they hold gets the same confirmation as a deactivation. That covers work in approval and in Accounts review.
  - Requests in Accounts review count as waiting on their approver.
  - A send-back to an approver who can no longer approve is refused, with a choice of a new approver.
  - The "someone can review" check counts only active users whose scope reaches the requests.
  - Deactivating a user doesn't require a usable default approver for them.
- **R3-14 (PERF-03). Search uses an FTS5 index**, kept up to date by triggers on each row written. It covers number, title, purpose, invoice, payee and requester name, and is used whenever the viewer's scope is wider than own. If the driver lacks FTS5, the task does one pass that gives both the counts and the first page, and reports that instead.
- **R3-15 (text).**
  - Invisible characters (Cf) and control or bidi characters never count as content and are stripped from single-line fields.
  - Every free-text writer has the 2,000-character reason limit or the 120-character name limit.
  - Passwords count characters, and any letter counts as a letter.
  - Vendor names get a normalised unique key, like `InvoiceKey`, with stored rows back-filled; the backfill lists collisions for the admin and does not merge them.
  - Statutory periods and due dates have a floor of 2000.
  - Attachment filenames are capped at 255 characters with bidi controls stripped.
  - Deduction lines are capped at 50.
- **R3-16 (notices).**
  - With Accounts review on, urgency reaches the Accounts Managers and the assignee.
  - The verbal-approval notice and tab go only to people who can act on them.
  - "Pay on verbal approval" is offered only when it can work.
  - The continue-partial path tells the Accounts Manager.
- **R3-17 (mail).**
  - Before sending, an email tied to a request state is dropped if the request has left that state. Retry all re-queues at most one copy per request and event.
  - Reset emails are dropped once their token has expired or been replaced.
  - Body lines are kept under 998 bytes, encoded as quoted-printable.
- **R3-18 (sessions).** An htmx request from a signed-out user gets `HX-Redirect` to the login page. A POST after the session ends shows "You were signed out, so your last change was not saved" and returns to the page it came from once the user signs in again.

**Rulings made during the fixes:**
- **R3-6a.** The requester and the approver of a request see each of its payments' summary: date, amount, mode, bank reference, and the partial-review card. The payment page, its proof and its audit rows still need the full payment rule. One SQL copy of that rule (`paymentRuleSQL`) now serves the ledger, the vendor Payments tab, the statutory register and its CSV, the deduction drill-down and the audit reader.
- **R3-15a.** ZWJ and ZWNJ (U+200C/U+200D) are kept in stored text, because they shape Malayalam, Devanagari, Kannada and Urdu words. They are ignored only when deciding whether text is blank and when building a name key. Migration v42 cleans stored payees and counterparties the same way, so recoverables rollups don't split.
- **R3-16a.** The assignee's own "assigned to you" notice, and a new holder's "handed to you", carry an URGENT marker. `request_urgent` is not fired again at assignment, so management is copied once.
- **PERF-05 left unfixed.** One ranged aggregate measured slower than the per-month grid loop on the 150k seed (130–162 ms CPU against 101–122 ms at 12 months). The only faster design is per-head running totals, which would be a second copy of the spend rule.

### Fixes

There were twenty tasks in two batches of ten. Each task was built test-first in its own worktree from the batch's integration branch and reviewed by a fresh reviewer, with revert checks. The lead merged each one into the batch branch with quick checks, then ran the full gate once per batch: vet, test, typecheck, e2e, the audit suite and race. Migrations v35–v42 were numbered at merge.

**Batch 1** (`r3/batch1`, merged to main as fb597f9):

| Task | Findings | Merge |
|---|---|---|
| JOBSAFE | JOB-03, JOB-04 | ef7010d |
| RESTORE | INT-01, INT-05 | e3e0e08 |
| LOCK | DAT-04 | 10ad472 |
| MAILSEC (critical) | ACC-01 | 75b9de7 |
| STRAND | QUA-01, ADM-01, ADM-03, ADM-05, ADM-13 | 4008c73 |
| LEDGERPERF | PERF-02, PERF-04 | 05321a3 (v35) |
| AUDITSCOPE | QUA-02, PERF-01 | f8af564 |
| ACCOUNTS (critical) | DAT-01, ACC-02, USR-01 | 1f3108e |
| PDF | INP-01 | 7ef5978 |
| FORMKEEP | DAT-02, DAT-03, DAT-06 | be3fb2e |

**Batch 2** (`r3/batch2`):

| Task | Findings | Merge |
|---|---|---|
| CONFIG | ADM-04, ADM-08, ADM-09/INT-08/INP-09, ADM-10, ADM-11, ADM-12, ADM-15 | ca7b669 |
| REMIND | JOB-01, JOB-06/INT-07, JOB-07, JOB-09 | 48421af (v40) |
| TEXT-A | INP-02, INP-10, INP-11, QUA-03 | 0dd9e5f (v42) |
| MAILQ | JOB-02, JOB-08/INT-04, INT-06 | c25d913 (v41) |
| SESSION | USR-03, USR-04, USR-11, USR-13 | 08428f2 |
| NOTICE | INT-02, INT-03/USR-12, INT-12, USR-02, DAT-05 | cd1ef30 (v37) |
| SEARCH | PERF-03, QUA-04, QUA-05, QUA-06 | c6837b3 (v38) |
| TEXT-B | INP-03/ADM-14, ADM-06, ADM-07/INP-06, INP-04, INP-05, INP-07, INP-08 | 52e2943 (v36) |
| SCREENS | QUA-02 completion, USR-05–USR-10, INT-09 | 9dc1f11 |
| PERF2 | PERF-06, PERF-07, PERF-08 (PERF-05 measured, left) | becfb9e (v39) |

Every finding except PERF-05 was fixed. Every task came back from review with at least one finding to fix before merge. Issues the reviewers caught include:
- stripping ZWJ/ZWNJ, which misspelt Malayalam, Hindi, Kannada and Urdu names in titles, payees and vendor names (TEXT-A and TEXT-B);
- an edit that only cleaned an old payee, which silently forgot the verbal approval;
- a search containing NUL that answered 500 once FTS was in front of it;
- the vendor Payments tab and the statutory register still showing payments and bank references the reader couldn't open;
- management copied two or three times on one urgent request, and three diverging copies of the pay-verbal rule;
- the error page's Go back linking to pages the user can't open;
- a PDF size check that a lying /Length, a NUL in the header or parallel uploads got round;
- a restore that pruned every backup after the clock moved back;
- an audit-spec helper that the paged users screen would have broken.

### Carried over
- **Before any deploy:**
  - Set `FERVID_BASE_URL` in production. Reset links use it.
  - Install `scripts/ops/fervid-budget-restore` at `/usr/local/sbin/fervid-budget-restore` (root, 0755), with a one-argument sudoers entry for the deploy user. `deploy.sh` refuses to proceed without it.
  - The user reviews the `deploy.sh` changes (R3-9).
  - Check names over 120 characters, `FERVID_REQUEST_LIMIT_PER_USER` and non-admin `notification:edit` holders on QA and prod.
- **v36 lists stored vendor-name twins in the audit log** (`name_clash`). After the deploy, an admin renames all but one of each.
- **PERF-05:** left as measured (see the rulings above).
- **A search that matches nearly every request** (for example "PR-") still takes about 1.1 s to count. Counting every match is unavoidable with this design.

### Round 3 close

**Checks on main:** batch 1 merged as fb597f9 and batch 2 as 64c18d9. Each merge was the tree its batch gate passed:

| Batch | vet/test | typecheck | e2e | audit | race |
|---|---|---|---|---|---|
| 1 | ok | ok | 258 passed | all nine areas green | no data race |
| 2 | ok | ok | 267 passed | all nine areas green | no data race |

In both runs a few HTTP tests timed out under parallel `-race`, and `TestR1VendListVendorsIsQuickOnALargeLedger` failed on timing. Each was re-run alone and passed. `internal/app` alone now takes 54 minutes under `-race`, so `make test-race` allows 90.

**Stress:** on main, the concurrency tests (claims, parallel and simultaneous writers, double submits) ran three times under the race detector (`-race -count=3`, store, app and notify): all passed, no data race.

**Load** (main 0702a36, the 150k seed, machine load 4.4 falling to 4.1):

| Users | Pages p50 / p95 | Writes p95 | Bulk p95 | Errors | Result |
|---:|---|---:|---:|---:|---|
| 10 | 8 / 40 ms | 8 ms | 119 ms | 0% | all targets met |
| 25 | 8 / 46 ms | 8 ms | 196 ms | 0% | all targets met |
| 40 | 11 / 83 ms | 9 ms | 331 ms | 0% | all targets met |

Against round 2 close, at 10 / 25 / 40 users:
- **Page p95** fell from 95 / 109 / 251 ms to 40 / 46 / 83 ms.
- **Bulk p95** fell from 125 / 211 / 1,138 ms to 119 / 196 / 331 ms. 40 users now meets the 1 s bulk target, which round 2 missed.
- **Throughput at 40 users** is 85 requests/s, against about 77 in round 2.

**Stop rule:** round 3 counted 37 critical, high and medium findings, against 45 in round 2, an 18% drop. It also had criticals (ACC-01 and INT-01), so round 4 runs.

**Lessons:** written to the repo's `CLAUDE.md`:
- joiners kept in stored text, and `CleanLine` / `IsBlank` / `NameKey`;
- the one home of the payment visibility rule and of the pay-on-verbal rule;
- NUL in FTS5 queries;
- race timeouts leave tests unchecked;
- workers never run the load test;
- event counts when two branches add notification events.

**Videos:** none for round 3. The user stopped demo videos on 2026-11-30, so there are no more per-round or per-change videos. The narration pipeline was switched to ElevenLabs (fd5046a) and stays in `tests/demo/` unused. The six earlier MP4s are kept in `output/demo-videos/`.

## Round 4

Main at 40d7da8, after round 3. Nine fresh hunters worked without the earlier rounds' findings, and every finding was reproduced. Raw reports are in `.work/bughunt/r4/<AREA>.md`. Repro scripts are in each hunter's worktree (`.work/r4-<AREA>/`).

Status: triaged; fixes running.

### Triage

| Area | Critical | High | Medium | Low |
|---|---|---|---|---|
| ACC | 0 | 1 | 1 | 1 |
| INP | 0 | 0 | 3 | 7 |
| DAT | 0 | 1 | 0 | 2 |
| INT | 0 | 0 | 3 | 3 |
| JOB | 0 | 0 | 2 | 3 |
| USR | 0 | 0 | 3 | 8 |
| ADM | 0 | 0 | 2 | 7 |
| QUA | 0 | 0 | 5 | 6 |
| PERF | 0 | 0 | 3 | 3 |
| **Raw** | **0** | **2** | **22** | **40** |

That is 64 raw findings. Two duplicates were merged, keeping the primary id:
- ADM-07 = QUA-09: the Monthly plans badge doesn't match the months the list shows as Open.
- INT-04 = JOB-05: the restore command on the Backups screen uses relative paths.

No severity was changed, and no finding was ruled "by design".

**Unique findings: 62** (0 critical, 2 high, 22 medium, 38 low).
- Counting critical, high and medium, as the stop rule does: 24 against round 3's 37, a 35% drop.
- The stop rule needs a drop of less than 15%, so round 5 runs.

Load at hunt time, on the 150k seed with a quiet machine (load 2.8): every target was met.

| Users | Page p95 | Bulk p95 |
|---:|---:|---:|
| 10 | 44 ms | 122 ms |
| 25 | 39 ms | 146 ms |
| 40 | 56 ms | 315 ms |

The slow spots are a search for a common word (PERF-01), and large reads queuing on the SQLite driver's single page-cache lock (PERF-02).

### Rulings

- **R4-1 (DAT-01, ACC-01). Separation of duties extends to everything after payment.** R3-5 stops anyone paying a request they raised or approved. The following now apply as well:
  - **Reassigning an approver** (`ReassignRequest`) refuses a new approver who:
    - recorded a payment on the request;
    - holds its reservation;
    - checked its verbal pay-out.
  - **Approver actions after payment** refuse an actor who recorded a payment on the request. This covers:
    - accepting a partial payment (`AcceptPartial`);
    - closing the balance (`CloseBalance`);
    - recording the approval (`RecordApproval`).
  - **Recovery events** on a recoverable (`recoveryAccessTx`) are refused for the person who raised it. For an employee advance, that person is also the payee.
  - Refusals are shown as sentences. The reassignment picker leaves these people out.
- **R4-2 (ACC-02). Sign-in from a known device is never locked out by other people's failures.**
  - A successful sign-in sets a signed "known device" cookie for that account.
  - When the global failure allowance is used up, an attempt carrying a valid known-device cookie for the email being tried still has its password checked. Every other attempt is refused as now.
  - The global allowance counts failed attempts only.
  - IPv6 clients are bucketed by /64.
  - Password-reset requests have their own allowance, so login failures can't use it up.
- **R4-3 (ADM-01). A stale form can't undo a newer change.**
  - These forms carry the row's revision:
    - users;
    - roles;
    - projects and heads (the Active flag);
    - vendors (the status).
  - A save from a form older than the stored row is refused with "This … changed since you opened it. Reload to see the change." The form is shown again with what the person typed.
  - The Configuration page is out of scope.
- **R4-4 (text and ranges).**
  - **Names compared with `NameKey` and checked with `IsBlank`:** recoverable categories, roles, user names, and new projects and heads created in the budget planner.
  - **`CleanLine`** cleans project names, head names and vendor display names.
  - **Role descriptions** are capped at 500 characters.
  - **These reasons and notes use `checkLength`**, with `MaxReasonRunes` and CRLF counted once:
    - the partial-settlement reason;
    - the Record-approval note;
    - the recovery note.
  - **Date ranges:**
    - Budget months run from 2000-01 to five years ahead.
    - A recoverable's expected return date runs from the request's date to five years ahead.
- **R4-5 (INP-01, INP-02, INP-10). Uploads accept what phones and scanners produce.**
  - Photos up to 50 megapixels are accepted.
  - The image is rotated by its EXIF Orientation tag before re-encoding.
  - It is scaled so its long side is at most 4096 px.
  - Above 50 MP, the refusal says so in its own sentence.
  - A PDF is accepted when `%%EOF` falls in its last 1 KiB.
- **R4-6 (JOB-01, JOB-02). Mail and reminders stay usable at scale.**
  - **Mail order.** The outbox sends password resets and urgent-request mail ahead of the rest. One pass sends at most 100 emails before it looks again for priority mail.
  - **In-app reminders.** A new reminder to the same person for the same request replaces their unread earlier one.
  - **Email reminders.** Each recipient gets one digest per pass, listing their requests.
  - **Cleanup.** Read notifications older than 180 days are deleted by the daily job.
  - **Bell count.** It stays under 20 ms for a user with 1,000 unread notifications.
- **R4-7 (INT-02, INT-03, INT-05). Mail settings can't silently produce broken mail.**
  - Notification links use `FERVID_BASE_URL` when it is set, as reset links do.
  - The From header is built with `mail.Address`, so any display name is quoted correctly.
  - Reset by email is offered only when the saved host passes the operator allowlist.
  - The rules screen warns when it doesn't.
- **R4-8 (PERF-01, PERF-02). Search and large reads.**
  - A search page comes back within 300 ms alone on the 150k seed, whatever the term. Counts may be capped and shown as "1,000+".
  - Large reads are bounded by a small semaphore, or by the pool size, so that total throughput doesn't fall as concurrency rises.
  - Write p95 must not rise.
- **R4-9 (lists and pages).**
  - **Capped lists:** every list that can grow past a page gets a `LIMIT` and paging, or a cap with a stated total:
    - the TDS/TCS drill-down, with group totals kept and lines capped at 200 plus a CSV;
    - the notification centre;
    - the payment picker, with takeable requests first and an "N more, search to narrow" hint.
  - **Stale offsets** land on the last page.
  - **Badges** equal their lists, for the Monthly plans badge and "Concerns to answer".
  - **Exports** follow the screen they're offered on. The Approvals export carries the tab and the "routed to me" filter.
- **R4-10 (QUA-02). Vendor totals follow `paymentRuleSQL`.** A reader whose payment rule doesn't reach every payment sees only what it does reach, as on the vendor's Payments tab.
- **R4-11 (QUA-03). A split statutory request shows every project line, with its amount and a budget hint per head,** on the request page and on Accounts review.
- **R4-12 (USR-03). A held request shows "On hold" wherever "Approved — awaiting payment" would appear.** This is what the manual already says.
- **R4-13 (JOB-04). Accounts Managers aren't copied on stale-reservation reminders while a request is on hold.** This matches the Configuration note.
- **R4-14 (JOB-03, INT-04). Backups.**
  - The automatic daily backup takes a lock file in the backup folder.
  - The restore command on the Backups screen uses absolute paths.
  - `--restore` doesn't create data folders. It refuses when the target database doesn't exist.

### Fixes

The fixes run as one rolling wave: up to 10 tasks at a time, each in its own worktree, and the next task starts as soon as one hands in. Each task owns its files, so tasks don't collide. The lead merges each approved task into `r4/fixes`, one at a time with quick checks. The full gate runs once at the end, including a single race run. The tasks and their files are in `.work/bughunt/r4-fix-common.md`.

All fifteen tasks merged into `r4/fixes`, which merged to main as 5190cbc. Migrations are v44, v45, v47 and v48; `migrate()` allows gaps, so 43 and 46 are unused.

| Task | Findings | Merge |
|---|---|---|
| REQPAGE | QUA-03, DAT-02, DAT-03, USR-04, USR-08, INP-08 | 2b1e253 |
| STALE | ADM-01, ADM-05, ADM-06 | c468d70 |
| RECOV | PERF-06, QUA-04, INT-06 | 3ece00c |
| LOGIN | ACC-02 | 0fe36c7, test follow-up 22e7df7 |
| MAIL | JOB-01 (mail order), INT-02, INT-03, INT-05 | 1fad7e2 (v44) |
| NOTIF | JOB-02, JOB-04, QUA-06, USR-09 | dd993dd (v45) |
| SOD (high) | DAT-01, ACC-01, ACC-03, INP-04 (record-approval note), INP-05 | 3bc0d2f |
| SEARCH | PERF-01, PERF-02, QUA-07, INT-01 | 9672359 |
| VENDOR | QUA-01, QUA-02, ADM-02 | 0047522 |
| PAYSCREEN | USR-01, USR-02, USR-06, USR-07, USR-10, QUA-05, INP-04 (partial reason) | ba617b8 (v48) |
| DASH | USR-03, USR-05, QUA-08, QUA-10, USR-11 | 64df68a |
| TEXT | ADM-03, ADM-04, ADM-08, ADM-09, INP-03, INP-06, INP-07, INP-09 | a41227a |
| PERFQ | PERF-03, PERF-04, PERF-05, ADM-07 (= QUA-09), QUA-11 | 0d30e00 (v47) |
| UPLOAD | INP-01, INP-02, INP-10 | 0d7548a |
| BACKUP | JOB-03, INT-04 (= JOB-05) | 0d74c75 |

Every finding was fixed; PERF-05's page size of 12 is recorded as a known limit. Issues the reviewers caught before merge include:
- a new audit index (`entity_type, created_at`) that the planner preferred for every one-record history, walking the whole entity type: about 0 ms became 200 ms per lookup on a 600k-row log. The fix is a three-column index with a plan test for each history query shape;
- image uploads that still decoded to 780 MiB from a 573 KiB file, through four rounds of one-cap-per-format (16-bit PNG, then CMYK, interlaced, progressive). The fix is one estimate of decode memory from the header against a 300 MiB budget, with each test probe asserting estimate ≥ measured peak;
- a fixed interlace-byte offset that a chunk before IHDR got round;
- the payer still offered "Close: the balance will not be paid" and still able to accept a cancellation;
- a stale-offset search that re-counted every match instead of a bounded count;
- audit specs and Go fixtures with fixed return dates that the new return-date range would have failed as the dates passed;
- a dashboard count built from a copy of its list's rule.

One break showed up only after merging: LOGIN's reset-throttle test saved `localhost` as the SMTP host, which MAIL's allowlist now refuses, so no mail was queued and the throttle check passed without testing anything. The quick checks after the MAIL merge ran a `-run` subset of `internal/app` that didn't include it. From then on each merge ran the whole Go suite.

### Carried over
- **Before any deploy**, in addition to round 3's list:
  - Check the QA site's `FERVID_BACKUP_DIR` is an absolute path. Its releases each run from their own folder, so a relative path would give an old and a new process different backup folders, and the daily-backup lock couldn't stop two backups.
  - Consider setting `GOMEMLIMIT` in production. The upload estimate bounds live memory; at the default GOGC the heap can briefly reach about twice that.
- **Crowded-key DoS on sign-in** (a flood of failures from one network can use up the crowded known-device slots) is accepted as a known gap.
- **`tests/dataset/plan.ts`** fills past return and needed-by dates. It isn't in any gate.
- Wrap the other heavy pages in `heavyRead`, as search now is.

### Round 4 close

**Checks** on `r4/fixes` 0d74c75, the tree merged to main:

| vet/test | typecheck | e2e | audit | race |
|---|---|---|---|---|
| ok | ok | 273 passed, 0 failed | 582 passed, 0 failed, all nine areas | ok, no data race (`internal/app` 60 min) |

**Stress:** on main, the concurrency tests (claims, parallel and simultaneous writers, double submits) ran three times under the race detector (`-race -count=3`, store, app and notify): all passed, no data race.

**Load** (main 5190cbc, the 150k seed, machine load 7.3 falling):

| Users | Pages p50 / p95 | Writes p95 | Bulk p95 | Errors | Result |
|---:|---|---:|---:|---:|---|
| 10 | 10 / 46 ms | 10 ms | 142 ms | 0% | all targets met |
| 25 | 8 / 40 ms | 9 ms | 128 ms | 0% | all targets met |
| 40 | 9 / 47 ms | 10 ms | 187 ms | 0% | all targets met |

Against round 3 close, at 10 / 25 / 40 users:
- **Page p95** is 46 / 40 / 47 ms, against 40 / 46 / 83 ms. 40 users improved most.
- **Bulk p95** is 142 / 128 / 187 ms, against 119 / 196 / 331 ms.
- **Throughput at 40 users** is 86 requests/s, against 85.
- The machine was busier than in round 3 (load 7.3 against 4.4).

**Stop rule:** round 4 had no criticals, but real findings fell from 37 to 24 (−35%), more than 15%, so round 5 runs. It is the last round allowed.

## Round 5

Main at 4e6e374, after round 4. Nine fresh hunters worked without the earlier rounds' findings, and every finding was reproduced. Raw reports are in `.work/bughunt/r5/<AREA>.md`.

Status: fixed and merged to main (6e4b783). This is the last round the loop allows.

### Triage

| Area | Critical | High | Medium | Low |
|---|---|---|---|---|
| ACC | 0 | 0 | 2 | 1 |
| INP | 0 | 0 | 3 | 3 |
| DAT | 0 | 1 | 2 | 1 |
| INT | 0 | 0 | 2 | 6 |
| JOB | 0 | 1 | 1 | 3 |
| USR | 0 | 0 | 2 | 2 |
| ADM | 0 | 0 | 3 | 5 |
| QUA | 0 | 1 | 2 | 2 |
| PERF | 0 | 0 | 1 | 4 |
| **Raw** | **0** | **3** | **18** | **27** |

That is 48 raw findings. Three duplicates were merged, keeping the primary id:
- INT-01 = INP-02: the deduction-lines CSV writes formulas unescaped.
- INT-04 = JOB-05: a restore accepts a backup from a newer build.
- INP-03 ⊇ ADM-05: names and descriptions keep control and bidi characters (INP-03 stays medium).

No severity was changed, and no finding was ruled "by design".

**Unique findings: 45** (0 critical, 3 high, 17 medium, 25 low).
- Counting critical, high and medium: 20 against round 4's 24, a 17% drop. The stop rule would let a sixth round run, but five rounds is the maximum, so this round is the last.

Load at hunt time, 40 users: page p95 51 ms, bulk p95 203 ms. PERF-01 found that `pread` per page is 60% of server CPU at 40 users.

### Rulings

- **R5-1 (ACC-01, DAT-01, DAT-03, DAT-04). Separation of duties, the remaining gaps.**
  - Neither the raiser nor the approver of a request may lift Accounts' hold on it, or reassign its reservation, as the actor.
  - "Paid earlier on verbal approval" (B4) uses `MayPayVerbal`, on the form and in the store. The verbal day must be on or before the approval day.
  - One handler set (`paymentHandlersQ` in `store/separation.go`) is checked by close balance, accept partial, accept cancellation and record approval.
  - A "Balance adjustment" recovery event is refused for anyone who handled the money; "Money returned" stays allowed.
  - Screens name the person who actually made each decision, from the audit trail, not the current approver.
- **R5-2 (DAT-02). Recovery forms carry the outstanding balance seen at form open.** A save whose balance has changed since is refused with "This recoverable changed since you opened it. Reload to see the change.", as payments already are.
- **R5-3 (QUA-01). A payment edit on a retired head keeps the stored head**, shown and marked retired, exactly as the request edit form does. It is never silently swapped.
- **R5-4 (JOB-01, INT-02, INT-07, QUA-03). Mail.**
  - "Retry all" finishes in under a second at about 6,000 failed emails and never holds a long write lock (batch it).
  - At send time, recipients are re-checked with the rule used at queueing; mail to a deactivated person is dropped with a reason.
  - The reset email uses `FromHeader`.
  - The per-address reset throttle is keyed on the resolved user id, or else the normalised email.
- **R5-5 (JOB-02, JOB-03, INT-05, INT-06, INP-05 rule sheet). Notifications.**
  - One digest per address per reminder pass, whatever the batch size.
  - Reservations on hold are not reminded.
  - "Goes to" is built from the rule's audience switches.
  - `{{status}}` gives the status label, not the code.
  - The manual says 33 events. The rule-sheet refusal is a sentence.
- **R5-6 (QUA-02, ACC-02, PERF-05). Audit and history.**
  - The request thread filters comment, attachment and concern rows in SQL before the limit, with an id tie-break.
  - `mail_outbox` audit rows with a request id follow the request audit rule (`CanViewRequest`).
  - The failed-mail list blanks the subject and request of rows the reader can't see.
  - The actor filter uses an index (v51).
- **R5-7 (ACC-03, INP-06). Access and paging.** Attachment download requires `CanViewRequest`. An offset past the end shows the last page, on every paged list.
- **R5-8 (USR-01..04, PERF-02, PERF-03). Work queue.**
  - The request page offers Record payment / Resume and Release to the holder or assignee.
  - "Needs me" counts what "Waiting on you" shows (badge = list).
  - The Accounts home gets "Replies to read" for answered holds.
  - The manual describes the badges correctly.
  - The "To approve" and urgent-review badge predicates are index-friendly.
- **R5-9 (INT-01, PERF-04). Statutory reports.** The deductions CSV uses `csvText`. The register gets SQL paging, counts and totals, with the period filter in SQL.
- **R5-10 (ADM-01, ADM-02, INP-03 budget lines). Budgets.**
  - A save that changes nothing writes nothing.
  - A retired head's budget in an unlocked future month can be set to zero; the retire confirmation mentions future budgets.
  - Budget-line descriptions use `CleanLine`.
- **R5-11 (ADM-03, ADM-04, ADM-06..08, INP-03, ADM-05, QUA-05). Admin.**
  - User names that collide by `NameKey` are refused on create and rename. Migration v50 lists existing twins in its log only; it changes no row.
  - User and role names and descriptions, recoverable categories and statutory categories use `CleanLine` (keeping ZWJ/ZWNJ).
  - A save that changes nothing writes no audit row.
  - Role delete refusals are sentences on the roles screen; an unknown `?role=` is 404.
  - The admin manual matches the screens.
  - A vendor's stored TDS section is shown and kept; a section no longer offered is shown, then refused on the next save.
- **R5-12 (INP-01, INP-04). Text.** `CleanToken` strips Cc characters, and migration v49 back-fills `invoice_key`. `IsBlank` treats filler characters (Hangul filler, Braille blank and similar) as blank.
- **R5-13 (INT-03, INT-04, INT-08, JOB-04). Backups.**
  - A restore keeps the replaced database and attachments as `.restore-old-<stamp>` and prints where.
  - A backup with a newer schema than the build is refused before anything is touched.
  - The Backups screen shows the backup folder as an absolute path.
  - Start-up refuses a backup folder inside the attachment folder, or the reverse.
- **R5-14 (PERF-01). SQLite memory-maps the database** (`mmap_size` 1 GiB in the DSN). Verified at close by the load test.

### Tasks

| Task | Findings | Migration |
|---|---|---|
| SOD5 | ACC-01, DAT-01, DAT-03, DAT-04 (non-recovery) | — |
| RECOV5 | DAT-02, DAT-04 (adjustment), INP-05 (recovery form), INP-03 (recovery reference) | — |
| PAYEDIT | QUA-01, QUA-04 | — |
| MAIL5 | JOB-01, INT-02, INT-07, QUA-03 | — |
| NOTIF5 | JOB-02, JOB-03, INT-05, INT-06, INP-05 (rule sheet) | — |
| AUDIT5 | QUA-02, ACC-02, PERF-05 | v51 |
| WORKQ | USR-01..04, PERF-02, PERF-03 | — |
| TEXT5 | INP-01, INP-04 | v49 |
| ADMIN5 | ADM-03..08, INP-03 (users, roles, categories), QUA-05 | v50 |
| BACKUP5 | INT-03, INT-04, INT-08, JOB-04 | — |
| STATREP | INT-01, PERF-04 | — |
| BUDGET5 | ADM-01, ADM-02, INP-03 (budget lines) | — |
| ACCESS5 | ACC-03, INP-06 | — |
| PERFDB | PERF-01 | — |

### Fixes

Same shape as round 4: one rolling wave of up to 10 tasks, each in its own worktree with its files named at triage, and a fresh reviewer per task. The lead merged each approved task into `r5/fixes` one at a time and ran the whole Go suite after each merge (PERFDB, a one-line DSN change, and WORKQ shared one run). Migrations are v49 (TEXT5), v50 (ADMIN5), v51 (AUDIT5) and v52 (WORKQ); three merges collided in `migrations.go`, and the lead kept the entries in version order.

All fourteen tasks merged into `r5/fixes`.

| Task | Findings | Merge |
|---|---|---|
| PAYEDIT | QUA-01, QUA-04 | da4c754 |
| RECOV5 | DAT-02, DAT-04 (adjustment), INP-05 (recovery form), INP-03 (recovery reference) | 0b65d05 |
| TEXT5 | INP-01, INP-04 | cdb83c7 (v49) |
| BACKUP5 | INT-03, INT-04 (= JOB-05), INT-08, JOB-04 | 4468f55 |
| ADMIN5 | ADM-03..08, INP-03 (users, roles, categories), QUA-05 | bf6be81 (v50) |
| PERFDB | PERF-01 | b3bb23b |
| WORKQ | USR-01..04, PERF-02, PERF-03 | 9e9eb3f (v52) |
| STATREP | INT-01 (= INP-02), PERF-04 | 65ca80a |
| AUDIT5 | QUA-02, ACC-02, PERF-05 | f29afbc (v51) |
| NOTIF5 | JOB-02, JOB-03, INT-05, INT-06, INP-05 (rule sheet) | 99c69ac |
| MAIL5 (high) | JOB-01, INT-02, INT-07, QUA-03 | c43e6c5 |
| ACCESS5 | ACC-03, INP-06 | 3b62186 |
| BUDGET5 | ADM-01, ADM-02, INP-03 (budget lines) | 2c3e610 |
| SOD5 (high) | ACC-01, DAT-01, DAT-03, DAT-04 | db795d5 |

Every finding was fixed. Rulings added during the fixes:
- **R5-1 widened:** "approved" means anyone who ever approved the request: `approved_by`, the actors of `approve` and `record_approval` audit rows, and whoever gave the verbal approval. This also widens R3-5's "no paying your own". The raiser or an approver may not release a reservation someone else holds, nor send back a held request. `PastApprovers` is loaded only where a separation decision is made, never per list row.
- **R5-5:** history is written per batch for every reminder, including email-only ones, as not emailed; the flag is set only after the end-of-pass queue. "Goes to" names the management copy on approvals and approved urgent requests.
- **R5-10:** future budgets also trigger the retire confirmation, which lists the unlocked months and counts locked ones apart.
- **R5-12:** `CleanToken` strips filler characters as well as controls.

Issues the reviewers caught before merge include:
- Retry all decided which failed emails were copies from one snapshot, so a single retry or dismiss by another admin during it could queue a second copy or drop the only one. The fix is a failed-mail generation counter checked by every batch, with a bound of three re-plans so a burst of give-ups can't starve it.
- An approver whose approval was later moved stopped counting as the approver, reopening hold, reassign and pay for them; and release was a second way to take a reservation off someone.
- An email-only reminder pass that crashed lost the whole pass's history.
- A request-thread change that silently dropped comments from three history panels.
- `json_extract` on a malformed mail audit row breaking `/audit` for every scoped reader.
- Restore checking the wrong names for kept `-wal`/`-shm` files, accepting an empty backup, and opening the backup read-write.
- A list of 72 plan shapes that a narrow plan test didn't guard; the final test compares 334 shapes with and without the new index.

One reviewer finding was a false positive: audit specs said to have the admin raise requests it then held. Their wrappers raise with a separate Requester and approve with `ensureApprover`; a stale spec comment misled the reviewer. The lead checked the wrappers before ruling.

### Carried over
- The recovery note (multi-line) still keeps control characters; it needs a cleaner that keeps line breaks.
- The verbal-to-record rule is still written in four places (`approvalToRecordSQL`, `catalog.go`, `reminders.go`, `Request.ApprovalToRecord`).
- An attachment-only user gets 409, not 404, on `/requests/{id}/reservation`, which tells them the request exists.
- Two edge cases in Needs me: an approver who lost `approval:approve`, or a requester who is also the approver, still sees their unrecorded verbal approvals.
- "Goes to" can't express audiences narrowed by the request's state at send time; the manual says so.
- After an upgrade, a device cookie for an email stored with a filler character stops matching once.

### Gate

On `r5/fixes` at db795d5, logs in `.work/bughunt/r5-gate/`:
- `make vet test`: all 8 packages ok.
- `npm run typecheck`: ok.
- e2e: 273 passed, 0 failed.
- `make test-audit`: 582 passed, 0 failed, all 9 areas (run while the race suite was still going; no flakes).
- `make test-race`: every package ok, 0 DATA RACE (`internal/app` 3,767 s).

### Round 5 close

- **Stress** (`go test -race -count=3 -run 'Concurren|Parallel|Race|Stress|Twice|Double|Claim|Simultan|Both'` on store, app and notify): all ok, 0 DATA RACE.
- **Load** on the 150k seed, 60 s per level. Another session's tutorial recording was running; machine load was about 5 (round 4 closed at 7.3). All targets met, 0 errors.

| Users | Pages p50/p95 | Bulk p95 | Writes p95 | Round 4 pages p95 / bulk p95 |
|---:|---|---:|---:|---|
| 10 | 5/30 ms | 102 ms | 10 ms | 46 / 142 ms |
| 25 | 5/27 ms | 106 ms | 10 ms | 40 / 128 ms |
| 40 | 5/29 ms | 112 ms | 10 ms | 47 / 187 ms |

  Throughput at 40 users was 87.7 requests/s. Pages fell by about 40% and bulk reads by about 40% at 40 users, mostly from memory-mapped reads (PERFDB). Bulk p99 is about 1.6 s at every level: a few whole-history exports, unchanged in kind from round 4.

**The loop ends here:** five rounds is the maximum. Real findings by round: 33, 45, 37, 24, 20. Page p95 at 40 users: 2,737, 251, 83, 47, 29 ms.

**Production note:** after round 5, the user chose to run the app without email, alongside their email-based approvals, until switch-over. A follow-up change makes the app queue no email while no mail server is set up.

**Re-timed after the close** (150k seed, store level, 5 warm runs; machine load 5–8; details in `.work/retime/`):
- **Search for a common word** ("requester", 142k trigram matches): median 279–293 ms, against round 4's 0.7–1.1 s for "Invoice"/"PR". "Invoice" now takes 137 ms and "PR" 4 ms. Each of a page's three statements rebuilds the full match list before its LIMIT, so a commoner word could pass 300 ms. A shared match list is the next step if it matters.
- **Reminder pass** (4,285 due): median 3.7 s, about the same as earlier rounds. 73% of CPU is SQLite locking from many small per-request transactions in `deliver`; grouping them would be the next step. It runs hourly, so this is not urgent.
