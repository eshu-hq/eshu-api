# shellcheck shell=bash
# Collector-failures query local compute (satellite eshu-hq/eshu-api#322,
# core merge 826eb8b9d2 of eshu-hq/eshu#11761, migrations 367 and 368).
# The pinned core copies below are the derivation inputs of the
# flag-gated lane: internal/terminalfailure mirrors the class tables,
# BoundedFailureClassForInstance, BoundedFailureOperation, and the window
# cutoff (upstream_parity_test.go), and internal/adminread mirrors the
# list SQL, the reference instance read, and the column grant manifest
# (collectorfailures_upstream_test.go). The live proof executes the
# pinned 367 SQL. Parity evidence only; no copy is a build input.
SRC_SHA_COLLECTOR_FAILURES="826eb8b9d2e7e2d6aaa8eaf63c36398f43c5de2f"

check_file_at "$SRC_SHA_COLLECTOR_FAILURES" "go/internal/storage/postgres/collector_terminal_failure_list.go" \
  "contracts/upstream/collector_terminal_failure_list.go" \
  "524bc57d8d5b36e81e4c87dc69d88c8b50e1a380230376b6af852b3561979162"

check_file_at "$SRC_SHA_COLLECTOR_FAILURES" "go/internal/storage/postgres/workflow_terminal_failure_status.go" \
  "contracts/upstream/workflow_terminal_failure_status.go" \
  "e01ef1ccefcc6e1c6857b80c8fb8e6fd0138793545601c5f185c2be3b93043f7"

check_file_at "$SRC_SHA_COLLECTOR_FAILURES" "go/internal/storage/postgres/workflow_status.go" \
  "contracts/upstream/workflow_status.go" \
  "6fc979627853952b53d8ea25529c5dd5348e53de7eb17ebf4bc0eb711d31ef49"

check_file_at "$SRC_SHA_COLLECTOR_FAILURES" "go/internal/status/collector/terminal_failure_classes.go" \
  "contracts/upstream/status_collector_terminal_failure_classes.go" \
  "4b5d1941aafe0250277bd2cc4d97dafe54cd90e68afde85a94dd0dd33f72f4d3"

check_file_at "$SRC_SHA_COLLECTOR_FAILURES" "go/internal/status/collector/terminal_failure.go" \
  "contracts/upstream/status_collector_terminal_failure.go" \
  "5232357dec29c19ae30e7e88d83cf855f08addcf514718e7732e4777ea073c6d"

check_file_at "$SRC_SHA_COLLECTOR_FAILURES" "go/internal/scope/collector_kind.go" \
  "contracts/upstream/scope_collector_kind.go" \
  "12af0c8da445e9ec846d4ab840ad59940a9a4337c6a46216f547d8ce94e9d72d"

check_file_at "$SRC_SHA_COLLECTOR_FAILURES" "go/internal/coordinator/schedule/derivation.go" \
  "contracts/upstream/schedule_derivation.go" \
  "998c8d8d80d31334a1e6d898f2dbf9fe4bde986c1a92bf41e3646ccd4bcfd338"

check_file_at "$SRC_SHA_COLLECTOR_FAILURES" "go/internal/storage/postgres/migrations/367_collector_instances_projection.sql" \
  "contracts/upstream/367_collector_instances_projection.sql" \
  "e312d2df235da5fe529fa2214795d7ddb99017e962e6f840839028c571911478"

check_file_at "$SRC_SHA_COLLECTOR_FAILURES" "go/internal/storage/postgres/terminal-failure-acknowledgement.md" \
  "contracts/upstream/terminal-failure-acknowledgement.md" \
  "f65cc75a51fbfb1c1922e45bdbbce065a6a8d528e13b0040c4ddfd39b1f50a67"
