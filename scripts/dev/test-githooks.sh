#!/usr/bin/env bash
# Check what the pre-commit hook refuses, in a throwaway repository.
# Only non-Go files are staged, so no Go tooling runs.
set -uo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
dir="$(mktemp -d)" || exit 1
trap 'rm -rf "$dir"' EXIT
# A caller's Git environment must not point these commands at the real repository.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE CHANGELOG_CHECK
cd "$dir" && git init -q . || exit 1
failures=0
total=0
log=docs/history/changelog-ai/ChangeLogAI.md

check() {
  local name="$1" want="$2" got
  total=$((total + 1))
  if bash "$root/.githooks/pre-commit" >/dev/null 2>&1; then got=pass; else got=fail; fi
  if [[ "$got" != "$want" ]]; then
    printf 'FAIL %s: want %s, got %s\n' "$name" "$want" "$got"
    failures=$((failures + 1))
  fi
}

# Unstage everything, then create and stage the given files.
stage() {
  local file
  git read-tree --empty
  for file in "$@"; do
    mkdir -p "$(dirname "$file")"
    echo "$RANDOM" >"$file"
    git add -f -- "$file"
  done
}

stage a.txt
check "change without a changelog entry" fail
stage a.txt "$log"
check "change with a changelog entry" pass
stage a.txt ChangeLogAI.md
check "a changelog at the old root path does not count" fail
for file in PLAN.md .plan/1.md .claude/commands/next.md; do
  stage "$file" "$log"
  check "local-only file $file" fail
done
stage docs/PLAN.md "$log"
check "another PLAN.md is allowed" pass

stage a.txt
CHANGELOG_CHECK=skip check "explicit skip" pass
stage PLAN.md
CHANGELOG_CHECK=skip check "skip keeps the local-only check" fail

stage a.txt "$log"
# commit-tree creates a commit without running hooks or changing any setting.
tree="$(git write-tree)"
commit="$(GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.invalid \
  GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.invalid \
  git commit-tree -m init "$tree")"
git update-ref HEAD "$commit"
check "nothing staged (message-only amend)" pass
git rm -q --cached "$log"
check "deleting the changelog is not an entry" fail
git read-tree HEAD
echo more >>a.txt
git add a.txt
echo "$commit" >"$(git rev-parse --git-path MERGE_HEAD)"
check "merge commit" pass

printf '%d cases, %d failed\n' "$total" "$failures"
[[ $failures -eq 0 ]]
