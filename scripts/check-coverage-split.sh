#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Split coverage gate for eshu-hq/eshu-api#890 Wave 2+:
# Runs ONE unit-only `go test -timeout 20m ./... -race -count=1 -covermode=atomic -coverprofile=...`
# pass (or evaluates a pre-generated profile when SPLIT_COV_PROFILE is set for
# selftest), proves fail-closed partition completeness against `go list ./...`
# (SATELLITE_PKGS ∪ MOVED_PKGS == universe, SATELLITE_PKGS ∩ MOVED_PKGS == ∅),
# filters the single coverage profile by exact package path, and enforces all
# three floors read directly from Makefile via `go tool cover -func`:
#   1. combined  >= COVERAGE_FLOOR
#   2. satellite >= SATELLITE_COVERAGE_FLOOR (immutable >= 96.5%)
#   3. moved     >= MOVED_COVERAGE_FLOOR (monotonic ratchet)

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORKDIR="${SPLIT_COV_WORKDIR:-${REPO_ROOT}}"
MAKEFILE="${SPLIT_COV_MAKEFILE:-${WORKDIR}/Makefile}"
PROFILE_OUT="${SPLIT_COV_PROFILE:-}"

if [ ! -f "${MAKEFILE}" ]; then
  echo "FAIL: Makefile not found at ${MAKEFILE}" >&2
  exit 1
fi

# Parse a Makefile variable value, joining backslash-continued lines.
read_make_var() {
  local var_name="$1"
  awk -v name="${var_name}" '
    BEGIN { collecting = 0; val = "" }
    {
      line = $0
      sub(/\r$/, "", line)
      if (!collecting) {
        if (line ~ "^" name "[ \t]*[:?]?=") {
          sub("^" name "[ \t]*[:?]?=[ \t]*", "", line)
          collecting = 1
        } else {
          next
        }
      }
      if (collecting) {
        if (line ~ /\\$/) {
          sub(/\\$/, "", line)
          val = val " " line
        } else {
          val = val " " line
          collecting = 0
          print val
          exit 0
        }
      }
    }
    END {
      if (collecting) {
        print val
      }
    }
  ' "${MAKEFILE}" | sed -E 's/#.*$//; s/^[[:space:]]+//; s/[[:space:]]+$//; s/[[:space:]]+/ /g'
}

COVERAGE_FLOOR="$(read_make_var COVERAGE_FLOOR)"
SATELLITE_COVERAGE_FLOOR="$(read_make_var SATELLITE_COVERAGE_FLOOR)"
MOVED_COVERAGE_FLOOR="$(read_make_var MOVED_COVERAGE_FLOOR)"
SATELLITE_PKGS_RAW="$(read_make_var SATELLITE_PKGS)"
MOVED_PKGS_RAW="$(read_make_var MOVED_PKGS)"

for required_name in COVERAGE_FLOOR SATELLITE_COVERAGE_FLOOR MOVED_COVERAGE_FLOOR SATELLITE_PKGS_RAW; do
  if [ -z "${!required_name}" ]; then
    echo "FAIL: ${required_name} is missing or empty in ${MAKEFILE}" >&2
    exit 1
  fi
done

# Validate numeric floors.
for floor_name in COVERAGE_FLOOR SATELLITE_COVERAGE_FLOOR MOVED_COVERAGE_FLOOR; do
  if ! [[ "${!floor_name}" =~ ^[0-9]+(\.[0-9]+)?$ ]]; then
    echo "FAIL: ${floor_name}=${!floor_name} is not a valid number" >&2
    exit 1
  fi
done

tmpdir="$(mktemp -d)"
trap 'rm -rf -- "${tmpdir}"' EXIT

cd "${WORKDIR}"

# 1. Fail-closed completeness check against `go list ./...` universe.
# Nested modules (coreserveconsumer, contracts/upstream, tools/corebootstrap)
# have their own go.mod so `go list ./...` excludes them automatically; we also
# guard explicitly against any nested-module package slipping in.
go list ./... \
  | awk '!/\/(coreserveconsumer|contracts\/upstream|tools\/corebootstrap)(\/|$)/' \
  | LC_ALL=C sort -u >"${tmpdir}/universe.txt"

if [ ! -s "${tmpdir}/universe.txt" ]; then
  echo "FAIL: go list ./... returned empty package universe" >&2
  exit 1
fi

read -r -a sat_patterns <<<"${SATELLITE_PKGS_RAW}"
if [ "${#sat_patterns[@]}" -eq 0 ]; then
  echo "FAIL: SATELLITE_PKGS resolved to zero patterns" >&2
  exit 1
fi
go list "${sat_patterns[@]}" | LC_ALL=C sort -u >"${tmpdir}/satellite.txt"

: >"${tmpdir}/moved.txt"
if [ -n "${MOVED_PKGS_RAW}" ]; then
  read -r -a moved_patterns <<<"${MOVED_PKGS_RAW}"
  if [ "${#moved_patterns[@]}" -gt 0 ]; then
    go list "${moved_patterns[@]}" | LC_ALL=C sort -u >"${tmpdir}/moved.txt"
  fi
fi

# Check disjointness: SATELLITE_PKGS ∩ MOVED_PKGS == ∅.
LC_ALL=C comm -12 "${tmpdir}/satellite.txt" "${tmpdir}/moved.txt" >"${tmpdir}/overlap.txt"
if [ -s "${tmpdir}/overlap.txt" ]; then
  echo "FAIL: completeness violation — packages listed in both SATELLITE_PKGS and MOVED_PKGS:" >&2
  cat "${tmpdir}/overlap.txt" >&2
  exit 1
fi

# Check completeness: SATELLITE_PKGS ∪ MOVED_PKGS == universe.
LC_ALL=C sort -u "${tmpdir}/satellite.txt" "${tmpdir}/moved.txt" >"${tmpdir}/union.txt"

LC_ALL=C comm -23 "${tmpdir}/universe.txt" "${tmpdir}/union.txt" >"${tmpdir}/unclassified.txt"
if [ -s "${tmpdir}/unclassified.txt" ]; then
  echo "FAIL: completeness violation — unclassified packages in universe (missing from SATELLITE_PKGS and MOVED_PKGS):" >&2
  cat "${tmpdir}/unclassified.txt" >&2
  exit 1
fi

LC_ALL=C comm -13 "${tmpdir}/universe.txt" "${tmpdir}/union.txt" >"${tmpdir}/extra.txt"
if [ -s "${tmpdir}/extra.txt" ]; then
  echo "FAIL: completeness violation — packages classified outside universe:" >&2
  cat "${tmpdir}/extra.txt" >&2
  exit 1
fi

# 2. Single test run (unless a pre-generated profile was provided for selftest).
if [ -n "${PROFILE_OUT}" ]; then
  if [ ! -f "${PROFILE_OUT}" ]; then
    echo "FAIL: SPLIT_COV_PROFILE not found at ${PROFILE_OUT}" >&2
    exit 1
  fi
  cover_profile="${PROFILE_OUT}"
else
  cover_profile="${WORKDIR}/coverage.out"
  # Unit-only, no DSN, single run with -timeout 20m so large packages like
  # ./api do not hit Go's default 10m per-package cap under -race on GHA.
  env -u ESHU_TEST_PG_DSN -u ESHU_TEST_NEO4J_URI -u ESHU_POSTGRES_DSN -u ESHU_POSTGRES_TEST_DSN \
    CGO_CFLAGS="${CGO_CFLAGS:--std=gnu17}" \
    go test -timeout 20m ./... -race -count=1 -covermode=atomic -coverprofile="${cover_profile}"
fi

# Verify every coverage profile package belongs to universe and split into
# satellite.out and moved.out in one awk pass.
if ! awk \
  -v sat_file="${tmpdir}/satellite.txt" \
  -v moved_file="${tmpdir}/moved.txt" \
  -v sat_out="${tmpdir}/satellite.coverage.out" \
  -v moved_out="${tmpdir}/moved.coverage.out" '
  BEGIN {
    while ((getline p < sat_file) > 0) sat[p] = 1
    close(sat_file)
    while ((getline p < moved_file) > 0) moved[p] = 1
    close(moved_file)
  }
  NR == 1 {
    if ($0 !~ /^mode: /) {
      print "FAIL: coverage profile missing mode header" > "/dev/stderr"
      exit 1
    }
    print $0 > sat_out
    print $0 > moved_out
    next
  }
  {
    file = $1
    sub(/:.*/, "", file)
    pkg = file
    sub(/\/[^\/]+$/, "", pkg)
    if (pkg in sat) {
      print $0 > sat_out
    } else if (pkg in moved) {
      print $0 > moved_out
    } else {
      printf "FAIL: completeness violation — coverage profile contains unclassified package %s\n", pkg > "/dev/stderr"
      bad = 1
    }
  }
  END {
    if (bad) exit 1
  }
' "${cover_profile}"; then
  exit 1
fi

extract_total_pct() {
  local profile="$1"
  local label="$2"
  local pct
  pct="$(go tool cover -func="${profile}" | awk '/^total:/ {gsub(/%/, "", $3); print $3}')"
  if ! [[ "${pct}" =~ ^[0-9]+(\.[0-9]+)?$ ]]; then
    echo "FAIL: could not parse total coverage for ${label} from ${profile} (got: ${pct})" >&2
    exit 1
  fi
  printf '%s' "${pct}"
}

check_floor() {
  local label="$1"
  local total="$2"
  local floor="$3"
  echo "coverage [${label}]: total=${total}% floor=${floor}%"
  if ! awk -v t="${total}" -v f="${floor}" 'BEGIN { exit (t + 0 < f + 0) ? 1 : 0 }'; then
    echo "FAIL: ${label} coverage ${total}% is below floor ${floor}%" >&2
    return 1
  fi
  return 0
}

if [ -z "${SPLIT_COV_QUIET:-}" ]; then
  go tool cover -func="${cover_profile}" | tail -n 30
fi

combined_total="$(extract_total_pct "${cover_profile}" "combined")"
sat_total="$(extract_total_pct "${tmpdir}/satellite.coverage.out" "satellite")"

status=0
check_floor "combined" "${combined_total}" "${COVERAGE_FLOOR}" || status=1
check_floor "satellite" "${sat_total}" "${SATELLITE_COVERAGE_FLOOR}" || status=1

if [ -s "${tmpdir}/moved.txt" ]; then
  moved_lines="$(wc -l <"${tmpdir}/moved.coverage.out")"
  if [ "${moved_lines}" -le 1 ]; then
    echo "FAIL: MOVED_PKGS is non-empty but produced zero coverage statements" >&2
    status=1
  else
    moved_total="$(extract_total_pct "${tmpdir}/moved.coverage.out" "moved")"
    check_floor "moved" "${moved_total}" "${MOVED_COVERAGE_FLOOR}" || status=1
  fi
else
  echo "coverage [moved]: no moved packages yet (floor=${MOVED_COVERAGE_FLOOR}%)"
fi

exit "${status}"
