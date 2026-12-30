#!/usr/bin/env bash
# Tests third-party-notices.sh. Run: scripts/release/third-party-notices_test.sh
# Needs Go and npm, no network; the last part reads the modules of this repository.
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
script="$root/scripts/release/third-party-notices.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
has() { grep -qF -- "$2" "$1" || fail "missing: $2"; }

# A program with one module of others, which has a package with its own license,
# and one vendored file.
mkdir -p "$work/app/vendored" "$work/lib/inner"
cat >"$work/app/go.mod" <<'MOD'
module example.com/app

go 1.24

require example.com/lib v1.2.3

replace example.com/lib => ../lib
MOD
printf 'package main\n\nimport _ "example.com/lib/inner"\n\nfunc main() {}\n' >"$work/app/main.go"
printf 'text of the vendored file\n' >"$work/app/vendored/LICENSE"
printf 'module example.com/lib\n\ngo 1.24\n' >"$work/lib/go.mod"
printf 'package inner\n' >"$work/lib/inner/inner.go"
printf 'text of the inner license\n' >"$work/lib/inner/LICENSE.txt"
printf 'text of the notice\n' >"$work/lib/NOTICE"
cd "$work/app"

# The module itself has a notice but no license: refused, and named.
if "$script" go . >"$work/out" 2>"$work/err"; then fail "a module without a license was accepted"; fi
has "$work/err" "example.com/lib has no license file"

printf 'text of the module license\n' >"$work/lib/LICENSE"
"$script" go . >"$work/out"
for text in "Go standard library go" "example.com/lib v1.2.3: LICENSE" "text of the module license" \
  "example.com/lib v1.2.3: NOTICE" "text of the notice" \
  "example.com/lib v1.2.3: inner/LICENSE.txt" "text of the inner license" \
  "In this repository: vendored/LICENSE" "text of the vendored file"; do
  has "$work/out" "$text"
done

# go list accepts any GOOS, so a wrong one must be refused here.
if "$script" go . "linux/amd64 windows/amd64" >/dev/null 2>"$work/err"; then fail "an unknown platform was accepted"; fi
has "$work/err" "does not know the platform"
if "$script" go ./missing >/dev/null 2>&1; then fail "a missing package was accepted"; fi
if "$script" npm "$work/app" >/dev/null 2>"$work/err"; then fail "a folder without packages was accepted"; fi
has "$work/err" "no packages in"
if "$script" other . >/dev/null 2>&1; then fail "an unknown mode was accepted"; fi

# A web UI with one package it ships and one that only its tests need.
mkdir -p "$work/web/node_modules/shipped" "$work/web/node_modules/tests"
printf '{"name":"web","dependencies":{"shipped":"1.2.3"},"devDependencies":{"tests":"1.0.0"}}\n' >"$work/web/package.json"
printf '{"name":"shipped","version":"1.2.3"}\n' >"$work/web/node_modules/shipped/package.json"
printf '{"name":"tests","version":"1.0.0"}\n' >"$work/web/node_modules/tests/package.json"
if "$script" npm "$work/web" >/dev/null 2>"$work/err"; then fail "a package without a license was accepted"; fi
has "$work/err" "shipped@1.2.3 has no license file"
printf 'text of the package license\n' >"$work/web/node_modules/shipped/LICENSE.md"
"$script" npm "$work/web" >"$work/out"
has "$work/out" "shipped@1.2.3: LICENSE.md"
has "$work/out" "text of the package license"
if grep -qF "tests@" "$work/out"; then fail "a package that only tests need is listed"; fi

# The released CLI: a module that only Windows needs, and none of the server's.
cd "$root"
"$script" go ./cmd/machinarchy linux/amd64 windows/amd64 >"$work/cli"
has "$work/cli" "github.com/spf13/cobra "
has "$work/cli" "github.com/inconshreveable/mousetrap "
if grep -qF "modernc.org/sqlite" "$work/cli"; then fail "the CLI lists a module of the server"; fi
echo "ok"
