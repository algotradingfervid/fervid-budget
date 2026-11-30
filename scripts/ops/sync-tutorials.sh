#!/usr/bin/env bash
# Copy the help videos to a server's tutorials folder (FERVID_TUTORIALS_DIR).
#
#   scripts/ops/sync-tutorials.sh [--dry-run] <user@host> <remote dir>
#
# Copies only the NN-*.mp4, .vtt, .jpg and .json files from
# output/tutorials/videos/ (never stems/ or anything else), whatever the
# number, so both series go: setup (01-19) and day-to-day use (21-39). It removes
# NN-* files from the remote folder that are no longer here. --dry-run lists
# what would be copied or removed and changes nothing. deploy.sh does not
# ship the videos; run this after a release when the videos change.
set -euo pipefail

# A plain word, not an array: bash 3.2 (macOS) treats an empty array as unset
# under set -u.
dry_run=""
if [[ "${1:-}" == "--dry-run" ]]; then
  dry_run="--dry-run"
  shift
fi
if [[ $# -ne 2 ]]; then
  echo "Usage: $0 [--dry-run] <user@host> <remote dir>" >&2
  exit 2
fi
server="$1"
remote_dir="$2"
[[ "$server" == *@* && "$server" != root@* && "$server" != -* ]] || { echo "Use an explicit non-root account: user@host" >&2; exit 2; }
[[ "$remote_dir" == /* && "$remote_dir" != *..* && "$remote_dir" =~ ^[A-Za-z0-9/._-]+$ ]] || { echo "The remote folder must be an absolute path without '..' or spaces" >&2; exit 2; }
[[ "$remote_dir" != / ]] || { echo "Refusing to sync into /" >&2; exit 2; }

source_dir="$(cd "$(dirname "$0")/../.." && pwd)/output/tutorials/videos"
[[ -d "$source_dir" ]] || { echo "No videos at $source_dir" >&2; exit 1; }
shopt -s nullglob
videos=("$source_dir"/[0-9][0-9]-*.mp4)
[[ ${#videos[@]} -gt 0 ]] || { echo "No NN-*.mp4 files in $source_dir" >&2; exit 1; }

# Only NN-*.mp4/.vtt/.jpg/.json at the top level; everything else, stems/
# included, is excluded. --delete removes only remote files matching the same
# rules, so nothing else in the remote folder is touched.
rsync ${dry_run:+"$dry_run"} --itemize-changes --recursive --times \
  --delete --safe-links \
  -e "ssh -o StrictHostKeyChecking=yes -o BatchMode=yes -o ConnectTimeout=20" \
  --include='[0-9][0-9]-*.mp4' --include='[0-9][0-9]-*.vtt' \
  --include='[0-9][0-9]-*.jpg' --include='[0-9][0-9]-*.json' \
  --exclude='*' \
  "$source_dir/" "$server:$remote_dir/"
if [[ -n "$dry_run" ]]; then
  echo "Dry run: nothing was copied or removed."
fi
