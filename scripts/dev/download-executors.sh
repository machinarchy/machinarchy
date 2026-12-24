#!/usr/bin/env bash
# Downloads the pinned executor builds (the program the server puts on an SSH
# host before a run) into a directory and checks each against
# internal/hostaccess/executor/checksums.txt. A build that is already there
# and right is not downloaded again; one that differs is never kept.
#
#   download-executors.sh DIR    prints the .env line for DIR on stdout
#
# MACHINARCHY_EXECUTOR_CHECKSUMS and MACHINARCHY_EXECUTOR_BASE_URL are for tests.
set -euo pipefail

dir=${1:?usage: download-executors.sh DIR}
root=$(cd "$(dirname "$0")/../.." && pwd)
checksums=${MACHINARCHY_EXECUTOR_CHECKSUMS:-$root/internal/hostaccess/executor/checksums.txt}
base=${MACHINARCHY_EXECUTOR_BASE_URL:-https://github.com/machinarchy/machinarchy-agent/releases/download}

if command -v sha256sum >/dev/null 2>&1; then
  hash=(sha256sum)
elif command -v shasum >/dev/null 2>&1; then
  hash=(shasum -a 256)
else
  echo "executors: sha256sum or shasum is required" >&2
  exit 2
fi
command -v curl >/dev/null 2>&1 || { echo "executors: curl is required" >&2; exit 2; }

mkdir -p "$dir"
dir=$(cd "$dir" && pwd)

matches() { # FILE SUM
  [ -f "$1" ] && [ "$("${hash[@]}" <"$1" | cut -d' ' -f1)" = "$2" ]
}

tmp=
trap '[ -z "$tmp" ] || rm -f "$tmp"' EXIT
count=0
while read -r sum name; do
  [ -n "$sum" ] || continue
  case "$name" in
    */*) echo "executors: unexpected name in $checksums: $name" >&2; exit 1 ;;
    machinarchy-agent_v*_linux_*) ;;
    *) echo "executors: unexpected name in $checksums: $name" >&2; exit 1 ;;
  esac
  count=$((count + 1))
  if matches "$dir/$name" "$sum"; then
    echo "have $name" >&2
    continue
  fi
  version=${name#machinarchy-agent_}
  version=${version%%_*}
  tmp=$(mktemp "$dir/.download.XXXXXX")
  curl -fsSL --retry 3 -o "$tmp" "$base/$version/$name" \
    || { echo "executors: could not download $base/$version/$name" >&2; exit 1; }
  matches "$tmp" "$sum" || { echo "executors: $name differs from its pinned checksum; not kept" >&2; exit 1; }
  chmod 0644 "$tmp"
  mv -f "$tmp" "$dir/$name"
  tmp=
  echo "downloaded $name" >&2
done <"$checksums"
[ "$count" -gt 0 ] || { echo "executors: no builds listed in $checksums" >&2; exit 1; }

echo "The server needs this line in .env:" >&2
printf 'MACHINARCHY_EXECUTOR_DIR="%s"\n' "$dir"
