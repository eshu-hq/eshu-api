#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Red/green self-test for scripts/check-coverage-split.sh.
# Constructs a real synthetic Go module in a temp directory so `go list ./...`
# and `go tool cover -func` execute for real against synthetic coverage.out
# fixtures, proving PASS plus all four failure modes:
#   1. combined below COVERAGE_FLOOR
#   2. satellite below SATELLITE_COVERAGE_FLOOR
#   3. moved below MOVED_COVERAGE_FLOOR
#   4. completeness violations (unclassified package, overlapping package,
#      and unclassified package inside coverage.out)

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SPLIT_SCRIPT="${REPO_ROOT}/scripts/check-coverage-split.sh"

tmpdir="$(mktemp -d)"
trap 'rm -rf -- "${tmpdir}"' EXIT

# Build a small synthetic module with two packages (sat, moved), each having
# 10 single-statement functions (so exact percentages are clean multiples of 10%).
moddir="${tmpdir}/mod"
mkdir -p "${moddir}/sat" "${moddir}/moved"

cat >"${moddir}/go.mod" <<'EOF'
module example.com/splitcovtest

go 1.24
EOF

write_pkg() {
  local dir="$1"
  local pkg="$2"
  local file="${dir}/${pkg}.go"
  {
    printf 'package %s\n\n' "${pkg}"
    for i in $(seq 1 10); do
      printf 'func F%d(x int) int {\n\treturn x + %d\n}\n' "${i}" "${i}"
    done
  } >"${file}"
}

write_pkg "${moddir}/sat" "sat"
write_pkg "${moddir}/moved" "moved"

# Generate a synthetic coverage.out with exact hit counts out of 10 statements
# in sat (weighted by sat_stmts_per_fn) and 10 statements in moved (weighted by
# moved_stmts_per_fn). Line numbers match write_pkg:
#   func F1: line 3 header, line 4 body, line 5 brace (stride 3 lines per func)
write_profile() {
  local out="$1"
  local sat_hits="$2"
  local sat_weight="$3"
  local moved_hits="$4"
  local moved_weight="$5"
  {
    echo "mode: atomic"
    for i in $(seq 1 10); do
      local start_line=$((3 + (i - 1) * 3))
      local end_line=$((start_line + 2))
      local sat_cnt=0
      if [ "${i}" -le "${sat_hits}" ]; then sat_cnt=1; fi
      printf 'example.com/splitcovtest/sat/sat.go:%d.18,%d.2 %d %d\n' \
        "${start_line}" "${end_line}" "${sat_weight}" "${sat_cnt}"
      local moved_cnt=0
      if [ "${i}" -le "${moved_hits}" ]; then moved_cnt=1; fi
      printf 'example.com/splitcovtest/moved/moved.go:%d.18,%d.2 %d %d\n' \
        "${start_line}" "${end_line}" "${moved_weight}" "${moved_cnt}"
    done
  } >"${out}"
}

write_makefile() {
  local out="$1"
  local comb="$2"
  local sat="$3"
  local moved="$4"
  local sat_pkgs="$5"
  local moved_pkgs="$6"
  cat >"${out}" <<EOF
COVERAGE_FLOOR ?= ${comb}
SATELLITE_COVERAGE_FLOOR ?= ${sat}
MOVED_COVERAGE_FLOOR ?= ${moved}
SATELLITE_PKGS := ${sat_pkgs}
MOVED_PKGS := ${moved_pkgs}
EOF
}

run_case() {
  local name="$1"
  local want_rc="$2"
  local want_pattern="$3"
  local mk="$4"
  local prof="$5"
  local out_file="${tmpdir}/case.out"

  set +e
  SPLIT_COV_WORKDIR="${moddir}" \
    SPLIT_COV_MAKEFILE="${mk}" \
    SPLIT_COV_PROFILE="${prof}" \
    SPLIT_COV_QUIET=1 \
    bash "${SPLIT_SCRIPT}" >"${out_file}" 2>&1
  local rc=$?
  set -e

  if [ "${rc}" -ne "${want_rc}" ]; then
    echo "SELFTEST FAIL [${name}]: exit=${rc}, want ${want_rc}" >&2
    cat "${out_file}" >&2
    exit 1
  fi
  if [ -n "${want_pattern}" ] && ! grep -qE "${want_pattern}" "${out_file}"; then
    echo "SELFTEST FAIL [${name}]: output did not match /${want_pattern}/" >&2
    cat "${out_file}" >&2
    exit 1
  fi
  echo "SELFTEST PASS [${name}]"
}

# Case 1a: PASS quiet (sat=100% >= 96.5%, moved=80% >= 70.0%, combined=90% >= 85.0%)
write_makefile "${tmpdir}/mk.pass" "85.0" "96.5" "70.0" "./sat" "./moved"
write_profile "${tmpdir}/prof.pass" 10 1 8 1
run_case "green-pass" 0 "coverage \[combined\]: total=90\.0%" "${tmpdir}/mk.pass" "${tmpdir}/prof.pass"

# Case 1b: PASS default (non-quiet) mode — regression guard against stdout pollution
# corrupting combined_total capture.
set +e
SPLIT_COV_WORKDIR="${moddir}" \
  SPLIT_COV_MAKEFILE="${tmpdir}/mk.pass" \
  SPLIT_COV_PROFILE="${tmpdir}/prof.pass" \
  bash "${SPLIT_SCRIPT}" >"${tmpdir}/verbose.out" 2>&1
verbose_rc=$?
set -e
if [ "${verbose_rc}" -ne 0 ] || ! grep -qE "coverage \[combined\]: total=90\.0%" "${tmpdir}/verbose.out"; then
  echo "SELFTEST FAIL [green-pass-verbose]: exit=${verbose_rc}" >&2
  cat "${tmpdir}/verbose.out" >&2
  exit 1
fi
echo "SELFTEST PASS [green-pass-verbose]"

# Case 2: FAIL combined ONLY (sat=100% >= 96.5% [10 stmts], moved=70% >= 70.0% [50 stmts] -> combined=75.0% < 85.0%)
write_makefile "${tmpdir}/mk.comb" "85.0" "96.5" "70.0" "./sat" "./moved"
write_profile "${tmpdir}/prof.comb" 10 1 7 5
run_case "fail-combined" 1 "FAIL: combined coverage 75\.0% is below floor 85\.0%" "${tmpdir}/mk.comb" "${tmpdir}/prof.comb"

# Case 3: FAIL satellite ONLY (sat=90% < 96.5%, moved=90% >= 70.0%, combined=90% >= 85.0%)
write_makefile "${tmpdir}/mk.sat" "85.0" "96.5" "70.0" "./sat" "./moved"
write_profile "${tmpdir}/prof.sat" 9 1 9 1
run_case "fail-satellite" 1 "FAIL: satellite coverage 90\.0% is below floor 96\.5%" "${tmpdir}/mk.sat" "${tmpdir}/prof.sat"

# Case 4: FAIL moved ONLY (sat=100% [70 stmts], moved=60% [30 stmts] -> combined=88.0% >= 85.0%, moved < 70.0%)
write_makefile "${tmpdir}/mk.moved" "85.0" "96.5" "70.0" "./sat" "./moved"
write_profile "${tmpdir}/prof.moved" 10 7 6 3
run_case "fail-moved" 1 "FAIL: moved coverage 60\.0% is below floor 70\.0%" "${tmpdir}/mk.moved" "${tmpdir}/prof.moved"

# Case 5a: FAIL completeness (unclassified package: ./moved omitted)
write_makefile "${tmpdir}/mk.unclass" "85.0" "96.5" "70.0" "./sat" ""
run_case "fail-completeness-unclassified" 1 "FAIL: completeness violation — unclassified packages" "${tmpdir}/mk.unclass" "${tmpdir}/prof.pass"

# Case 5b: FAIL completeness (overlap: ./sat in both SATELLITE_PKGS and MOVED_PKGS)
write_makefile "${tmpdir}/mk.overlap" "85.0" "96.5" "70.0" "./sat" "./sat ./moved"
run_case "fail-completeness-overlap" 1 "FAIL: completeness violation — packages listed in both" "${tmpdir}/mk.overlap" "${tmpdir}/prof.pass"

# Case 5c: FAIL completeness (unclassified package inside coverage.out)
cp "${tmpdir}/prof.pass" "${tmpdir}/prof.extra"
echo "example.com/splitcovtest/rogue/rogue.go:1.1,2.2 1 1" >>"${tmpdir}/prof.extra"
run_case "fail-completeness-profile-rogue" 1 "FAIL: completeness violation — coverage profile contains unclassified package" "${tmpdir}/mk.pass" "${tmpdir}/prof.extra"

echo "OK: check-coverage-split selftest passed all 8 cases"
