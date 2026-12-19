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
gql_query='query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){pullRequest(number:$number){reviewThreads(first:100){nodes{isResolved path line}}}}}'
threads_json="$(gh api graphql \
	-F owner="${owner}" \
	-F name="${repo}" \
	-F number="${pr_num}" \
	-f query="${gql_query}" 2>/dev/null || printf '{}')"

unresolved="$(printf '%s' "${threads_json}" | jq '[.data.repository.pullRequest.reviewThreads.nodes[]? | select(.isResolved == false)] | length')"

printf 'PR #%s (%s) state=%s merge=%s head=%s unresolved_threads=%s\n' \
	"${pr_num}" "${pr_url}" "${pr_state}" "${merge_state}" "${head_sha}" "${unresolved}"

printf '%s' "${pr_json}" | jq -r '
  .statusCheckRollup[]?
  | [(.conclusion // .state // "PENDING"), (.name // .context // "unknown")]
  | @tsv
' | sort | awk -F'\t' '{printf "  %-10s %s\n", $1, $2}'
