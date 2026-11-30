#!/usr/bin/env bash
# Records, builds and checks one tutorial video.
#
#   tests/tutorials/record.sh 01-welcome [port]
#
# <spec> is the spec's file name without .spec.ts. The port (default 4221)
# gets its own server and empty company, so several videos can record at once
# on different ports.
set -euo pipefail
spec="${1:?usage: record.sh <spec, e.g. 01-welcome> [port]}"
port="${2:-${FERVID_TUTORIAL_PORT:-4221}}"
repo="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$repo"

log="$(mktemp)"
FERVID_TUTORIAL_PORT="$port" npx playwright test -c tests/tutorials/playwright.tutorials.config.ts "tests/tutorials/$spec.spec.ts" 2>&1 \
  | grep -v '^\[WebServer\]' | tee "$log"
slug="$(sed -n 's/.*\[tutorial\] recorded \([^:]*\):.*/\1/p' "$log" | tail -1)"
rm -f "$log"
[ -n "$slug" ] || { echo "record.sh: the recording did not finish" >&2; exit 1; }

python3 tests/tutorials/make-tutorial.py "$slug"
python3 tests/tutorials/check-video.py "output/tutorials/videos/$slug.mp4"
