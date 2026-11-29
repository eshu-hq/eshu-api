// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"path/filepath"
	"strings"
	"testing"
)

// liveDSNEnv is the env the live PostgreSQL proofs read; liveDSNLine is the
// only place a workflow may set it: the live-postgres step env, pointed at
// the job's own service container (eshu-hq/eshu-api#540).
const (
	liveDSNEnv  = "ESHU_TEST_PG_DSN"
	liveDSNLine = "          " + liveDSNEnv + ": postgres://postgres:liveproof@localhost:5432/postgres?sslmode=disable\n"
)

// TestLivePostgresJobShape pins the #540 live-proof lane: it needs the
// classifier, runs on the run-test gate, gets the same digest-pinned
// throwaway PostgreSQL as quarantine-fixtures, points the DSN only at that
// container, and runs the proofs under -race with the C standard pin.
func TestLivePostgresJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-postgres")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-postgres must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-postgres gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-postgres service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, liveDSNLine) != 1 {
		t.Errorf("live-postgres must set the DSN exactly once, to the service container:\n%s", liveDSNLine)
	}
	workflows, err := filepath.Glob(".github/workflows/*")
	if err != nil || len(workflows) == 0 {
		t.Fatalf("no workflow files found (%v)", err)
	}
	for _, workflow := range workflows {
		want := 0
		if filepath.Base(workflow) == "ci.yml" {
			want = 1
		}
		if n := strings.Count(stripComments(readFile(t, workflow)), liveDSNEnv+":"); n != want {
			t.Errorf("%s sets %s %d times, want %d: only the live-postgres step may set it", workflow, liveDSNEnv, n, want)
		}
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres")
	for _, want := range []string{
		"set -euo pipefail",
		`listing="$(go test -race "${pkgs[@]}" -list 'Live')"`,
		`go test -race "${pkgs[@]}" -run 'Live' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres run lacks %q", want)
		}
	}
}

// TestLivePostgresRegistersEveryProof walks the test sources: every line
// that names the live DSN must sit in a Test function the lane lists and
// runs, in a package the lane names (checkLiveProofRegistration,
// ci_live_lane_test.go), so a new proof cannot skip unseen.
func TestLivePostgresRegistersEveryProof(t *testing.T) {
	t.Parallel()

	checkLiveProofRegistration(t, "live-postgres", liveDSNEnv)
}

// TestLivePostgresFailOnSkip runs the job's own script against a fake `go`
// (runLaneScriptCases, ci_live_lane_test.go): only a log where every listed
// proof passes and nothing skips may exit 0.
func TestLivePostgresFailOnSkip(t *testing.T) {
	t.Parallel()

	proofs := []string{"TestHandlerReaderDSNLiveServesLocally", "TestAdminReadLiveProof", "TestAdminWriteLiveProof"}
	allPass := "=== RUN   TestHandlerReaderDSNLiveServesLocally\n--- PASS: TestHandlerReaderDSNLiveServesLocally (0.20s)\nok  \tcmd/eshu-api\t1.2s\n" +
		"--- PASS: TestAdminReadLiveProof (0.20s)\n--- PASS: TestAdminWriteLiveProof (1.90s)\n" +
		"    --- PASS: TestAdminWriteLiveProof/superuser_DSN_is_refused (0.01s)\nPASS\n"
	runLaneScriptCases(t, "live-postgres", []laneScriptCase{
		{name: "every proof passes", listed: proofs, log: allPass, wantOK: true},
		{name: "proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestAdminReadLiveProof", "--- SKIP: TestAdminReadLiveProof", 1)},
		{name: "subtest skips", listed: proofs, log: allPass + "    --- SKIP: TestAdminWriteLiveProof/leg (0.00s)\n"},
		{name: "proof absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestAdminReadLiveProof (0.20s)\n", "", 1)},
		{name: "only a subtest passes", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestAdminWriteLiveProof (1.90s)\n", "", 1)},
		{name: "no proof listed", listed: nil, log: allPass},
		{name: "go test fails", listed: proofs, log: allPass, code: 1},
	})
}
