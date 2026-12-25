#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
set -euo pipefail

script="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/api-seed-matrix.sh"

# 1. Valid bash syntax.
bash -n "${script}"

# 2. Seed directory targets internal/ciworkflow.
if ! awk '$0 == "SEED_DIR=\"internal/ciworkflow\"" { found = 1; exit 0 } END { exit !found }' "${script}"; then
	echo "FAIL: ${script} must define SEED_DIR=\"internal/ciworkflow\"" >&2
	exit 1
fi

# 3. Every seed is written and cleaned up under ${SEED_DIR}/.
seeds=(
	zz_seed_vet.go
	zz_seed_lint.go
	zz_seed_format.go
	zz_seed_race_test.go
	zz_seed_cap.go
)
for seed in "${seeds[@]}"; do
	prefixed="\"\${SEED_DIR}/${seed}\""
	if ! awk -v pat="${prefixed}" 'index($0, pat) { found = 1; exit 0 } END { exit !found }' "${script}"; then
		echo "FAIL: ${script} missing ${prefixed}" >&2
		exit 1
	fi
	if ! awk -v pat="rm -f ${prefixed}" 'index($0, pat) { found = 1; exit 0 } END { exit !found }' "${script}"; then
		echo "FAIL: ${script} missing cleanup rm -f ${prefixed}" >&2
		exit 1
	fi
done

# 4. Zero unprefixed root zz_seed_*.go paths (excluding SEED_DIR and log-match lines).
bad_lines="$(awk '/(^|[^\/])zz_seed_[a-z_]+\.go/ && !/SEED_DIR|rg -q/ { print NR ":" $0 }' "${script}")"
if [[ -n "${bad_lines}" ]]; then
	echo "FAIL: ${script} references unprefixed root zz_seed_*.go path:" >&2
	echo "${bad_lines}" >&2
	exit 1
fi

echo "PASS: test-api-seed-matrix.sh"
