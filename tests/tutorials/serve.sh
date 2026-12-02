#!/usr/bin/env bash
# Starts a recording server holding a brand-new, empty company: only the first
# administrator exists. Run from anywhere; it works from the repo root, because
# the app serves /static relative to the current directory.
#
#   tests/tutorials/serve.sh <port>
#
# Every start wipes output/tutorials/runtime/<port>/ and builds a fresh
# database there, so it never touches the e2e, audit or demo databases.
# `--seed` also makes three sample projects with heads and budgets; this script
# seeds once (with --backup, so the binary exits instead of serving), deletes
# that sample data and its audit rows, then serves WITHOUT --seed, which would
# otherwise put the samples back.
set -euo pipefail

port="${1:?usage: serve.sh <port>}"
repo="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$repo"

runtime="$repo/output/tutorials/runtime/$port"
bin="$repo/output/tutorials/bin/fervid-server-$port"
rm -rf "$runtime"
mkdir -p "$runtime/attachments" "$runtime/backups" "$(dirname "$bin")"
go build -o "$bin" ./cmd/server

# Values the viewer sees on screen; tests/tutorials/story.ts holds the same ones.
export FERVID_ADDR="127.0.0.1:$port"
export FERVID_DB="$runtime/fervid.db"
export FERVID_ATTACHMENT_DIR="$runtime/attachments"
export FERVID_BACKUP_DIR="$runtime/backups"
export FERVID_SESSION_KEY="fervid-tutorial-session-key"
export FERVID_SECURE_COOKIES=false
export FERVID_ADMIN_EMAIL="priya.sharma@sunriseinfra.example"
export FERVID_ADMIN_NAME="Priya Sharma"
export FERVID_ADMIN_PASSWORD="Sunrise@Start2026"
export FERVID_LOGIN_LIMIT_PER_IP=100000
export FERVID_LOGIN_LIMIT_GLOBAL=100000
export FERVID_LOGIN_LIMIT_PER_ACCOUNT=100000
export FERVID_REQUEST_LIMIT_PER_USER=100000
# What the installer would allow for Sunrise's mail server (video 7); the app
# refuses any SMTP host the operator has not listed.
export FERVID_SMTP_ALLOWED_HOSTS="smtp.sunriseinfra.example"
# The daily backup would add a "taken automatically" row mid-recording.
export FERVID_BACKUP_HOUR=23

# Seed, with the seed's own backup kept out of the Backups screen.
FERVID_BACKUP_DIR="$runtime/seed-backup" "$bin" --seed --backup >/dev/null
rm -rf "$runtime/seed-backup"
# Projects and heads are never deleted in the app (triggers keep their ids
# from being reused); this brand-new database has no other rows that point at
# the sample ones, so lift the two triggers for this one clean-up and put them back.
sqlite3 "$FERVID_DB" "PRAGMA foreign_keys=ON; BEGIN;
  DROP TRIGGER projects_never_deleted; DROP TRIGGER heads_never_deleted;
  DELETE FROM budgets; DELETE FROM heads; DELETE FROM projects;
  DELETE FROM budget_months; DELETE FROM audit_log;
  CREATE TRIGGER projects_never_deleted BEFORE DELETE ON projects
  BEGIN SELECT RAISE(ABORT, 'projects are never deleted; their ids must not be reused'); END;
  CREATE TRIGGER heads_never_deleted BEFORE DELETE ON heads
  BEGIN SELECT RAISE(ABORT, 'heads are never deleted; their ids must not be reused'); END;
COMMIT;"
left="$(sqlite3 "$FERVID_DB" "SELECT (SELECT COUNT(*) FROM projects)+(SELECT COUNT(*) FROM heads)+(SELECT COUNT(*) FROM budgets)+(SELECT COUNT(*) FROM users)")"
[ "$left" = "1" ] || { echo "serve.sh: empty-company prep failed (rows left: $left)" >&2; exit 1; }

exec "$bin"
