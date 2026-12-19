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
	cat <<'JSON'
{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"a.go","line":10},{"isResolved":true,"path":"b.go","line":20}]}}}}}
JSON
	exit 0
fi
exit 1
SH
chmod +x "${tmp}/bin/gh"

out="$(PATH="${tmp}/bin:${PATH}" bash "${script}" 42)"
[[ "${out}" == *"PR #42"* ]] || { echo "FAIL missing PR number: ${out}" >&2; exit 1; }
[[ "${out}" == *"unresolved_threads=1"* ]] || { echo "FAIL unresolved count: ${out}" >&2; exit 1; }
[[ "${out}" == *"SUCCESS"* && "${out}" == *"PENDING"* ]] || { echo "FAIL checks missing: ${out}" >&2; exit 1; }

echo "test-pr-status: PASS"
