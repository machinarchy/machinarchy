#!/bin/sh
# Prints the license and notice files of everything from others that is in a
# build. Releases and images ship the result as THIRD_PARTY_NOTICES.txt. It is
# made during the build and not committed, so it always fits go.sum and
# package-lock.json. Plain sh: the Alpine build images have no bash.
#
#   third-party-notices.sh go PACKAGE [OS/ARCH...]   the modules linked into PACKAGE,
#                                                    the Go standard library, and files
#                                                    of others kept in this repository
#   third-party-notices.sh npm DIR                   the packages the web UI is built from
#                                                    (needs `npm ci` in DIR)
#
# It fails when a module or package has no license file. It cannot tell which
# files in this repository are from others: whoever copies one in puts its
# license beside it, as LICENSE in a folder of its own or as NAME.LICENSE, and
# without that the file is left out. Packages that a module or package has
# inside its own files (Scalar's bundle does) are not listed one by one.
set -eu

usage() {
  echo "usage: third-party-notices.sh go PACKAGE [OS/ARCH...] | npm DIR" >&2
  exit 2
}
[ $# -ge 2 ] || usage
mode=$1
target=$2
shift 2

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# license_files DIR: its own license and notice files, one per line.
license_files() {
  find "$1" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' \
    -o -iname 'notice*' -o -iname 'patents*' \) ! -name '*.go' | LC_ALL=C sort
}

# require_license NAME DIR: a notice alone is no license.
require_license() {
  license_files "$2" | grep -qiE '/(licen[cs]e|copying)[^/]*$' ||
    { echo "third-party-notices: $1 has no license file in $2" >&2; exit 1; }
}

go_files() {
  # The build uses go.mod alone, so a go.work around it must not count.
  export GOWORK=off CGO_ENABLED=0
  [ $# -gt 0 ] || set -- "$(go env GOOS)/$(go env GOARCH)"
  # go list takes any GOOS and then leaves out packages without a word.
  go tool dist list >"$work/platforms"
  : >"$work/packages"
  for platform in "$@"; do
    grep -qxF -e "$platform" "$work/platforms" ||
      { echo "third-party-notices: Go does not know the platform '$platform'" >&2; exit 1; }
    GOOS=${platform%/*} GOARCH=${platform#*/} go list -deps \
      -f '{{with .Module}}{{.Main}}|{{.Path}}|{{.Version}}|{{.Dir}}|{{$.Dir}}{{end}}' \
      "$target" >>"$work/packages"
  done
  sort -u "$work/packages" | sed '/^$/d' >"$work/sorted"

  # Homebrew keeps the file one folder above GOROOT.
  goroot=$(go env GOROOT)
  [ -f "$goroot/LICENSE" ] || goroot=${goroot%/*}
  require_license "the Go standard library" "$goroot"
  echo "Go standard library $(go env GOVERSION)|LICENSE|$goroot/LICENSE"

  while IFS='|' read -r main path version module dir; do
    if [ "$main" = true ]; then
      find "$dir" -maxdepth 2 -type f \( -name LICENSE -o -name '*.LICENSE' \) |
        while read -r file; do echo "In this repository|${file#"$module"/}|$file"; done
      continue
    fi
    require_license "$path" "$module"
    # A package can carry a license of its own below that of its module.
    while :; do
      license_files "$dir" | while read -r file; do echo "$path $version|${file#"$module"/}|$file"; done
      [ "$dir" != "$module" ] || break
      dir=${dir%/*}
    done
  done <"$work/sorted"
}

npm_files() {
  npm --prefix "$target" ls --omit=dev --all --parseable --long >"$work/packages"
  # The first line is the web UI itself.
  sed 1d "$work/packages" >"$work/sorted"
  [ -s "$work/sorted" ] || { echo "third-party-notices: no packages in $target" >&2; exit 1; }
  while IFS=: read -r dir name _; do
    require_license "$name" "$dir"
    license_files "$dir" | while read -r file; do echo "$name|${file##*/}|$file"; done
  done <"$work/sorted"
}

case $mode in
  go) go_files "$@" >"$work/files" ;;
  npm) [ $# -eq 0 ] || usage; npm_files >"$work/files" ;;
  *) usage ;;
esac

LC_ALL=C sort -u "$work/files" >"$work/unique"
while IFS='|' read -r name label file; do
  printf '%s\n%s: %s\n%s\n\n' \
    "================================================================================" \
    "$name" "$label" \
    "================================================================================"
  cat "$file"
  printf '\n\n'
done <"$work/unique"
