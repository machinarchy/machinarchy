#!/usr/bin/env bash
# Tests download-executors.sh without a network. Run: scripts/dev/test-download-executors.sh
set -euo pipefail
script="$(cd "$(dirname "$0")" && pwd)/download-executors.sh"
work=$(mktemp -d)
work=$(cd "$work" && pwd)
trap 'rm -r "$work"' EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
sum() { if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi | cut -d' ' -f1; }

name=machinarchy-agent_v1.2.3_linux_amd64.tar.gz
mkdir -p "$work/release/v1.2.3"
printf build >"$work/release/v1.2.3/$name"
printf script >"$work/release/v1.2.3/install.sh"
# As the release lists them, with the program that is only in the packed file.
printf '%s  %s\n' "$(printf build | sum)" "$name" "$(printf program | sum)" "${name%.tar.gz}" \
  "$(printf script | sum)" install.sh >"$work/checksums.txt"
export MACHINARCHY_EXECUTOR_CHECKSUMS="$work/checksums.txt"
export MACHINARCHY_EXECUTOR_BASE_URL="file://$work/release"

# Downloads, prints an absolute settings line, and leaves only the build.
out=$("$script" "$work/a dir" 2>/dev/null)
[ "$out" = "MACHINARCHY_EXECUTOR_DIR=\"$work/a dir\"" ] || fail "printed $out"
[ "$(cat "$work/a dir/$name")" = build ] || fail "build missing"
[ "$(cat "$work/a dir/install.sh")" = script ] || fail "installer missing"
[ "$(find "$work/a dir" -type f | wc -l | tr -d ' ')" = 2 ] || fail "extra files left"

# A right build is kept without a download; a wrong one is replaced.
MACHINARCHY_EXECUTOR_BASE_URL="file://$work/none" "$script" "$work/a dir" >/dev/null 2>&1 || fail "right build downloaded again"
printf old >"$work/a dir/$name"
"$script" "$work/a dir" >/dev/null 2>&1
[ "$(cat "$work/a dir/$name")" = build ] || fail "wrong build kept"

# A download that differs from the pin is refused and not left behind.
printf tampered >"$work/release/v1.2.3/$name"
"$script" "$work/b" >/dev/null 2>&1 && fail "tampered build accepted"
[ -z "$(find "$work/b" -type f)" ] || fail "tampered build left behind"

# A name that is not an executor build never becomes a path.
for bad in ../evil machinarchy-agent_v1/../../evil_linux_amd64 other.sh; do
  printf '%s  %s\n' "$(printf x | sum)" "$bad" "$(printf build | sum)" "$name" >"$work/checksums.txt"
  message=$("$script" "$work/c" 2>&1) && fail "name accepted: $bad"
  case "$message" in *"unexpected name"*) ;; *) fail "$bad: $message" ;; esac
done
: >"$work/checksums.txt"
"$script" "$work/d" >/dev/null 2>&1 && fail "empty list accepted"
echo "ok"
