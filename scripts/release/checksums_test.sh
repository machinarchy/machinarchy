#!/usr/bin/env bash
# Tests checksums.sh. Run: scripts/release/checksums_test.sh
set -euo pipefail
script="$(cd "$(dirname "$0")" && pwd)/checksums.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }

# Happy path: sorted, symlink skipped, checksums.txt not listed, verifies.
mkdir "$work/ok"
printf a >"$work/ok/machinarchy-linux-amd64"
printf b >"$work/ok/machinarchy-darwin-arm64"
printf c >"$work/ok/machinarchy-windows-amd64.exe"
ln -s machinarchy-linux-amd64 "$work/ok/machinarchy-alias"
printf x >"$work/ok/other-file"
"$script" "$work/ok" >/dev/null
[ "$(wc -l <"$work/ok/checksums.txt" | tr -d ' ')" = 3 ] || fail "want 3 entries"
grep -q '  machinarchy-darwin-arm64$' "$work/ok/checksums.txt" || fail "missing darwin"
# The PowerShell steps of the docs look for exactly this line.
grep -Eq '^[0-9a-f]{64}  machinarchy-windows-amd64\.exe$' "$work/ok/checksums.txt" || fail "missing windows"
grep -q alias "$work/ok/checksums.txt" && fail "symlink listed"
grep -q other-file "$work/ok/checksums.txt" && fail "foreign file listed"
[ "$(cut -d' ' -f3 "$work/ok/checksums.txt" | head -1)" = machinarchy-darwin-arm64 ] || fail "not sorted"
"$script" "$work/ok" >/dev/null || fail "rerun must not list checksums.txt"
[ "$(wc -l <"$work/ok/checksums.txt" | tr -d ' ')" = 3 ] || fail "rerun changed entries"

# A tampered binary no longer matches.
printf z >"$work/ok/machinarchy-linux-amd64"
if (cd "$work/ok" && { command -v sha256sum >/dev/null && sha256sum -c checksums.txt || shasum -a 256 -c checksums.txt; }) >/dev/null 2>&1; then
  fail "tampered binary verified"
fi

# Refusals leave no manifest.
mkdir "$work/empty"
"$script" "$work/empty" 2>/dev/null && fail "empty dir accepted"
[ ! -e "$work/empty/checksums.txt" ] || fail "manifest written for empty dir"
mkdir "$work/zero"
: >"$work/zero/machinarchy-linux-amd64"
"$script" "$work/zero" 2>/dev/null && fail "empty binary accepted"
[ ! -e "$work/zero/checksums.txt" ] || fail "manifest written for empty binary"
"$script" "$work/missing" 2>/dev/null && fail "missing dir accepted"
echo "ok"
