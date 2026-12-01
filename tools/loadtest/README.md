# Local load-test harness

Two Go programs and one script for measuring Fervid Budget under production-like
volume on your own machine. Nothing here talks to a remote host, reads or
writes `data/`, or uses ports 8080, 8081, 18555 or 18931.

| piece | what it does |
|---|---|
| `tools/loadtest/seed` | creates a **new** SQLite file through `internal/store` (so every migration, default role and setting is the app's own), then bulk-inserts ~150,000 requests over 24 months across 40 projects / 300 heads, ~130,000 payments (some in installments), ~1,900 active vendors, 200 users, budgets for every head and month, ~700,000 audit rows, ~80,000 notifications (the last 120 days) and ~7,500 comments. Statuses, approved amounts, reservations (`processing_by`), payments and request numbers are kept consistent with what the app's own transitions produce. Refuses an existing path and any path under a `data/` directory. |
| `tools/loadtest/run` | load generator (standard library only). Signs in N virtual users, then runs a role-specific mix for a duration and writes `summary.json`, `summary.md` and `errors.log`. |
| `scripts/loadtest.sh` | seed (if missing) → build and start a private server → 10/25/40-user runs → stop that server by its PID → one pass/fail table. |

## One command

```sh
./scripts/loadtest.sh
```

Settings are environment variables: `LOADTEST_PORT` (18900), `LOADTEST_USERS`
(`"10 25 40"`), `LOADTEST_DURATION` (`60s`), `LOADTEST_THINK` (`500ms`),
`LOADTEST_DB` (`.work/loadtest/seed/loadtest.db`), `LOADTEST_KEEP_DB=1` to keep
the per-run database copy. Example: `LOADTEST_USERS="40" LOADTEST_DURATION=5m ./scripts/loadtest.sh`.

## Step by step

Run everything from the repository root (the server serves `/static` relative
to its working directory).

```sh
# 1. Build
mkdir -p .work/loadtest/bin
go build -o .work/loadtest/bin/fervid-server ./cmd/server
go build -o .work/loadtest/bin/loadtest-seed ./tools/loadtest/seed
go build -o .work/loadtest/bin/loadtest-run  ./tools/loadtest/run

# 2. Seed (about 15 s, ~310 MB). Writes loadtest.db and
#    loadtest.db.credentials.json (mode 0600; passwords are never printed).
mkdir -p .work/loadtest/seed
.work/loadtest/bin/loadtest-seed -db .work/loadtest/seed/loadtest.db
#    Optional flags: -requests -projects -heads -vendors -users -months -seed

# 3. Start the server on a spare port against a copy of the seed.
OUT=.work/loadtest/$(date +%Y%m%d-%H%M%S); mkdir -p "$OUT"
cp .work/loadtest/seed/loadtest.db "$OUT/fervid-loadtest.db"
env -u FERVID_SMTP_PASSWORD -u FERVID_SMTP_ALLOWED_HOSTS \
  FERVID_ADDR=127.0.0.1:18900 \
  FERVID_DB="$OUT/fervid-loadtest.db" \
  FERVID_ATTACHMENT_DIR="$OUT/attachments" \
  FERVID_BACKUP_DIR="$OUT/backups" \
  FERVID_BACKUP_HOUR=23 \
  FERVID_SECURE_COOKIES=false \
  FERVID_SESSION_KEY="$(openssl rand -hex 32)" \
  FERVID_LOGIN_LIMIT_PER_IP=10000 FERVID_LOGIN_LIMIT_GLOBAL=10000 FERVID_LOGIN_LIMIT_PER_ACCOUNT=10000 \
  .work/loadtest/bin/fervid-server >"$OUT/server.log" 2>&1 &
echo $! > "$OUT/server.pid"

# 4. Run at 10, 25 and 40 users
for n in 10 25 40; do
  .work/loadtest/bin/loadtest-run -base http://127.0.0.1:18900 -users $n -duration 60s \
    -creds .work/loadtest/seed/loadtest.db.credentials.json -out "$OUT/u$n"
done
.work/loadtest/bin/loadtest-run -compare "$OUT/u10" "$OUT/u25" "$OUT/u40"

# 5. Stop the server you started — by its PID only
kill -TERM "$(cat "$OUT/server.pid")"
```

Why these settings (all from `internal/config/config.go`):

- **Email off**: `FERVID_SMTP_ALLOWED_HOSTS` empty means the mailer sends to no
  host; `FERVID_SMTP_PASSWORD` is unset. The seeded database has no SMTP host.
- `FERVID_SECURE_COOKIES=false`: plain HTTP on localhost, so the session and
  CSRF cookies are sent back.
- Login limits raised: every virtual user signs in from 127.0.0.1, and the
  default is 30 sign-ins per minute per address.
- `FERVID_BACKUP_HOUR=23` and a private `FERVID_BACKUP_DIR`: the server makes
  its daily backup at start-up once the local hour has passed, which would
  copy the 300 MB database in the middle of a run. There is no switch to turn
  the scheduler off, so it is pushed to 23:00 (a run started after 23:00 still
  backs up once, into `$OUT/backups`).
- The reminder job also runs at start-up; the seed stamps `reminder_last_sent`
  on old pending/processing requests so it has nothing to send.

## What a virtual user does

The users are split ~50% Requester, ~22% Manager, ~20% Accounts, at least one
Admin, taken from the credentials file. Each waits `-think` (0.5–1.5×) between
steps and makes at most one write per `-write-gap` (4 s).

- **Requester**: dashboard, own request list (tabs, search, pagination,
  filters), request detail, notifications, new-request form, **raise a
  request** (vendor invoice with a unique invoice number, or reimbursement,
  routed to a signed-in manager), own CSV export.
- **Manager**: dashboard, approvals queue, **approve** (reads the request page
  for its `revision` and amount, then posts), request list/search, variance
  grid, 12-month reports.
- **Accounts**: accounts queue tabs, **reserve and record a payment** (posts
  `record-payment`, reads the payment form for `submission_key` /
  `expected_paid` / amount, posts `/payments` as settled), payments register
  (month, search), grid, CSV exports (12-month YTD, a project's closed
  requests), 12-month reports.
- **Admin**: request list (all scope, search, deep pages), audit log, vendor
  search, budget months page, grid, payments register, reports, variance-grid
  CSV (`grid:export` is Admin-only in the default roles), request exports
  (open bucket, and occasionally everything — ~150,000 rows).

Sessions follow the app: `POST /login` sets the signed `fervid_session` and
`fervid_csrf` cookies; every POST sends the cookie's token as the `csrf` form
field plus a same-origin `Origin` header.

**Classes**: `pages` (every GET page, including the forms read before a
write), `writes` (create, approve, reserve, record payment), `bulk` (CSV
exports and 12-month report pages). A 409 is counted as a *conflict* (a race
the app refused cleanly, e.g. two accountants reserving the same request), not
an error; any other unexpected status is an error and is logged with the page
title and message in `errors.log`.

When the duration ends no new request starts, but requests already in flight
finish and are counted (up to `-grace`, default 30 s, after the end; one
still running then counts as an error), so the slowest requests are never
dropped. Percentiles use the nearest-rank definition.

## Results

`.work/loadtest/<timestamp>/`:

- `u10/`, `u25/`, `u40/` — `summary.md` (per-class count, p50/p95/p99/max,
  error rate, slowest 10 endpoints, every endpoint), `summary.json`, `errors.log`
- `summary.md` — the combined pass/fail table
- `server.log`, `server.pid`, `seed.log` (when it seeded)

Targets: pages p50 < 200 ms and p95 < 500 ms; writes p95 < 300 ms; bulk p95 <
1 s; errors < 1%.

Runs write a few hundred rows, so the script runs each invocation against a
fresh copy of the seed and deletes the copy afterwards. Delete
`.work/loadtest/seed/` to re-seed.
