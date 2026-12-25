#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Static contract test for scripts/api-seed-matrix.sh: verifies shell syntax
# and pins that all seeded ciworkflow files live under internal/ciworkflow/
# rather than the repository root.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="${REPO_ROOT}/scripts/api-seed-matrix.sh"

bash -n "${SCRIPT}"

if ! grep -Eq '^SEED_DIR="internal/ciworkflow"$' "${SCRIPT}"; then
  echo "FAIL: api-seed-matrix.sh must set SEED_DIR=\"internal/ciworkflow\"" >&2
  exit 1
fi

if grep -En '(^|[^/])zz_seed_[a-z_]+\.go' "${SCRIPT}" | grep -Ev 'SEED_DIR|rg -q'; then
  echo "FAIL: api-seed-matrix.sh writes or removes a root-level zz_seed_*.go path" >&2
  exit 1
fi

for seed in zz_seed_vet.go zz_seed_lint.go zz_seed_format.go zz_seed_race_test.go zz_seed_cap.go; do
  if ! grep -Fq "\${SEED_DIR}/${seed}" "${SCRIPT}"; then
    echo "FAIL: api-seed-matrix.sh missing \${SEED_DIR}/${seed}" >&2
    exit 1
  fi
done

echo "OK: test-api-seed-matrix.sh passed"
