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
exec bash scripts/check-parity-selftest.sh
