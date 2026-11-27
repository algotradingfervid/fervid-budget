#!/usr/bin/env bash
#
# Runs the QA audit suite, one area per server and per database.
#
# Each area gets its own port, so each gets its own `go run ./cmd/server --seed`
# and its own SQLite file. That isolation is not a nicety: the audit builds a
# world to interrogate it — custom roles, dozens of users, 214 requests — so two
# areas sharing a database contaminate each other's counts. Every figure in
# docs/qa/ was measured this way.
#
# Areas run in parallel by default (7 servers, 7 browsers). Set FERVID_AUDIT_JOBS=1
# for a sequential run on a smaller machine.
#
# Usage:
#   scripts/run-audit.sh                 # every area
#   scripts/run-audit.sh a d g           # only those areas
#   FERVID_AUDIT_JOBS=1 scripts/run-audit.sh
#   FERVID_AUDIT_PROJECT=mobile-chrome scripts/run-audit.sh d
set -uo pipefail

cd "$(dirname "$0")/.." || exit 1

PROJECT="${FERVID_AUDIT_PROJECT:-chromium}"
JOBS="${FERVID_AUDIT_JOBS:-8}"
LOGDIR="output/playwright/audit-logs"
mkdir -p "$LOGDIR"

# area:port — the ports the audit was originally measured on.
AREAS=(
  "a:4301:audit-a-rbac-permissions"
  "b:4302:audit-b-request-lifecycle"
  "c:4303:audit-c-approvals-cancellation"
  "d:4304:audit-d-linking-settlement"
  "e:4305:audit-e-recoverables"
  "f:4306:audit-f-notifications"
  "g:4307:audit-g-information-flow"
  "h:4310:audit-h-scale"
  "smoke:4308:audit-smoke"
)

wanted=("$@")
selected=()
for entry in "${AREAS[@]}"; do
  key="${entry%%:*}"
  if [ ${#wanted[@]} -eq 0 ]; then
    selected+=("$entry")
  else
    for w in "${wanted[@]}"; do
      [ "$w" = "$key" ] && selected+=("$entry")
    done
  fi
done

if [ ${#selected[@]} -eq 0 ]; then
  echo "no matching areas. known: a b c d e f g h smoke" >&2
  exit 2
fi

run_area() {
  local key="$1" port="$2" spec="$3"
  local log="$LOGDIR/$key.log"
  # FORCE_COLOR=0: colour codes in the log would hide the counts lines from
  # the summary below.
  FORCE_COLOR=0 FERVID_E2E_PORT="$port" npx playwright test \
    -c playwright.audit.config.ts \
    "tests/e2e/$spec.spec.ts" \
    --project="$PROJECT" \
    --reporter=line >"$log" 2>&1
  echo $? >"$LOGDIR/$key.status"
}

echo "audit suite — project=$PROJECT jobs=$JOBS areas=${#selected[@]}"
echo

running=0
for entry in "${selected[@]}"; do
  IFS=':' read -r key port spec <<<"$entry"
  rm -f "$LOGDIR/$key.status"
  run_area "$key" "$port" "$spec" &
  running=$((running + 1))
  if [ "$running" -ge "$JOBS" ]; then
    wait -n 2>/dev/null || wait
    running=$((running - 1))
  fi
done
wait

# Playwright ends a run with one counts line per outcome ("  3 failed",
# "  1 flaky", "  40 passed (1.2m)" ...). Read each outcome's own line — the
# last one in the log — rather than whichever line happens to come last, which
# used to show only the passed count next to a failing run.
# ANSI colour codes are stripped first, in case a caller forced colour on.
count() {
  sed $'s/\x1b\\[[0-9;]*[A-Za-z]//g' "$1" 2>/dev/null |
    grep -aE "^ +[0-9]+ $2( \(.*\))?\$" | tail -1 | awk '{print $1}'
}

fail=0
ROW='%-7s %-6s %-7s %7s %7s %7s %7s %11s %s\n'
printf "$ROW" AREA PORT RESULT PASSED FAILED FLAKY SKIPPED INTERRUPTED NOTE
printf "$ROW" ------- ------ ------- ------- ------- ------- ------- ----------- ----
for entry in "${selected[@]}"; do
  IFS=':' read -r key port spec <<<"$entry"
  log="$LOGDIR/$key.log"
  status="$(cat "$LOGDIR/$key.status" 2>/dev/null || echo '?')"
  passed="$(count "$log" passed)"
  failed="$(count "$log" failed)"
  flaky="$(count "$log" flaky)"
  skipped="$(count "$log" skipped)"
  interrupted="$(count "$log" interrupted)"
  notrun="$(count "$log" 'did not run')"
  note=''
  [ -n "$notrun" ] && note="$notrun did not run"
  [ -z "$passed$failed$flaky$skipped$interrupted$notrun" ] && note='no counts in log — see log'
  if [ "$status" = "0" ] && [ -z "$failed" ]; then
    result=ok
  else
    result=FAILED
    fail=1
    [ "$status" != "0" ] && note="${note:+$note; }exit $status"
  fi
  printf "$ROW" "$key" "$port" "$result" \
    "${passed:-0}" "${failed:-0}" "${flaky:-0}" "${skipped:-0}" "${interrupted:-0}" "$note"
done

echo
if [ "$fail" -eq 0 ]; then
  echo "audit suite: all areas green. logs in $LOGDIR/"
else
  echo "audit suite: FAILURES above. full output in $LOGDIR/<area>.log" >&2
fi
exit "$fail"
