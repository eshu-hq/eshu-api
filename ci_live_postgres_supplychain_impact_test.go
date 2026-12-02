// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"strings"
	"testing"
)

// supplyImpactDSNLine is the live-postgres-supplychain-impact step env
// line that sets the live DSN, pointed at that job's own service
// container. The impact serve matrix (TestSupplyChainImpactLive) runs
// alone in this job: shared with any sibling proof, its binary wall
// lands inside 60s of the 5-minute clock on a 4-vCPU runner once a
// cold corebootstrap compile lands in the same binary (see
// supplyDSNLine, ci_live_postgres_supplychain_test.go).
const supplyImpactDSNLine = "          " + liveDSNEnv + ": postgres://postgres:impactlive@localhost:5432/postgres?sslmode=disable\n"

// TestLivePostgresSupplyChainImpactJobShape pins the impact sibling of
// the #540 live-proof lane: it needs the classifier, runs on the
// run-test gate, gets the same digest-pinned throwaway PostgreSQL as
// quarantine-fixtures, points the DSN only at that container, and runs
// only the impact serve matrix under -race with the C standard pin.
// TestLivePostgresRegistersEveryProof (ci_live_postgres_test.go)
// requires every DSN proof to sit in exactly one of the live-postgres
// lanes.
func TestLivePostgresSupplyChainImpactJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-postgres-supplychain-impact")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-postgres-supplychain-impact must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-postgres-supplychain-impact gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-postgres-supplychain-impact service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, supplyImpactDSNLine) != 1 {
		t.Errorf("live-postgres-supplychain-impact must set the DSN exactly once, to the service container:\n%s", supplyImpactDSNLine)
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres-supplychain-impact step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres-supplychain-impact")
	for _, want := range []string{
		"set -euo pipefail",
		"pkgs=(./cmd/eshu-api/)",
		`listing="$(go test -race "${pkgs[@]}" -list '^TestSupplyChainImpactLive$')"`,
		`go test -race "${pkgs[@]}" -run '^TestSupplyChainImpactLive$' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres-supplychain-impact run lacks %q", want)
		}
	}
}

// TestLivePostgresSupplyChainImpactFailOnSkip runs the job's own script
// against a fake `go` (runLaneScriptCases, ci_live_lane_test.go): only
// a log where the listed proof passes and nothing skips may exit 0.
func TestLivePostgresSupplyChainImpactFailOnSkip(t *testing.T) {
	t.Parallel()

	proofs := []string{"TestSupplyChainImpactLive"}
	allPass := "=== RUN   TestSupplyChainImpactLive\n--- PASS: TestSupplyChainImpactLive (0.20s)\n" +
		"PASS\nok  \tcmd/eshu-api\t1.2s\n"
	runLaneScriptCases(t, "live-postgres-supplychain-impact", []laneScriptCase{
		{name: "the proof passes", listed: proofs, log: allPass, wantOK: true},
		{name: "the proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSupplyChainImpactLive", "--- SKIP: TestSupplyChainImpactLive", 1)},
		{name: "the proof is absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSupplyChainImpactLive (0.20s)\n", "", 1)},
		{name: "no proof listed", listed: nil, log: allPass},
		{name: "go test fails", listed: proofs, log: allPass, code: 1},
	})
}
