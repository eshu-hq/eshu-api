#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Red/green self-test for scripts/check-parity.sh (Zero-Core / Zero-Parser /
# Pure-Go depguard). Runs completely offline using isolated scratch Go modules
# and leaves the repository tree untouched.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
GATE="${SCRIPT_DIR}/check-parity.sh"

if [ ! -f "${GATE}" ]; then
  echo "FAIL: depguard script not found at ${GATE}" >&2
  exit 1
fi

tmpdir="$(mktemp -d)"
trap 'rm -rf -- "${tmpdir}"' EXIT

pass_count=0
fail_count=0

# make_clean_repo creates a minimal valid pure-Go scratch module that satisfies
# every invariant enforced by scripts/check-parity.sh.
make_clean_repo() {
  local dir="$1"
  mkdir -p "${dir}/cmd/eshu-api" "${dir}/cmd/eshu-api-l2-preflight" "${dir}/api" "${dir}/internal/probe"
  cat >"${dir}/go.mod" <<'EOF'
module github.com/eshu-hq/eshu-api

go 1.26.12
EOF
  : >"${dir}/go.sum"
  cat >"${dir}/cmd/eshu-api/main.go" <<'EOF'
package main

func main() {}
EOF
  cat >"${dir}/cmd/eshu-api-l2-preflight/main.go" <<'EOF'
package main

func main() {}
EOF
  cat >"${dir}/api/api.go" <<'EOF'
package api

const OK = true
EOF
  cat >"${dir}/internal/probe/probe.go" <<'EOF'
package probe

const OK = true
EOF
}

expect_pass() {
  local name="$1"
  local dir="$2"
  local out
  if out="$(PARITY_REPO_ROOT="${dir}" bash "${GATE}" 2>&1)"; then
    echo "PASS [green]: ${name}"
    pass_count=$((pass_count + 1))
  else
    echo "FAIL [expected green, got red]: ${name}" >&2
    printf '%s\n' "${out}" >&2
    fail_count=$((fail_count + 1))
  fi
}

expect_fail() {
  local name="$1"
  local dir="$2"
  local expected_re="$3"
  local out
  if out="$(PARITY_REPO_ROOT="${dir}" bash "${GATE}" 2>&1)"; then
    echo "FAIL [expected red, got green]: ${name}" >&2
    printf '%s\n' "${out}" >&2
    fail_count=$((fail_count + 1))
    return
  fi
  if printf '%s\n' "${out}" | grep -Eq "${expected_re}"; then
    echo "PASS [red]:   ${name}"
    pass_count=$((pass_count + 1))
  else
    echo "FAIL [red with unexpected diagnostic]: ${name} (want /${expected_re}/)" >&2
    printf '%s\n' "${out}" >&2
    fail_count=$((fail_count + 1))
  fi
}

# 1. Green: clean scratch pure-Go module.
d="${tmpdir}/clean"
make_clean_repo "${d}"
expect_pass "clean pure-Go scratch module" "${d}"

# 2. Green: isolated tools/corebootstrap/go.mod referencing coreserve is allowed.
d="${tmpdir}/with-corebootstrap"
make_clean_repo "${d}"
mkdir -p "${d}/tools/corebootstrap"
cat >"${d}/tools/corebootstrap/go.mod" <<'EOF'
module github.com/eshu-hq/eshu-api/tools/corebootstrap

go 1.26.12

require github.com/eshu-hq/eshu/go/coreserve v0.9.29
EOF
expect_pass "isolated tools/corebootstrap/go.mod allowed" "${d}"

# 3. Red: root go.mod requires github.com/eshu-hq/eshu/go/coreserve.
d="${tmpdir}/bad-coreserve"
make_clean_repo "${d}"
printf '\nrequire github.com/eshu-hq/eshu/go/coreserve v0.9.29\n' >>"${d}/go.mod"
expect_fail "reject root go.mod requiring eshu/go/coreserve" "${d}" "banned core module"

# 4. Red: root go.mod requires github.com/eshu-hq/eshu/go.
d="${tmpdir}/bad-core-go"
make_clean_repo "${d}"
printf '\nrequire github.com/eshu-hq/eshu/go v0.0.0-20261224135937-495ec0002259\n' >>"${d}/go.mod"
expect_fail "reject root go.mod requiring eshu/go" "${d}" "banned core module"

# 5. Red: root go.mod requires github.com/eshu-hq/eshu/go/apilib.
d="${tmpdir}/bad-apilib"
make_clean_repo "${d}"
printf '\nrequire github.com/eshu-hq/eshu/go/apilib v0.5.2\n' >>"${d}/go.mod"
expect_fail "reject root go.mod requiring eshu/go/apilib" "${d}" "banned core module"

# 6. Red: root go.mod requires parser/CGo modules (tree-sitter, go-sitter-forest, hcl, cty).
for mod in \
  "github.com/tree-sitter/go-tree-sitter v0.25.0" \
  "github.com/alexaandru/go-sitter-forest/perl v1.9.9" \
  "github.com/hashicorp/hcl/v2 v2.24.0" \
  "github.com/zclconf/go-cty v1.18.0"; do
  slug="$(printf '%s' "${mod}" | tr '/ .' '---')"
  d="${tmpdir}/bad-parser-${slug}"
  make_clean_repo "${d}"
  printf '\nrequire %s\n' "${mod}" >>"${d}/go.mod"
  expect_fail "reject root go.mod requiring ${mod%% *}" "${d}" "banned parser/CGo module"
done

# 7. Red: root go.mod contains single-line or block replace directive.
d="${tmpdir}/bad-replace-single"
make_clean_repo "${d}"
printf '\nreplace example.com/foo => ./localfoo\n' >>"${d}/go.mod"
expect_fail "reject single-line replace directive in go.mod" "${d}" "forbidden replace directive"

d="${tmpdir}/bad-replace-block"
make_clean_repo "${d}"
printf '\nreplace (\n\texample.com/foo => ./localfoo\n)\n' >>"${d}/go.mod"
expect_fail "reject block replace directive in go.mod" "${d}" "forbidden replace directive"

# 8. Red: go.sum contains stale core or parser hash entry.
d="${tmpdir}/bad-gosum"
make_clean_repo "${d}"
printf 'github.com/tree-sitter/go-tree-sitter v0.25.0 h1:fake=\n' >"${d}/go.sum"
expect_fail "reject banned parser entry in go.sum" "${d}" "go\.sum references banned parser/CGo module"

# 9. Red: resurrected retired parity artifacts.
d="${tmpdir}/bad-coreserveconsumer"
make_clean_repo "${d}"
mkdir -p "${d}/coreserveconsumer"
expect_fail "reject resurrected coreserveconsumer/" "${d}" "retired parity artifact coreserveconsumer"

d="${tmpdir}/bad-contracts-upstream"
make_clean_repo "${d}"
mkdir -p "${d}/contracts/upstream"
expect_fail "reject resurrected contracts/upstream/" "${d}" "retired parity artifact contracts/upstream"

# 10. Red: sneaky nested module outside tools/corebootstrap/ referencing eshu/go.
d="${tmpdir}/bad-nested-mod"
make_clean_repo "${d}"
mkdir -p "${d}/tools/sneaky"
cat >"${d}/tools/sneaky/go.mod" <<'EOF'
module github.com/eshu-hq/eshu-api/tools/sneaky

go 1.26.12

require github.com/eshu-hq/eshu/go/coreserve v0.9.29
EOF
expect_fail "reject nested go.mod outside tools/corebootstrap/ referencing eshu/go" "${d}" "nested module tools/sneaky/go.mod"

# 11. Red: sneaky nested module outside tools/corebootstrap/ referencing parser/CGo modules.
for mod in \
  "github.com/tree-sitter/go-tree-sitter v0.25.0" \
  "github.com/alexaandru/go-sitter-forest/perl v1.9.9" \
  "github.com/hashicorp/hcl/v2 v2.24.0" \
  "github.com/zclconf/go-cty v1.18.0"; do
  slug="$(printf '%s' "${mod}" | tr '/ .' '---')"
  d="${tmpdir}/bad-nested-parser-${slug}"
  make_clean_repo "${d}"
  mkdir -p "${d}/tools/sneaky-parser"
  cat >"${d}/tools/sneaky-parser/go.mod" <<EOF
module github.com/eshu-hq/eshu-api/tools/sneaky-parser

go 1.26.12

require ${mod}
EOF
  expect_fail "reject nested go.mod outside tools/corebootstrap/ requiring ${mod%% *}" "${d}" "nested module tools/sneaky-parser/go.mod references banned parser/CGo module"
done

# 12. Red: CGo import breaks pure-Go CGO_ENABLED=0 build.
d="${tmpdir}/bad-cgo"
make_clean_repo "${d}"
cat >"${d}/cmd/eshu-api/main.go" <<'EOF'
package main

import "C"

func main() {}
EOF
expect_fail "reject CGo-dependent ./cmd/eshu-api under CGO_ENABLED=0" "${d}" "CGO_ENABLED=0 go build ./cmd/eshu-api failed"

# 13. Green: real repository tree.
expect_pass "real eshu-api repository tree" "${REPO_ROOT}"

echo "selftest summary: ${pass_count} passed, ${fail_count} failed"
if [ "${fail_count}" -ne 0 ]; then
  exit 1
fi
