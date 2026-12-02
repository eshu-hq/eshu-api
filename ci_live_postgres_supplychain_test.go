// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"strings"
	"testing"
)

// supplyDSNLine is the live-postgres-supplychain step env line that sets
// the live DSN, pointed at that job's own service container. The
// advisory, container-image, SBOM, security-alert, and
// suppressions proofs (TestSupplyChainAdvisoryLive,
// TestSupplyChainContainerImagesLive, TestSupplyChainSBOMLive,
// TestSupplyChainSecurityAlertsLive, TestSupplyChainSuppressionsLive,
// and TestSupplyChainSuppressionsArbiterProbeLive) run in this sibling
// job so they
// carry their own 5-minute cmd/eshu-api binary clock instead of sharing
// the live-postgres one, where the combined binary had grown to the
// timeout's edge on a 4-vCPU runner. The impact serve matrix and the
// impact column-necessity sweep carry clocks of their own again
// (live-postgres-supplychain-impact, live-postgres-supplychain-sweeps):
// measured against a 4-core-pinned PostgreSQL and scaled by the
// necessity sweep's observed CI shard wall, any pairing of the six
// proofs leaves one binary inside 60s of the clock once a cold
// corebootstrap compile lands in it.
const supplyDSNLine = "          " + liveDSNEnv + ": postgres://postgres:supplylive@localhost:5432/postgres?sslmode=disable\n"

// TestLivePostgresSupplyChainJobShape pins the supply-chain sibling of
// the #540 live-proof lane: it needs the classifier, runs on the
// run-test gate, gets the same digest-pinned throwaway PostgreSQL as
// quarantine-fixtures, points the DSN only at that container, and runs
// only the advisory, container-image, SBOM, security-alert, and
// suppressions proofs
// under -race with the C
// standard pin. TestLivePostgresRegistersEveryProof
// (ci_live_postgres_test.go) requires every DSN proof to sit in exactly
// one of the live-postgres lanes.
func TestLivePostgresSupplyChainJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-postgres-supplychain")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-postgres-supplychain must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-postgres-supplychain gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-postgres-supplychain service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, supplyDSNLine) != 1 {
		t.Errorf("live-postgres-supplychain must set the DSN exactly once, to the service container:\n%s", supplyDSNLine)
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres-supplychain step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres-supplychain")
	for _, want := range []string{
		"set -euo pipefail",
		"pkgs=(./cmd/eshu-api/)",
		`listing="$(go test -race "${pkgs[@]}" -list '^TestSupplyChain(Advisory|ContainerImages|SBOM|SecurityAlerts|Suppressions.*)Live$')"`,
		`go test -race "${pkgs[@]}" -run '^TestSupplyChain(Advisory|ContainerImages|SBOM|SecurityAlerts|Suppressions.*)Live$' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres-supplychain run lacks %q", want)
		}
	}
}

// TestLivePostgresSupplyChainFailOnSkip runs the job's own script
// against a fake `go` (runLaneScriptCases, ci_live_lane_test.go): only
// a log where every listed proof passes and nothing skips may exit 0.
func TestLivePostgresSupplyChainFailOnSkip(t *testing.T) {
	t.Parallel()

	proofs := []string{"TestSupplyChainContainerImagesLive", "TestSupplyChainAdvisoryLive", "TestSupplyChainSBOMLive", "TestSupplyChainSecurityAlertsLive", "TestSupplyChainSuppressionsLive", "TestSupplyChainSuppressionsArbiterProbeLive"}
	allPass := "=== RUN   TestSupplyChainContainerImagesLive\n--- PASS: TestSupplyChainContainerImagesLive (0.20s)\n" +
		"--- PASS: TestSupplyChainAdvisoryLive (0.20s)\n--- PASS: TestSupplyChainSBOMLive (0.20s)\n--- PASS: TestSupplyChainSecurityAlertsLive (0.20s)\n--- PASS: TestSupplyChainSuppressionsLive (0.20s)\n--- PASS: TestSupplyChainSuppressionsArbiterProbeLive (0.20s)\nPASS\nok  \tcmd/eshu-api\t1.2s\n"
	runLaneScriptCases(t, "live-postgres-supplychain", []laneScriptCase{
		{name: "every proof passes", listed: proofs, log: allPass, wantOK: true},
		{name: "proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSupplyChainAdvisoryLive", "--- SKIP: TestSupplyChainAdvisoryLive", 1)},
		{name: "proof absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSupplyChainAdvisoryLive (0.20s)\n", "", 1)},
		{name: "no proof listed", listed: nil, log: allPass},
		{name: "go test fails", listed: proofs, log: allPass, code: 1},
	})
}
