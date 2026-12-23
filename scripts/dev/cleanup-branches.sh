#!/usr/bin/env bash
# cleanup-branches.sh OWNER/REPO [--days N] [--apply]
# Lists, and with --apply deletes, remote branches whose work is already in the
# default branch and whose last commit is older than N days (default 14).
# "Already in" = no commits of its own, or its tip is the head of a merged pull
# request (squash merges). Never touched: the default branch, a branch with an
# open pull request, a branch a ruleset or protection forbids deleting.
# Unmerged branches are only listed.
set -Eeuo pipefail

usage="usage: cleanup-branches.sh OWNER/REPO [--days N] [--apply]"
REPO=${1:?$usage}; shift
DAYS=14 APPLY=0
while (($#)); do
  case $1 in
    --days)  DAYS=${2:?$usage}; shift 2 ;;
    --apply) APPLY=1; shift ;;
    *) echo "$usage" >&2; exit 2 ;;
  esac
done
[[ $REPO =~ ^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$ ]] || { echo "bad repo: $REPO" >&2; exit 2; }
[[ $DAYS =~ ^[0-9]+$ ]] || { echo "--days must be a number" >&2; exit 2; }

now=$(date +%s)
default=$(gh api "repos/$REPO" --jq .default_branch)
open=$(gh api --paginate "repos/$REPO/pulls?state=open&per_page=100" \
  --jq '.[] | .base.ref, (select(.head.repo.full_name == .base.repo.full_name) | .head.ref)')
merged=$(gh api --paginate "repos/$REPO/pulls?state=closed&per_page=100" \
  --jq '.[] | select(.merged_at != null) | .head.sha')
branches=$(gh api --paginate "repos/$REPO/branches?per_page=100" --jq '.[] | "\(.name) \(.commit.sha)"')

failed=0
while read -r name sha; do
  [[ $name == "$default" ]] && continue
  if grep -qxF -- "$name" <<<"$open"; then echo "keep    $name (open pull request)"; continue; fi
  enc=$(jq -rn --arg n "$name" '$n|@uri')
  date=$(gh api "repos/$REPO/commits/$sha" --jq '.commit.committer.date | fromdateiso8601')
  age=$(((now - date) / 86400))
  if ((age < DAYS)); then echo "keep    $name (${age}d old)"; continue; fi
  if ! grep -qxF -- "$sha" <<<"$merged"; then
    ahead=$(gh api "repos/$REPO/compare/$default...$sha" --jq .ahead_by)
    if ((ahead > 0)); then echo "review  $name (${age}d, $ahead commits not in $default)"; continue; fi
  fi
  # Slashes stay: this path takes the branch name as it is.
  locked=$(gh api "repos/$REPO/rules/branches/$name" --jq '[.[] | select(.type == "deletion")] | length')
  if ((locked > 0)); then echo "keep    $name (${age}d, a ruleset forbids deletion)"; continue; fi
  if ! ((APPLY)); then echo "delete  $name (${age}d, ${sha:0:7}) [dry run]"; continue; fi
  # Somebody may have pushed since the list was read.
  if [[ $(gh api "repos/$REPO/branches/$enc" --jq .commit.sha) != "$sha" ]]; then
    echo "keep    $name (changed just now)"; continue
  fi
  if gh api -X DELETE "repos/$REPO/git/refs/heads/$name" >/dev/null; then
    echo "deleted $name (was $sha)"
  else
    echo "failed  $name" >&2; failed=1
  fi
done <<<"$branches"
exit "$failed"
