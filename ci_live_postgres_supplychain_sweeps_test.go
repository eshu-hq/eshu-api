// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"strings"
	"testing"
)

// supplySweepsDSNLine is the live-postgres-supplychain-sweeps step env
// line that sets the live DSN, pointed at that job's own service
// container. The impact column-necessity sweep
// (TestSupplyChainImpactColumnNecessityLive) runs alone in this job:
// its parallel shards saturate a 4-vCPU runner (PostgreSQL shares those
// cores), and shared with any sibling proof its binary wall lands
// inside 60s of the 5-minute clock once a cold corebootstrap compile
// lands in the same binary (see supplyDSNLine,
// ci_live_postgres_supplychain_test.go). The container leaf's necessity
// sweep is not a top-level test — it rides
// TestSupplyChainContainerImagesLive in live-postgres-supplychain.
const supplySweepsDSNLine = "          " + liveDSNEnv + ": postgres://postgres:sweepslive@localhost:5432/postgres?sslmode=disable\n"

// TestLivePostgresSupplyChainSweepsJobShape pins the sweeps sibling of
// the #540 live-proof lane: it needs the classifier, runs on the
// run-test gate, gets the same digest-pinned throwaway PostgreSQL as
// quarantine-fixtures, points the DSN only at that container, and runs
// only the impact column-necessity sweep under -race with the C
// standard pin. TestLivePostgresRegistersEveryProof
// (ci_live_postgres_test.go) requires every DSN proof to sit in exactly
// one of the live-postgres lanes.
func TestLivePostgresSupplyChainSweepsJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-postgres-supplychain-sweeps")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-postgres-supplychain-sweeps must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-postgres-supplychain-sweeps gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-postgres-supplychain-sweeps service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, supplySweepsDSNLine) != 1 {
		t.Errorf("live-postgres-supplychain-sweeps must set the DSN exactly once, to the service container:\n%s", supplySweepsDSNLine)
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres-supplychain-sweeps step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres-supplychain-sweeps")
	for _, want := range []string{
		"set -euo pipefail",
		"pkgs=(./cmd/eshu-api/)",
		`listing="$(go test -race "${pkgs[@]}" -list '^TestSupplyChainImpactColumnNecessityLive$')"`,
		`go test -race "${pkgs[@]}" -run '^TestSupplyChainImpactColumnNecessityLive$' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres-supplychain-sweeps run lacks %q", want)
		}
	}
}

// TestLivePostgresSupplyChainSweepsFailOnSkip runs the job's own script
// against a fake `go` (runLaneScriptCases, ci_live_lane_test.go): only
// a log where the listed proof passes and nothing skips may exit 0. A
// skipped shard subtest fails it too, like every live lane.
func TestLivePostgresSupplyChainSweepsFailOnSkip(t *testing.T) {
	t.Parallel()

	proofs := []string{"TestSupplyChainImpactColumnNecessityLive"}
	allPass := "=== RUN   TestSupplyChainImpactColumnNecessityLive\n--- PASS: TestSupplyChainImpactColumnNecessityLive (0.20s)\n" +
		"    --- PASS: TestSupplyChainImpactColumnNecessityLive/shard-0 (0.10s)\nPASS\nok  \tcmd/eshu-api\t1.2s\n"
	runLaneScriptCases(t, "live-postgres-supplychain-sweeps", []laneScriptCase{
		{name: "the proof passes", listed: proofs, log: allPass, wantOK: true},
		{name: "the proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSupplyChainImpactColumnNecessityLive (", "--- SKIP: TestSupplyChainImpactColumnNecessityLive (", 1)},
		{name: "a shard subtest skips", listed: proofs, log: allPass + "    --- SKIP: TestSupplyChainImpactColumnNecessityLive/shard-1 (0.00s)\n"},
		{name: "the proof is absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSupplyChainImpactColumnNecessityLive (0.20s)\n", "", 1)},
		{name: "no proof listed", listed: nil, log: allPass},
		{name: "go test fails", listed: proofs, log: allPass, code: 1},
	})
}
