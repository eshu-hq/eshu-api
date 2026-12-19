#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Single-command PR status summary: state, head SHA, check rollup, and
# unresolved review threads (replaces repeated `gh pr view` + `gh api` chains).
#
# Usage:
#   scripts/pr-status.sh [PR_NUMBER]
set -euo pipefail

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
	printf 'Usage: %s [PR_NUMBER]\n' "$0"
	exit 0
fi

command -v gh >/dev/null 2>&1 || {
	printf 'pr-status: gh CLI not found on PATH\n' >&2
	exit 2
}
command -v jq >/dev/null 2>&1 || {
	printf 'pr-status: jq not found on PATH\n' >&2
	exit 2
}

pr_arg=("$@")
pr_json="$(gh pr view "${pr_arg[@]}" --json number,url,state,mergeStateStatus,headRefOid,statusCheckRollup)"

pr_num="$(printf '%s' "${pr_json}" | jq -r '.number')"
pr_url="$(printf '%s' "${pr_json}" | jq -r '.url')"
pr_state="$(printf '%s' "${pr_json}" | jq -r '.state')"
merge_state="$(printf '%s' "${pr_json}" | jq -r '.mergeStateStatus')"
head_sha="$(printf '%s' "${pr_json}" | jq -r '.headRefOid[0:7]')"

owner_repo="$(printf '%s' "${pr_url}" | sed -E 's|^https?://[^/]+/([^/]+/[^/]+)/pull/[0-9]+.*$|\1|')"
owner="${owner_repo%%/*}"
repo="${owner_repo#*/}"

# shellcheck disable=SC2016
gql_query='query($owner:String!,$name:String!,$number:Int!,$endCursor:String){repository(owner:$owner,name:$name){pullRequest(number:$number){reviewThreads(first:100,after:$endCursor){pageInfo{hasNextPage endCursor} nodes{isResolved}}}}}'
if ! threads_pages="$(gh api graphql --paginate \
	-F owner="${owner}" \
	-F name="${repo}" \
	-F number="${pr_num}" \
	-f query="${gql_query}")"; then
	printf 'pr-status: failed to fetch review threads via GraphQL for %s#%s\n' "${owner_repo}" "${pr_num}" >&2
	exit 1
fi

if ! unresolved="$(printf '%s' "${threads_pages}" | jq -s '
  if (length == 0) or any(.[]; (.errors // []) | length > 0) or any(.[]; .data.repository.pullRequest.reviewThreads.nodes == null) then
    error("invalid GraphQL reviewThreads response")
  else
    [.[].data.repository.pullRequest.reviewThreads.nodes[] | select(.isResolved == false)] | length
  end
')"; then
	printf 'pr-status: invalid GraphQL reviewThreads payload for %s#%s\n' "${owner_repo}" "${pr_num}" >&2
	exit 1
fi

printf 'PR #%s (%s) state=%s merge=%s head=%s unresolved_threads=%s\n' \
	"${pr_num}" "${pr_url}" "${pr_state}" "${merge_state}" "${head_sha}" "${unresolved}"

printf '%s' "${pr_json}" | jq -r '
  .statusCheckRollup[]?
  | [(.conclusion // .state // "PENDING"), (.name // .context // "unknown")]
  | @tsv
' | sort | awk -F'\t' '{printf "  %-10s %s\n", $1, $2}'
