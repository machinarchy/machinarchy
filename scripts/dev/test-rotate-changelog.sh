#!/usr/bin/env bash
# Check the changelog rotation on a throwaway copy.
set -uo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
dir="$(mktemp -d)" || exit 1
trap 'rm -rf "$dir"' EXIT
mkdir -p "$dir/scripts/dev" "$dir/docs/history/changelog-ai"
cp "$root/scripts/dev/rotate-changelog.sh" "$dir/scripts/dev/"
rotate="$dir/scripts/dev/rotate-changelog.sh"
failures=0

same() {
  if [[ "$(cat "$2" 2>/dev/null)" != "$3" ]]; then
    printf 'FAIL %s\n' "$1"
    failures=$((failures + 1))
  fi
}

intro=$'# ChangeLogAI\n\nIntro.\n\n'
new=$'## 2026-12-10 — new\n\n```\n## 2020-01-01 inside a code block\n```\n\n## Untitled heading\n\n'
nov=$'## 2026-11-02 — november\n\n- n\n\n'
late=$'## 2026-10-30 — late october\n\n- l\n\n'
early=$'## 2.4: dated later in the heading (2026-10-01)\n\n- e'
printf '%s\n' "$intro$new$nov$late$early" >"$dir/docs/history/changelog-ai/ChangeLogAI.md"

"$rotate" --before 2026-10-15 >/dev/null || failures=$((failures + 1))
same "first run keeps newer entries" "$dir/docs/history/changelog-ai/ChangeLogAI.md" "$intro$new$nov${late%$'\n\n'}"
same "first run archives" "$dir/docs/ai/changelogs/2026-10.md" $'# ChangeLogAI 2026-10\n\n'"$early"

"$rotate" --before 2026-12-01 >/dev/null || failures=$((failures + 1))
same "second run keeps newer entries" "$dir/docs/history/changelog-ai/ChangeLogAI.md" "$intro${new%$'\n\n'}"
same "newer entries go above older ones" "$dir/docs/ai/changelogs/2026-10.md" $'# ChangeLogAI 2026-10\n\n'"$late$early"
same "second month" "$dir/docs/ai/changelogs/2026-11.md" $'# ChangeLogAI 2026-11\n\n'"${nov%$'\n\n'}"

"$rotate" --before 2026-12-01 >/dev/null || failures=$((failures + 1))
same "running again changes nothing" "$dir/docs/history/changelog-ai/ChangeLogAI.md" "$intro${new%$'\n\n'}"

if "$rotate" --before yesterday >/dev/null 2>&1; then
  echo 'FAIL a bad date is accepted'
  failures=$((failures + 1))
fi

printf '%d failed\n' "$failures"
[[ $failures -eq 0 ]]
