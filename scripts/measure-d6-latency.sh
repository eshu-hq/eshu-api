#!/usr/bin/env bash
# D6 read-latency gate (Refs eshu-hq/eshu#9669, part of #6707).
#
# Absolute terminated-read budget (hermetic stub) (#830): post-P8
# there is no relay left to compare against, so this gate no
# longer compares terminated legs against a relay. Each leg runs
# against the hermetic in-process stub core through the full
# production chain (-count=5, median ns/op) and must stay within
# its per-leg pinned absolute budget. The numbers isolate
# dest-side cost (wave gate + family authorizer + telemetry),
# not core or network time.
#
# Budget method: budget = baseline_ns x 1.50 per leg. baseline_ns
# is pinned in the check_leg calls below from the first green
# run: local median measured on Apple Silicon (M-series) x 2.5
# CI-runner factor for slower GitHub Actions ubuntu runners,
# rounded up to the nearest 100 ns. The 1.50 headroom is kept
# from the retired comparative ratio. FAIL on missing
# samples (no median) or a median past its budget. Re-pin
# baselines only from a green run.
#
# Usage: bash scripts/measure-d6-latency.sh
# Needs: go (version in go.mod).
set -euo pipefail

cd "$(dirname "$0")/.."

bench() {
  go test ./api/ -run '^$' -bench "$1" -benchtime=2000x -count=5 2>/dev/null | \
    awk '$1 ~ /^Benchmark/ && $4 == "ns/op" {print $3}'
}

median() {
  sort -n | awk '{a[NR]=$1} END {if (NR==0) exit; if (NR%2==1) print a[(NR+1)/2]; else print (a[NR/2]+a[NR/2+1])/2}'
}

check_leg() {
  local leg="$1" terminated="$2" baseline_ns="$3"
  if [[ -z "$terminated" ]]; then
    echo "FAIL: no benchmark samples for leg ${leg}" >&2
    exit 1
  fi
  # Absolute terminated-read budget (#830): budget = pinned baseline x 1.50.
  # baseline_ns is pinned per leg in the check_leg calls below from the
  # first green run (local median measured on Apple Silicon x 2.5
  # CI-runner factor, rounded up to the nearest 100 ns; see header).
  local budget_ns
  budget_ns="$(awk -v b="$baseline_ns" 'BEGIN {printf "%d", b*1.5}')"
  local over
  over="$(awk -v t="$terminated" -v b="$budget_ns" 'BEGIN {print (t > b) ? 1 : 0}')"
  echo "leg ${leg}: terminated=${terminated}ns baseline=${baseline_ns}ns budget=${budget_ns}ns (absolute, hermetic stub)"
  if [[ "$over" == "1" ]]; then
    echo "FAIL: terminated leg ${leg} regresses past its absolute budget ${budget_ns}ns" >&2
    exit 1
  fi
}

term_status="$(bench 'BenchmarkD6TerminatedRead/status' | median)"
term_supply="$(bench 'BenchmarkD6TerminatedRead/supply' | median)"
term_operations="$(bench 'BenchmarkD6ExtraTerminatedRead/operations' | median)"
term_index_status="$(bench 'BenchmarkD6ExtraTerminatedRead/index-status' | median)"
term_status_index="$(bench 'BenchmarkD6ExtraTerminatedRead/status-index' | median)"

check_leg status "$term_status" 6300
check_leg supply "$term_supply" 6300
check_leg extra-operations "$term_operations" 7200
check_leg extra-index-status "$term_index_status" 6600
check_leg extra-status-index "$term_status_index" 6200

echo "d6-latency: all legs within budget"
