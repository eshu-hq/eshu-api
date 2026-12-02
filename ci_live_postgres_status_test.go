// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"strings"
	"testing"
)

// statusDSNLine is the live-postgres-status step env line that sets
// the live DSN, pointed at that job's own service container. The
// status proofs (TestStatusIngestersLive, TestStatusCollectorsLive,
// TestStatusIngesterDetailLive, TestStatusPipelineLive,
// TestStatusCollectorReadinessLive,
// TestStatusFreshnessCausalityLive,
// TestStatusSemanticExtractionLive, TestStatusOperationsLive,
// TestStatusOperatorControlPlaneLive, TestStatusGovernanceLive,
// TestStatusHostedReadinessLive, TestStatusIndexLive)
// run in this sibling job so the
// status family carries its own 5-minute cmd/eshu-api binary clock
// instead of sharing the live-postgres one, the supply-chain
// siblings' arrangement.
const statusDSNLine = "          " + liveDSNEnv + ": postgres://postgres:statuslive@localhost:5432/postgres?sslmode=disable\n"

// TestLivePostgresStatusJobShape pins the status sibling of the
// #540 live-proof lane: it needs the classifier, runs on the
// run-test gate, gets the same digest-pinned throwaway PostgreSQL as
// quarantine-fixtures, points the DSN only at that container, and
// runs only the status live proofs under -race with the C standard
// pin. Since PR5 the job is dual-store: the hosted-readiness and
// index proofs also read a live graph, so the job carries the
// live-neo4j job's pinned Community service and sets
// ESHU_TEST_NEO4J_URI exactly once (ci_live_neo4j_test.go
// registers those proofs here). TestLivePostgresRegistersEveryProof
// (ci_live_postgres_test.go) requires every DSN proof to sit in
// exactly one of the live-postgres lanes.
func TestLivePostgresStatusJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-postgres-status")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-postgres-status must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-postgres-status gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-postgres-status service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, statusDSNLine) != 1 {
		t.Errorf("live-postgres-status must set the DSN exactly once, to the service container:\n%s", statusDSNLine)
	}
	for _, line := range []string{
		liveNeo4jImageLine, liveNeo4jAuthLine, liveNeo4jPortLine, liveNeo4jHealth,
		liveNeo4jURILine, liveNeo4jUserLine, liveNeo4jPassLine,
	} {
		if n := strings.Count(body, line); n != 1 {
			t.Errorf("live-postgres-status carries %q %d times, want once (the dual-store Neo4j service)", strings.TrimSpace(line), n)
		}
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres-status step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres-status")
	for _, want := range []string{
		"set -euo pipefail",
		"pkgs=(./cmd/eshu-api/)",
		`listing="$(go test -race "${pkgs[@]}" -list '^TestStatus.*Live$')"`,
		`go test -race "${pkgs[@]}" -run '^TestStatus.*Live$' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres-status run lacks %q", want)
		}
	}
}

// TestLivePostgresStatusFailOnSkip runs the job's own script
// against a fake `go` (runLaneScriptCases, ci_live_lane_test.go):
// only a log where every listed proof passes and nothing skips may
// exit 0.
func TestLivePostgresStatusFailOnSkip(t *testing.T) {
	t.Parallel()

	proofs := []string{"TestStatusIngestersLive", "TestStatusCollectorsLive", "TestStatusIngesterDetailLive", "TestStatusPipelineLive", "TestStatusCollectorReadinessLive", "TestStatusFreshnessCausalityLive", "TestStatusSemanticExtractionLive", "TestStatusOperationsLive", "TestStatusOperatorControlPlaneLive", "TestStatusGovernanceLive", "TestStatusHostedReadinessLive", "TestStatusIndexLive"}
	allPass := "=== RUN   TestStatusIngestersLive\n--- PASS: TestStatusIngestersLive (5.80s)\n" +
		"=== RUN   TestStatusCollectorsLive\n--- PASS: TestStatusCollectorsLive (4.10s)\n" +
		"=== RUN   TestStatusIngesterDetailLive\n--- PASS: TestStatusIngesterDetailLive (3.90s)\n" +
		"=== RUN   TestStatusPipelineLive\n--- PASS: TestStatusPipelineLive (4.30s)\n" +
		"=== RUN   TestStatusCollectorReadinessLive\n--- PASS: TestStatusCollectorReadinessLive (4.20s)\n" +
		"=== RUN   TestStatusFreshnessCausalityLive\n--- PASS: TestStatusFreshnessCausalityLive (4.00s)\n" +
		"=== RUN   TestStatusSemanticExtractionLive\n--- PASS: TestStatusSemanticExtractionLive (3.80s)\n" +
		"=== RUN   TestStatusOperationsLive\n--- PASS: TestStatusOperationsLive (4.00s)\n" +
		"=== RUN   TestStatusOperatorControlPlaneLive\n--- PASS: TestStatusOperatorControlPlaneLive (3.90s)\n" +
		"=== RUN   TestStatusGovernanceLive\n--- PASS: TestStatusGovernanceLive (4.10s)\n" +
		"=== RUN   TestStatusHostedReadinessLive\n--- PASS: TestStatusHostedReadinessLive (4.30s)\n" +
		"=== RUN   TestStatusIndexLive\n--- PASS: TestStatusIndexLive (4.50s)\nPASS\nok  \tcmd/eshu-api\t38.9s\n"
	runLaneScriptCases(t, "live-postgres-status", []laneScriptCase{
		{name: "every proof passes", listed: proofs, log: allPass, wantOK: true},
		{name: "proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestStatusIngestersLive", "--- SKIP: TestStatusIngestersLive", 1)},
		{name: "proof absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestStatusIngestersLive (5.80s)\n", "", 1)},
		{name: "no proof listed", listed: nil, log: allPass},
		{name: "go test fails", listed: proofs, log: allPass, code: 1},
	})
}
