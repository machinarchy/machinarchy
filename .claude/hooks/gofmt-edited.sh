#!/usr/bin/env bash
# PostToolUse hook for the Edit and Write tools: formats the edited file when it
# is a Go file, so it matches "make fmt". Everything else is left alone.
#
# A Go file that does not parse exits 2, which shows gofmt's message to Claude;
# the edit has already happened and nothing is undone. Every other problem (no
# jq or gofmt, no file) exits 0, so the hook never gets in the way.
# Must run on macOS Bash 3.2. Test: scripts/dev/test-claude-gofmt.sh

input="$(cat)"
# Most edits are not Go files: skip them without starting another process.
[[ "$input" == *.go\"* ]] || exit 0

command -v jq >/dev/null 2>&1 && command -v gofmt >/dev/null 2>&1 || exit 0
file="$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty' 2>/dev/null)" || exit 0

case "$file" in
  */vendor/*) exit 0 ;;
  *.go) [[ -f "$file" && ! -L "$file" ]] || exit 0 ;;
  *) exit 0 ;;
esac

if ! message="$(gofmt -w "$file" 2>&1)"; then
  printf 'gofmt could not format %s:\n%s\n' "$file" "$message" >&2
  exit 2
fi
exit 0
