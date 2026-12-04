// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"strings"
	"testing"
)

// contentDSNLine is the live-postgres-content step env line that sets
// the live DSN, pointed at that job's own service container. The
// content proofs (cmd/eshu-api TestContent*Live: the manifest-only role
// sweep and the differential against a reference library mux; ruling on
// eshu-hq/eshu-api#69, comment 7397169629) run in their own fail-on-skip
// lane, and live-postgres excludes them.
const contentDSNLine = "          " + liveDSNEnv + ": postgres://postgres:contentlive@localhost:5432/postgres?sslmode=disable\n"

// TestLivePostgresContentJobShape pins the content sibling of the #540
// live-proof lane: it needs the classifier, runs on the run-test gate,
// gets the same digest-pinned throwaway PostgreSQL as
// quarantine-fixtures, points the DSN only at that container, and runs
// only the content proofs under -race with the C standard pin.
// TestLivePostgresRegistersEveryProof (ci_live_postgres_test.go)
// requires every DSN proof to sit in exactly one of the live-postgres
// lanes.
func TestLivePostgresContentJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-postgres-content")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-postgres-content must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-postgres-content gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-postgres-content service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, contentDSNLine) != 1 {
		t.Errorf("live-postgres-content must set the DSN exactly once, to the service container:\n%s", contentDSNLine)
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres-content step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres-content")
	for _, want := range []string{
		"set -euo pipefail",
		"pkgs=(./cmd/eshu-api/)",
		`listing="$(go test -race "${pkgs[@]}" -list '^TestContent.*Live$')"`,
		`go test -race "${pkgs[@]}" -run '^TestContent.*Live$' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres-content run lacks %q", want)
		}
	}
}

// TestLivePostgresContentFailOnSkip runs the job's own script against a
// fake `go` (runLaneScriptCases, ci_live_lane_test.go): only a log where
// every listed proof passes and nothing skips may exit 0.
func TestLivePostgresContentFailOnSkip(t *testing.T) {
	t.Parallel()

	proofs := []string{"TestContentReaderLive", "TestContentDifferentialLive"}
	allPass := "=== RUN   TestContentReaderLive\n--- PASS: TestContentReaderLive (0.40s)\n" +
		"    --- PASS: TestContentReaderLive/manifest_role_probes_compatible (0.01s)\n" +
		"--- PASS: TestContentDifferentialLive (0.90s)\nPASS\nok  \tcmd/eshu-api\t2.1s\n"
	runLaneScriptCases(t, "live-postgres-content", []laneScriptCase{
		{name: "every proof passes", listed: proofs, log: allPass, wantOK: true},
		{name: "a proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestContentDifferentialLive", "--- SKIP: TestContentDifferentialLive", 1)},
		{name: "a subtest skips", listed: proofs, log: allPass + "    --- SKIP: TestContentReaderLive/leg (0.00s)\n"},
		{name: "a proof is absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestContentDifferentialLive (0.90s)\n", "", 1)},
		{name: "no proof listed", listed: nil, log: allPass},
		{name: "go test fails", listed: proofs, log: allPass, code: 1},
	})
}
