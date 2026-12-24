#!/usr/bin/env bash
# Tests check-compat.sh on a copy of docs/api/swagger.json in a throwaway
# repository: one that breaks clients must fail, an addition must pass.
set -Eeuo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source_spec="$here/../../docs/api/swagger.json"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
spec=docs/api/swagger.json
host='.paths["/api/v1/managed/hosts/{id}"]'
submit='.paths["/api/v1/managed/operations"].post'

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.invalid
unset GIT_DIR GIT_INDEX_FILE GIT_WORK_TREE

# run NAME WANT TITLE BASE_FILTER HEAD_FILTER [TEXT]: releases the description,
# merges BASE_FILTER's change after it, then checks HEAD_FILTER's change on top.
# WANT is pass or fail; TEXT must be in the output.
run() {
  local name="$1" want="$2" title="$3" before="$4" change="$5" text="${6:-}" repo="$work/$1" got=pass
  mkdir -p "$repo/docs/api"
  git -C "$repo" init -q
  cp "$source_spec" "$repo/$spec"
  git -C "$repo" add . && git -C "$repo" commit -qm release && git -C "$repo" tag v1.2.3
  jq "$before" "$source_spec" >"$repo/$spec"
  git -C "$repo" commit -qam base --allow-empty
  jq "$before | $change" "$source_spec" >"$repo/$spec"
  (cd "$repo" && BASE=HEAD PR_TITLE="$title" "$here/check-compat.sh") >"$repo.log" 2>&1 || got=fail
  if [[ "$got" != "$want" ]] || ! grep -qF -- "$text" "$repo.log"; then
    echo "FAIL $name: $got, want $want with \"$text\""
    sed 's/^/    /' "$repo.log"
    return 1
  fi
  echo "ok   $name"
}

jobs=()
failed=0
check() { run "$@" & jobs+=("$!"); }
finish() {
  for job in "${jobs[@]}"; do wait "$job" || failed=1; done
  jobs=()
}

# The first run alone, so that oasdiff is built once.
run removed_route fail "feat: x" . "del($host.delete)" "DELETE /api/v1/managed/hosts/{id}"
check removed_response_field fail "feat: x" . 'del(.definitions["resource.Operation"].properties.status)' status
check removed_request_field fail "feat: x" . 'del(.definitions["managedresource.operationRequest"].properties.reason)' reason
check removed_query fail "feat: x" . "$host.delete.parameters |= map(select(.name != \"confirmEnvironment\"))" confirmEnvironment
check removed_error_code fail "feat: x" . "del($host.delete.responses[\"409\"])" 409
check removed_success_code fail "feat: x" . "$submit.responses |= (.[\"201\"] = .[\"202\"] | del(.[\"202\"]))" 202
check new_required_query fail "feat: x" . "$host.get.parameters += [{name: \"why\", in: \"query\", type: \"string\", required: true}]" why
finish
check no_title fail "" . "del($host.delete)"
check mark_in_the_text fail "feat: drop it!: now" . "del($host.delete)"
check announced pass "feat(api)!: drop it" . "del($host.delete)" "The pull request title says that it is breaking"
check broken_before pass "feat: x" "del($host.delete)" "$host.get.summary = \"Changed\"" "Clients of v1.2.3 keep working"
check broken_before_and_now fail "feat: x" "del($host.delete)" "del($host.get)" "GET /api/v1/managed/hosts/{id}"
check added pass "feat: x" . ".paths[\"/api/v1/new\"] = $host | $submit.responses[\"418\"] = {description: \"New\"}
  | .definitions[\"resource.Operation\"].properties.extra = {type: \"string\"}
  | .definitions[\"managedresource.operationRequest\"].properties.extra = {type: \"string\"}
  | .definitions[\"resource.OperationState\"].enum += [\"new\"]
  | $host.get.parameters += [{name: \"extra\", in: \"query\", type: \"string\"}]" "Clients of v1.2.3 keep working"
check unchanged pass "feat: x" . . "nothing to compare"
check unknown_word fail "feat: x" . "$host.get.parameters[0].allowEmptyValue = true" "openapi3.jq does not know"
finish
exit "$failed"
