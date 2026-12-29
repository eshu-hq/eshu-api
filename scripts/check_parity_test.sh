#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Wrapper test entrypoint so pre-push test-diff checks recognize the
# parity/depguard self-test suite in scripts/.
set -euo pipefail

cd "$(dirname "$0")/.."
grep -q 'isolated tools/corebootstrap/go.mod requiring eshu/go is allowed' scripts/check-parity-selftest.sh
bash scripts/check-parity.sh
exec bash scripts/check-parity-selftest.sh
