#!/usr/bin/env bash
# Move old entries from docs/history/changelog-ai/ChangeLogAI.md into
# monthly files under docs/ai/changelogs/. That folder is in .gitignore, so the moved text stays on
# this machine; earlier commits still hold it.
#
# Usage: scripts/dev/rotate-changelog.sh [--before YYYY-MM-DD]
# Without --before, entries older than 7 days move. An entry is a "## " heading
# with a date in it, up to the next such heading.
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
log="$root/docs/history/changelog-ai/ChangeLogAI.md"
archive="$root/docs/ai/changelogs"

if [[ "${1:-}" == "--before" && $# -eq 2 ]]; then
  before="$2"
elif [[ $# -eq 0 ]]; then
  # BSD date (macOS) first, then GNU date.
  before="$(date -v-7d +%F 2>/dev/null || date -d '7 days ago' +%F)"
else
  echo "Usage: $0 [--before YYYY-MM-DD]" >&2
  exit 2
fi
[[ "$before" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]] || {
  echo "Not a date: $before" >&2
  exit 2
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Split into the text that stays and one file per month of moved entries.
awk -v before="$before" -v work="$work" '
  BEGIN { out = work "/keep"; printf "" >out }
  /^```/ { fenced = !fenced }
  !fenced && /^## / && match($0, /[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]/) {
    day = substr($0, RSTART, RLENGTH)
    out = day < before ? work "/month-" substr(day, 1, 7) : work "/keep"
  }
  { print >out }
' "$log"

moved=0
for part in "$work"/month-*; do
  [[ -e "$part" ]] || break
  month="${part##*/month-}"
  target="$archive/$month.md"
  mkdir -p "$archive"
  {
    printf '# ChangeLogAI %s\n\n' "$month"
    cat "$part"
    # Entries moved by an earlier run are older, so they stay below.
    if [[ -f "$target" ]]; then tail -n +3 "$target"; fi
  } >"$work/new"
  cp "$work/new" "$target"
  moved=$((moved + $(grep -c '^## ' "$part")))
  printf 'wrote %s\n' "${target#"$root"/}"
done

# Only now, with every archive written, shorten the log.
if [[ $moved -gt 0 ]]; then cp "$work/keep" "$log"; fi
printf 'moved %d entries dated before %s\n' "$moved" "$before"
