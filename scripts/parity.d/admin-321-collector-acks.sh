# shellcheck shell=bash
# Collector-failures acknowledgements query local compute (satellite
# eshu-hq/eshu-api#321, core merge 826eb8b9d2 of eshu-hq/eshu#11761).
# The pinned core acknowledgement store below is the derivation input of
# the flag-gated lane: internal/adminread mirrors its list SQL, both
# limits, and the ten-column select list behind CollectorAcksGrants
# (collectoracks_upstream_test.go). The class tables, migration 367, and
# the reader doc it also depends on are pinned by
# admin-322-collector-failures.sh. Parity evidence only; no copy is a
# build input.
SRC_SHA_COLLECTOR_ACKS="826eb8b9d2e7e2d6aaa8eaf63c36398f43c5de2f"

check_file_at "$SRC_SHA_COLLECTOR_ACKS" "go/internal/storage/postgres/collector_terminal_failure_ack.go" \
  "contracts/upstream/collector_terminal_failure_ack.go" \
  "1752874ece0f7e5383b96db3ba704d6c74257a931e40394b25db9c633f0e7533"
