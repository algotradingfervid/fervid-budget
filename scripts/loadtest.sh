#!/usr/bin/env bash
# Local load test: seed a large throwaway database (once), start a private
# server on a spare port against a copy of it, run 10/25/40 virtual users,
# stop that server by its own PID and print one pass/fail table.
#
# Everything (binaries, database copy, server log, results) stays under
# .work/loadtest/. It never touches data/, deploy.sh or any remote host.
#
# Settings (environment):
#   LOADTEST_PORT      port for the private server     (default 18900)
#   LOADTEST_USERS     user counts to run, in order     (default "10 25 40")
#   LOADTEST_DURATION  length of each run               (default 60s)
#   LOADTEST_DB        seeded database (made if missing) (default .work/loadtest/seed/loadtest.db)
#   LOADTEST_THINK     mean think time per user step    (default 500ms)
#   LOADTEST_KEEP_DB   1 keeps the per-run database copy (default: deleted)
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

PORT="${LOADTEST_PORT:-18900}"
USERS_LIST="${LOADTEST_USERS:-10 25 40}"
DURATION="${LOADTEST_DURATION:-60s}"
THINK="${LOADTEST_THINK:-500ms}"
SEED_DB="${LOADTEST_DB:-$ROOT/.work/loadtest/seed/loadtest.db}"
CREDS="$SEED_DB.credentials.json"
STAMP="$(date +%Y%m%d-%H%M%S)"
OUT="$ROOT/.work/loadtest/$STAMP"
BIN="$ROOT/.work/loadtest/bin"

case "$PORT" in
  8080|8081|18555|18931) echo "loadtest: port $PORT is reserved for other servers; pick another" >&2; exit 1 ;;
esac
# The port must be free. lsof is preferred; without it, a bash /dev/tcp
# connect probe is used (a successful connect means something is listening).
port_in_use() {
  if command -v lsof >/dev/null 2>&1; then
    lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1
  else
    (exec 3<>"/dev/tcp/127.0.0.1/$PORT") 2>/dev/null
  fi
}
if port_in_use; then
  echo "loadtest: port $PORT is already in use; set LOADTEST_PORT" >&2
  exit 1
fi

mkdir -p "$OUT" "$BIN"
echo "== build"
go build -o "$BIN/fervid-server" ./cmd/server
go build -o "$BIN/loadtest-seed" ./tools/loadtest/seed
go build -o "$BIN/loadtest-run" ./tools/loadtest/run

if [[ ! -f "$SEED_DB" ]]; then
  echo "== seed $SEED_DB"
  mkdir -p "$(dirname "$SEED_DB")"
  start=$(date +%s)
  "$BIN/loadtest-seed" -db "$SEED_DB" | tee "$OUT/seed.log"
  echo "seed took $(( $(date +%s) - start ))s"
else
  echo "== reuse seeded database $SEED_DB"
fi
[[ -f "$CREDS" ]] || { echo "loadtest: credentials file $CREDS is missing; delete the database and re-seed" >&2; exit 1; }

# Each run of this script works on its own copy, so the seed stays pristine.
RUN_DB="$OUT/fervid-loadtest.db"
cp "$SEED_DB" "$RUN_DB"
chmod 600 "$RUN_DB"

echo "== start server on 127.0.0.1:$PORT (log: $OUT/server.log)"
# Email is off: no SMTP host is allowed and no SMTP password is passed.
# The daily backup only runs after FERVID_BACKUP_HOUR (local), and into $OUT.
env -u FERVID_SMTP_PASSWORD -u FERVID_SMTP_ALLOWED_HOSTS -u FERVID_TRUSTED_PROXIES \
  FERVID_ADDR="127.0.0.1:$PORT" \
  FERVID_DB="$RUN_DB" \
  FERVID_ATTACHMENT_DIR="$OUT/attachments" \
  FERVID_BACKUP_DIR="$OUT/backups" \
  FERVID_BACKUP_HOUR=23 \
  FERVID_SECURE_COOKIES=false \
  FERVID_SESSION_KEY="$(openssl rand -hex 32)" \
  FERVID_LOGIN_LIMIT_PER_IP=10000 \
  FERVID_LOGIN_LIMIT_GLOBAL=10000 \
  FERVID_LOGIN_LIMIT_PER_ACCOUNT=10000 \
  FERVID_REQUEST_LIMIT_PER_USER=100000 \
  "$BIN/fervid-server" >"$OUT/server.log" 2>&1 &
SERVER_PID=$!
echo "$SERVER_PID" >"$OUT/server.pid"
echo "server PID $SERVER_PID"

stop_server() {
  if kill -0 "$SERVER_PID" 2>/dev/null; then
    echo "== stop server PID $SERVER_PID"
    kill -TERM "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  if [[ "${LOADTEST_KEEP_DB:-0}" != "1" ]]; then
    rm -f "$RUN_DB" "$RUN_DB-wal" "$RUN_DB-shm"
    rm -rf "$OUT/backups"
  fi
}
trap stop_server EXIT

for _ in $(seq 1 60); do
  if curl -fsS -o /dev/null "http://127.0.0.1:$PORT/login" 2>/dev/null; then break; fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then echo "loadtest: server exited; see $OUT/server.log" >&2; exit 1; fi
  sleep 0.5
done
curl -fsS -o /dev/null "http://127.0.0.1:$PORT/login" || { echo "loadtest: server did not come up" >&2; exit 1; }

RUN_DIRS=()
for n in $USERS_LIST; do
  echo
  echo "== run: $n users for $DURATION"
  "$BIN/loadtest-run" -base "http://127.0.0.1:$PORT" -users "$n" -duration "$DURATION" -think "$THINK" \
    -creds "$CREDS" -out "$OUT/u$n" >"$OUT/u$n.console.log" 2>&1 || { cat "$OUT/u$n.console.log"; exit 1; }
  # Class table and the whole Targets pass/fail section (stop before the endpoint tables).
  sed -n '/^## Slowest/q;p' "$OUT/u$n/summary.md"
  RUN_DIRS+=("$OUT/u$n")
done

stop_server
trap - EXIT

echo
echo "== summary (targets: pages p50<200 p95<500 ms; writes p95<300 ms; bulk p95<1000 ms; errors<1%)"
"$BIN/loadtest-run" -compare "${RUN_DIRS[@]}" | tee "$OUT/summary.md"
echo
echo "results: $OUT"
