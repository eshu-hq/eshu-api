#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
set -euo pipefail

script="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/pr-status.sh"
tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT

mkdir -p "${tmp}/bin"
cat <<'SH' > "${tmp}/bin/gh"
#!/usr/bin/env bash
if [[ "$1" == "pr" && "$2" == "view" ]]; then
	cat <<'JSON'
{"number":42,"url":"https://github.com/eshu-hq/eshu-api/pull/42","state":"OPEN","mergeStateStatus":"CLEAN","headRefOid":"abcdef1234567","statusCheckRollup":[{"name":"ci-complete","conclusion":"SUCCESS"},{"name":"reviewd","state":"PENDING"}]}
JSON
	exit 0
fi
if [[ "$1" == "api" && "$2" == "graphql" ]]; then
	if [[ "${FAKE_GH_GQL_FAIL:-0}" == "1" ]]; then
		echo "rate limit exceeded" >&2
		exit 1
	fi
	# Emit two paginated JSON objects (mirroring `gh api graphql --paginate`)
	cat <<'JSON'
{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":true,"endCursor":"c1"},"nodes":[{"isResolved":false},{"isResolved":true}]}}}}}
{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":false,"endCursor":"c2"},"nodes":[{"isResolved":false}]}}}}}
JSON
	exit 0
fi
exit 1
SH
chmod +x "${tmp}/bin/gh"

# 1. Paginated count sums across pages (2 unresolved across 2 pages)
out="$(PATH="${tmp}/bin:${PATH}" bash "${script}" 42)"
[[ "${out}" == *"PR #42"* ]] || { echo "FAIL missing PR number: ${out}" >&2; exit 1; }
[[ "${out}" == *"unresolved_threads=2"* ]] || { echo "FAIL paginated unresolved count: ${out}" >&2; exit 1; }
[[ "${out}" == *"SUCCESS"* && "${out}" == *"PENDING"* ]] || { echo "FAIL checks missing: ${out}" >&2; exit 1; }

# 2. GraphQL failure MUST fail closed (non-zero, never report unresolved_threads=0)
if err="$(FAKE_GH_GQL_FAIL=1 PATH="${tmp}/bin:${PATH}" bash "${script}" 42 2>&1)"; then
	echo "FAIL expected GraphQL error to exit non-zero, got: ${err}" >&2
	exit 1
fi
[[ "${err}" != *"unresolved_threads=0"* && "${err}" == *"failed to fetch review threads"* ]] || { echo "FAIL bad error output: ${err}" >&2; exit 1; }

echo "test-pr-status: PASS"
