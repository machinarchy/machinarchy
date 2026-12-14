#!/usr/bin/env bash
# Check the Claude Code gofmt hook on throwaway files.
set -uo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
hook="$root/.claude/hooks/gofmt-edited.sh"
dir="$(mktemp -d)" || exit 1
trap 'rm -r "$dir"' EXIT
failures=0

run() {
  jq -n --arg f "$1" '{tool_name: "Edit", tool_input: {file_path: $f}}' | "$hook" >/dev/null 2>&1
}

check() {
  local name="$1" want_status="$2" file="$3" want_content="$4" status
  run "$file"
  status=$?
  if [[ $status -ne $want_status ]]; then
    printf 'FAIL %s: want exit %s, got %s\n' "$name" "$want_status" "$status"
    failures=$((failures + 1))
  elif [[ -f "$file" && "$(cat "$file")" != "$want_content" ]]; then
    printf 'FAIL %s: unexpected content\n' "$name"
    failures=$((failures + 1))
  fi
}

unformatted=$'package a\nfunc  F( ) {}'
formatted=$'package a\n\nfunc F() {}'
broken=$'package a\nfunc {'

printf '%s\n' "$unformatted" >"$dir/a.go"
check "Go file is formatted" 0 "$dir/a.go" "$formatted"
printf '%s\n' "$unformatted" >"$dir/with space.go"
check "path with a space" 0 "$dir/with space.go" "$formatted"
printf '%s\n' "$unformatted" >"$dir/a.txt"
check "non-Go file is untouched" 0 "$dir/a.txt" "$unformatted"
printf '%s\n' "$unformatted" >"$dir/a.go.md"
check "name containing .go is untouched" 0 "$dir/a.go.md" "$unformatted"
mkdir "$dir/vendor"
printf '%s\n' "$unformatted" >"$dir/vendor/v.go"
check "vendored file is untouched" 0 "$dir/vendor/v.go" "$unformatted"
check "missing file is ignored" 0 "$dir/none.go" ""
printf '%s\n' "$broken" >"$dir/broken.go"
check "parse error is reported, file kept" 2 "$dir/broken.go" "$broken"

printf 'not json .go"' | "$hook" >/dev/null 2>&1 || {
  echo 'FAIL bad input: want exit 0'
  failures=$((failures + 1))
}

printf '8 cases, %d failed\n' "$failures"
[[ $failures -eq 0 ]]
