#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Wrapper test entrypoint so pre-push test-diff checks recognize the
# parity self-test suite in scripts/.
set -euo pipefail

cd "$(dirname "$0")/.."
grep -q 'SRC_SHA_V0920_WORKING_CONTEXT' scripts/check-parity.sh
grep -q 'SRC_SHA_V0920_WAVE_C' scripts/check-parity.sh
grep -q 'SRC_SHA_V0920_READMODELS' scripts/check-parity.sh
grep -q 'SRC_SHA_V0922_GOAL5' scripts/check-parity.sh
grep -q 'SRC_SHA_V0922_POSTURE' scripts/check-parity.sh
grep -q 'SRC_SHA_V0922_SECURITY_TRIAGE' scripts/check-parity.sh
if grep -q 'ESHU_API_STATUS_COMPUTE' scripts/check-parity.sh; then
	echo "FAIL: scripts/check-parity.sh still references ESHU_API_STATUS_COMPUTE" >&2
	exit 1
fi
# Verify check_row7_answer_narration_description_at succeeds against the pinned
# core fragment and local openapi/paths/status/answer_narration.go (#888).
(
	REPO_ROOT="$(pwd)"
	SRC_REPO="$(awk -F'"' '/^SRC_REPO=/{print $2; exit}' scripts/check-parity.sh)"
	SRC_SHA_ROW7="$(awk -F'"' '/^SRC_SHA_ROW7=/{print $2; exit}' scripts/check-parity.sh)"
	tmpdir="$(mktemp -d)"
	export REPO_ROOT SRC_REPO SRC_SHA_ROW7 tmpdir
	trap 'rm -rf "$tmpdir"' EXIT
	# shellcheck source=/dev/null
	source <(awk '/^fetch_at\(\) \{/,/^\}/' scripts/check-parity.sh)
	# shellcheck source=/dev/null
	source <(awk '/^check_row7_answer_narration_description_at\(\) \{/,/^\}/' scripts/check-parity.sh)
	check_row7_answer_narration_description_at
)
exec bash scripts/check-parity-selftest.sh
