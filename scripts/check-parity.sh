#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Offline fail-closed Zero-Core / Zero-Parser / Pure-Go depguard for eshu-api
# (eshu-hq/eshu-api#890 Wave 4).
#
# Proves:
#   1. Root go.mod and go.sum contain zero github.com/eshu-hq/eshu/go*
#      (including /coreserve and /apilib), zero parser/CGo modules
#      (tree-sitter, go-sitter-forest, hashicorp/hcl, zclconf/go-cty),
#      and zero replace directives.
#   2. `go list -m all` and `go list -deps ./...` resolve zero core modules
#      and zero parser/CGo packages (allowing github.com/eshu-hq/eshu-api
#      and github.com/eshu-hq/eshu-sdk/*).
#   3. Pure-Go builds succeed with CGO_ENABLED=0 for ./cmd/eshu-api (and
#      ./cmd/eshu-api-l2-preflight when present).
#   4. Retired parity trees (coreserveconsumer/, contracts/upstream/) stay
#      absent, and any nested go.mod referencing github.com/eshu-hq/eshu/go
#      or banned parser/CGo modules is strictly isolated to
#      tools/corebootstrap/go.mod.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="${PARITY_REPO_ROOT:-$(cd "${SCRIPT_DIR}/.." && pwd)}"

if [ ! -f "${REPO_ROOT}/go.mod" ]; then
  echo "FAIL: root go.mod not found at ${REPO_ROOT}/go.mod" >&2
  exit 1
fi

cd "${REPO_ROOT}"

BANNED_CORE_RE='(^|[[:space:]])github\.com/eshu-hq/eshu(/|[[:space:]]|$)'
BANNED_PARSER_RE='(tree-sitter|go-sitter-forest|hashicorp/hcl|zclconf/go-cty)'
BANNED_PKG_CORE_RE='^github\.com/eshu-hq/eshu(/|$)'

fail=0

# 1. Root go.mod / go.sum static depguard.
check_mod_file() {
  local file="$1"
  [ -f "${file}" ] || return 0

  local hits
  # Strip line comments before scanning so prose comments cannot spoof or hide directives.
  hits="$(awk '{ sub(/\/\/.*$/, ""); print }' "${file}" | grep -En "${BANNED_CORE_RE}" || true)"
  if [ -n "${hits}" ]; then
    echo "FAIL: ${file} references banned core module github.com/eshu-hq/eshu(/go*):" >&2
    printf '%s\n' "${hits}" >&2
    fail=1
  fi

  hits="$(awk '{ sub(/\/\/.*$/, ""); print }' "${file}" | grep -En "${BANNED_PARSER_RE}" || true)"
  if [ -n "${hits}" ]; then
    echo "FAIL: ${file} references banned parser/CGo module:" >&2
    printf '%s\n' "${hits}" >&2
    fail=1
  fi
}

check_mod_file "go.mod"
check_mod_file "go.sum"

replace_hits="$(awk '{ sub(/\/\/.*$/, ""); if ($1 == "replace") print NR ":" $0 }' go.mod || true)"
if [ -n "${replace_hits}" ]; then
  echo "FAIL: root go.mod contains forbidden replace directive(s):" >&2
  printf '%s\n' "${replace_hits}" >&2
  fail=1
fi

# 2. Retired parity artifacts must not be resurrected.
for retired_dir in coreserveconsumer contracts/upstream; do
  if [ -e "${retired_dir}" ]; then
    echo "FAIL: retired parity artifact ${retired_dir} exists; Wave 4 permanently removed it" >&2
    fail=1
  fi
done

# 3. Nested module isolation: only tools/corebootstrap/go.mod may reference
#    github.com/eshu-hq/eshu/go (for live-Postgres test schema DDL bootstrap);
#    no nested go.mod outside tools/corebootstrap/ may reference banned core
#    or parser/CGo modules.
while IFS= read -r modfile; do
  [ -n "${modfile}" ] || continue
  rel="${modfile#./}"
  if [ "${rel}" = "go.mod" ] || [ "${rel}" = "tools/corebootstrap/go.mod" ]; then
    continue
  fi
  nested_hits="$(awk '{ sub(/\/\/.*$/, ""); print }' "${rel}" | grep -En "${BANNED_CORE_RE}" || true)"
  if [ -n "${nested_hits}" ]; then
    echo "FAIL: nested module ${rel} references github.com/eshu-hq/eshu/go (only tools/corebootstrap/go.mod is permitted):" >&2
    printf '%s\n' "${nested_hits}" >&2
    fail=1
  fi
  nested_parser_hits="$(awk '{ sub(/\/\/.*$/, ""); print }' "${rel}" | grep -En "${BANNED_PARSER_RE}" || true)"
  if [ -n "${nested_parser_hits}" ]; then
    echo "FAIL: nested module ${rel} references banned parser/CGo module(s) (only tools/corebootstrap/go.mod is isolated):" >&2
    printf '%s\n' "${nested_parser_hits}" >&2
    fail=1
  fi
done < <(find . -name 'go.mod' -not -path './.git/*' | LC_ALL=C sort)

if [ -f "tools/corebootstrap/go.mod" ]; then
  if ! grep -Eq '^module[[:space:]]+github\.com/eshu-hq/eshu-api/tools/corebootstrap([[:space:]]|$)' tools/corebootstrap/go.mod; then
    echo "FAIL: tools/corebootstrap/go.mod must declare isolated module github.com/eshu-hq/eshu-api/tools/corebootstrap" >&2
    fail=1
  fi
fi

# 4. Resolved Go module graph (`go list -m all`) and package closure (`go list -deps ./...`).
if [ "${fail}" -eq 0 ]; then
  mod_all="$(go list -m all)"
  mod_core_hits="$(printf '%s\n' "${mod_all}" | grep -E "${BANNED_CORE_RE}" || true)"
  if [ -n "${mod_core_hits}" ]; then
    echo "FAIL: go list -m all resolves banned core module(s):" >&2
    printf '%s\n' "${mod_core_hits}" >&2
    fail=1
  fi

  mod_parser_hits="$(printf '%s\n' "${mod_all}" | grep -E "${BANNED_PARSER_RE}" || true)"
  if [ -n "${mod_parser_hits}" ]; then
    echo "FAIL: go list -m all resolves banned parser/CGo module(s):" >&2
    printf '%s\n' "${mod_parser_hits}" >&2
    fail=1
  fi

  deps_all="$(go list -deps ./...)"
  dep_core_hits="$(printf '%s\n' "${deps_all}" | grep -E "${BANNED_PKG_CORE_RE}" || true)"
  if [ -n "${dep_core_hits}" ]; then
    echo "FAIL: go list -deps ./... imports banned core package(s):" >&2
    printf '%s\n' "${dep_core_hits}" >&2
    fail=1
  fi

  dep_parser_hits="$(printf '%s\n' "${deps_all}" | grep -E "${BANNED_PARSER_RE}" || true)"
  if [ -n "${dep_parser_hits}" ]; then
    echo "FAIL: go list -deps ./... imports banned parser/CGo package(s):" >&2
    printf '%s\n' "${dep_parser_hits}" >&2
    fail=1
  fi

  dep_bootstrap_hits="$(printf '%s\n' "${deps_all}" | grep -E '^github\.com/eshu-hq/eshu-api/tools/corebootstrap(/|$)' || true)"
  if [ -n "${dep_bootstrap_hits}" ]; then
    echo "FAIL: root module imports isolated tools/corebootstrap package(s):" >&2
    printf '%s\n' "${dep_bootstrap_hits}" >&2
    fail=1
  fi
fi

# 5. Pure-Go static build proof (CGO_ENABLED=0).
if [ "${fail}" -eq 0 ]; then
  if [ ! -d "./cmd/eshu-api" ]; then
    echo "FAIL: ./cmd/eshu-api directory missing" >&2
    fail=1
  elif ! CGO_ENABLED=0 go build -o /dev/null ./cmd/eshu-api; then
    echo "FAIL: CGO_ENABLED=0 go build ./cmd/eshu-api failed (binary must remain pure Go)" >&2
    fail=1
  fi

  if [ -d "./cmd/eshu-api-l2-preflight" ]; then
    if ! CGO_ENABLED=0 go build -o /dev/null ./cmd/eshu-api-l2-preflight; then
      echo "FAIL: CGO_ENABLED=0 go build ./cmd/eshu-api-l2-preflight failed" >&2
      fail=1
    fi
  fi
fi

if [ "${fail}" -ne 0 ]; then
  exit 1
fi

echo "OK: depguard passed (0 core modules, 0 parser/CGo deps, 0 replace directives, CGO_ENABLED=0 pure-Go build green)"
