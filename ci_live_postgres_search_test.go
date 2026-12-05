// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"strings"
	"testing"
)

// searchDSNLine is the live-postgres-search step env line setting
// ESHU_TEST_PG_DSN for semantic search live proofs.
const searchDSNLine = "\n          " + liveDSNEnv + ": postgres://postgres:searchlive@localhost:5432/postgres?sslmode=disable\n"

// TestLivePostgresSearchJobShape pins live-postgres-search: same PR/push
// gate as run-test, same pinned PostgreSQL image, strict fail-on-skip
// execution across ./cmd/eshu-api/ and ./internal/searchread/.
func TestLivePostgresSearchJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-postgres-search")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-postgres-search must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-postgres-search gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-postgres-search service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, searchDSNLine) != 1 {
		t.Errorf("live-postgres-search must set the DSN exactly once, to the service container:\n%s", searchDSNLine)
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres-search step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres-search")
	for _, want := range []string{
		"set -euo pipefail",
		`pkgs=(./cmd/eshu-api/ ./internal/searchread/)`,
		`listing="$(go test -race "${pkgs[@]}" -list '^TestSemanticSearch.*Live$')"`,
		`go test -race "${pkgs[@]}" -run '^TestSemanticSearch.*Live$' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres-search run lacks %q", want)
		}
	}
}

// TestLivePostgresSearchFailOnSkip runs the job's own script against a
// fake `go` to prove any skipped or missing proof fails the lane.
func TestLivePostgresSearchFailOnSkip(t *testing.T) {
	t.Parallel()

	proofs := []string{"TestSemanticSearchReadGrantsLive", "TestSemanticSearchComputeLive"}
	allPass := "=== RUN   TestSemanticSearchReadGrantsLive\n--- PASS: TestSemanticSearchReadGrantsLive (0.40s)\n" +
		"    --- PASS: TestSemanticSearchReadGrantsLive/exact_10_tables (0.01s)\n" +
		"--- PASS: TestSemanticSearchComputeLive (0.90s)\nPASS\nok  \tcmd/eshu-api\t2.1s\n"
	runLaneScriptCases(t, "live-postgres-search", []laneScriptCase{
		{name: "every listed proof passes", listed: proofs, log: allPass, wantOK: true},
		{name: "a proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSemanticSearchComputeLive", "--- SKIP: TestSemanticSearchComputeLive", 1)},
		{name: "a subtest skips", listed: proofs, log: allPass + "    --- SKIP: TestSemanticSearchReadGrantsLive/subtest (0.00s)\n"},
		{name: "a proof is absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestSemanticSearchComputeLive (0.90s)\n", "", 1)},
	})
}
