// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"strings"
	"testing"
)

// impactCombinedDSNLine is the live-impact step env line that
// sets the live DSN, pointed at that job's own service
// container. The combined dual-store proofs (Test*CombinedLive:
// the impact proof TestImpactCombinedLive and the findings proofs,
// first TestSecretsIAMSummaryCombinedLive) run in this job so they
// carry their own 5-minute cmd/eshu-api binary clock, the
// supply-chain and status siblings' arrangement; no other lane can
// run them (live-postgres has no graph and excludes them,
// live-neo4j has no database).
const impactCombinedDSNLine = "          " + liveDSNEnv + ": postgres://postgres:impactcombined@localhost:5432/postgres?sslmode=disable\n"

// TestLiveImpactJobShape pins the combined dual-store lane: it
// needs the classifier, runs on the run-test gate, gets the same
// digest-pinned throwaway PostgreSQL as quarantine-fixtures plus
// the live-neo4j job's pinned Community service, points both
// live envs only at those containers, and runs only the
// Test*CombinedLive proofs under -race with the C standard pin.
// TestLivePostgresRegistersEveryProof and
// TestLiveNeo4jRegistersEveryProof register the proof here.
func TestLiveImpactJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-impact")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-impact must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-impact gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-impact service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, impactCombinedDSNLine) != 1 {
		t.Errorf("live-impact must set the DSN exactly once, to the service container:\n%s", impactCombinedDSNLine)
	}
	for _, line := range []string{
		liveNeo4jImageLine, liveNeo4jAuthLine, liveNeo4jPortLine, liveNeo4jHealth,
		liveNeo4jURILine, liveNeo4jUserLine, liveNeo4jPassLine,
	} {
		if n := strings.Count(body, line); n != 1 {
			t.Errorf("live-impact carries %q %d times, want once (the dual-store Neo4j service)", strings.TrimSpace(line), n)
		}
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-impact step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-impact")
	for _, want := range []string{
		"set -euo pipefail",
		"pkgs=(./cmd/eshu-api/)",
		`listing="$(go test -race "${pkgs[@]}" -list '^Test.*CombinedLive$')"`,
		`go test -race "${pkgs[@]}" -run '^Test.*CombinedLive$' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-impact run lacks %q", want)
		}
	}
}

// TestLiveImpactFailOnSkip runs the job's own script against a
// fake `go` (runLaneScriptCases, ci_live_lane_test.go): only a
// log where the listed proof passes and nothing skips may exit 0.
func TestLiveImpactFailOnSkip(t *testing.T) {
	t.Parallel()

	proofs := []string{"TestImpactCombinedLive", "TestSecretsIAMSummaryCombinedLive"}
	allPass := "=== RUN   TestImpactCombinedLive\n--- PASS: TestImpactCombinedLive (5.80s)\n" +
		"=== RUN   TestSecretsIAMSummaryCombinedLive\n--- PASS: TestSecretsIAMSummaryCombinedLive (2.10s)\nPASS\nok  \tcmd/eshu-api\t9.1s\n"
	runLaneScriptCases(t, "live-impact", []laneScriptCase{
		{name: "every proof passes", listed: proofs, log: allPass, wantOK: true},
		{name: "proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestImpactCombinedLive", "--- SKIP: TestImpactCombinedLive", 1)},
		{name: "findings proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSecretsIAMSummaryCombinedLive", "--- SKIP: TestSecretsIAMSummaryCombinedLive", 1)},
		{name: "proof absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestImpactCombinedLive (5.80s)\n", "", 1)},
		{name: "second proof absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSecretsIAMSummaryCombinedLive (2.10s)\n", "", 1)},
		{name: "no proof listed", listed: nil, log: allPass},
		{name: "go test fails", listed: proofs, log: allPass, code: 1},
	})
}
