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

Status: fixing (wave 1, ten tasks).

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
