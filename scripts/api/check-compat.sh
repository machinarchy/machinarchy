#!/usr/bin/env bash
# Fail when this change breaks API clients of the last release without saying so.
#
# Compares docs/api/swagger.json with the one of the last release. A removed
# route, parameter, field or status code fails; an addition passes. A pull
# request whose title marks it as breaking ("feat!: ...", "fix(api)!: ...")
# passes too: ADR-101 allows that in a minor release. What an earlier merged
# pull request already broke since that release is not reported again.
#
#   BASE      commit the change starts from (default: where it left origin/main)
#   PR_TITLE  title of the pull request (default: none, so nothing is announced)
set -Eeuo pipefail

OASDIFF_VERSION="${OASDIFF_VERSION:?set by make api-compat}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
spec=docs/api/swagger.json
cd "$(git rev-parse --show-toplevel)"

base="$(git rev-parse --verify "${BASE:-$(git merge-base origin/main HEAD)}^{commit}")"
release="$(git describe --tags --abbrev=0 --match 'v[0-9]*' "$base")"

if git show "$base:$spec" | cmp -s - "$spec"; then
  echo "The API description is as on the base branch: nothing to compare."
  exit 0
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
git show "$release:$spec" | jq -f "$here/openapi3.jq" >"$work/release.json"
git show "$base:$spec" | jq -f "$here/openapi3.jq" >"$work/base.json"
jq -f "$here/openapi3.jq" "$spec" >"$work/head.json"

# breaks FILE lists what FILE breaks for clients of the release, one per line.
# The file always has the same name, so that two lists can be compared.
breaks() {
  cp "$work/$1.json" "$work/api.json"
  (cd "$work" && GOWORK=off go run "github.com/oasdiff/oasdiff@$OASDIFF_VERSION" breaking \
    release.json api.json --allow-external-refs=false --severity-levels "$here/severity.txt" --format json) |
    jq -r '(. // [])[] | "\(.operation) \(.path): \(.text)"' | sort -u
}
breaks base >"$work/before"
breaks head >"$work/after"
comm -13 "$work/before" "$work/after" >"$work/new"

if [[ ! -s "$work/new" ]]; then
  echo "Clients of $release keep working: no route, parameter, field or status code is gone."
  exit 0
fi

echo "This change breaks API clients of $release:"
sed 's/^/  /' "$work/new"
if [[ "${PR_TITLE:-}" =~ ^[a-z]+(\([^\)]*\))?!:\  ]]; then
  echo "The pull request title says that it is breaking, so this passes (ADR-101)."
  echo "Name who is affected in docs/operator/upgrade-notes.md."
  exit 0
fi
cat >&2 <<'EOF'
Keep what clients use, or, if the break is meant (ADR-101 allows it in a minor
release): put "!" before the colon in the pull request title ("feat!: ..."),
add a row to docs/operator/upgrade-notes.md and run this job again.
EOF
exit 1
