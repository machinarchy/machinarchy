#!/usr/bin/env bash
# Writes checksums.txt (SHA-256, "<hash>  <name>") for the binaries in a
# directory, then verifies it. Run it only after every build succeeded: it
# refuses an empty directory, an empty binary or a symlink-only match, and it
# fails if the finished manifest does not verify.
#
#   checksums.sh DIR [PREFIX]    PREFIX defaults to "machinarchy-"
#
# Consumers verify with: grep -E '  <asset>$' checksums.txt | sha256sum --check -
# (macOS: shasum -a 256 -c -).
set -euo pipefail

dir=${1:?usage: checksums.sh DIR [PREFIX]}
prefix=${2:-machinarchy-}
[ -d "$dir" ] || { echo "checksums: $dir is not a directory" >&2; exit 2; }

if command -v sha256sum >/dev/null 2>&1; then
  hash=(sha256sum)
elif command -v shasum >/dev/null 2>&1; then
  hash=(shasum -a 256)
else
  echo "checksums: sha256sum or shasum is required" >&2
  exit 2
fi

cd "$dir"
names=()
for f in "$prefix"*; do
  [ -e "$f" ] || [ -L "$f" ] || continue
  [ "$f" = checksums.txt ] && continue
  [ -L "$f" ] && continue # aliases are not distributed artifacts
  [ -f "$f" ] || { echo "checksums: $f is not a regular file" >&2; exit 1; }
  [ -s "$f" ] || { echo "checksums: $f is empty" >&2; exit 1; }
  names+=("$f")
done
[ "${#names[@]}" -gt 0 ] || { echo "checksums: no $prefix* binaries in $dir" >&2; exit 1; }

tmp=$(mktemp "checksums.XXXXXX")
trap 'rm -f "$tmp"' EXIT
"${hash[@]}" "${names[@]}" | LC_ALL=C sort -k2 >"$tmp"
mv "$tmp" checksums.txt
trap - EXIT
"${hash[@]}" -c checksums.txt >/dev/null
cat checksums.txt
