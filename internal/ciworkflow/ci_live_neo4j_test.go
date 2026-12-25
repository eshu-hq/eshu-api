// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"path/filepath"
	"strings"
	"testing"
)

// liveNeo4jEnv is the env the live graph-read proof reads (eshu-hq/eshu-api#543).
// liveNeo4jImage is the org's GHCR copy of the Community index eshu-deploy
// pins (neo4j-community-2026.08.1): Docker Hub tags move, and its anonymous
// rate limit stops hosted jobs at service-container init. The remaining
// constants are the only lines that may wire the throwaway server to the
// step: built-in user, throwaway password, Bolt on the mapped port.
const (
	liveNeo4jEnv       = "ESHU_TEST_NEO4J_URI"
	liveNeo4jImage     = "ghcr.io/eshu-hq/ci-neo4j-community@sha256:eabfbb042bdaca2fd5e1950db1329b22c794eee80f0eacc4e7a729d44b2e863f"
	liveNeo4jImageLine = "        image: " + liveNeo4jImage + "\n"
	liveNeo4jAuthLine  = "          NEO4J_AUTH: neo4j/liveproof\n"
	liveNeo4jPortLine  = "          - 7687:7687\n"
	liveNeo4jHealth    = "          --health-cmd \"cypher-shell -u neo4j -p liveproof 'RETURN 1'\"\n"
	liveNeo4jURILine   = "          " + liveNeo4jEnv + ": bolt://localhost:7687\n"
	liveNeo4jUserLine  = "          ESHU_TEST_NEO4J_USERNAME: neo4j\n"
	liveNeo4jPassLine  = "          ESHU_TEST_NEO4J_PASSWORD: liveproof\n"
)

// TestLiveNeo4jJobShape pins the #543 live graph-read lane: it needs the
// classifier, runs on the run-race gate (the proof opens no fixture file,
// so fixture-only PRs need not start a JVM), gets exactly one service image
// (the digest-pinned GHCR Community copy the header records), proves Bolt
// and auth healthy before the step starts, points the URI only at that
// container, and runs the proof under -race. TestLiveNeo4jProofOpensNoFile
// (ci_live_neo4j_files_test.go) keeps the run-race gate choice honest.
func TestLiveNeo4jJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-neo4j")
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-neo4j step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer (the graphread closure links coreserve since PR5)")
	}
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-neo4j must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-neo4j gate drifted from the run-test gate %q", gate)
	}
	if n := strings.Count(body, "\n        image: "); n != 1 || !strings.Contains(body, "\n"+liveNeo4jImageLine) {
		t.Errorf("live-neo4j has %d service images, want exactly one: %s", n, liveNeo4jImage)
	}
	header, _, ok := strings.Cut(readFile(t, ".github/workflows/ci.yml"), "\nname: ci\n")
	if !ok || !strings.Contains(header, liveNeo4jImage) {
		t.Errorf("ci.yml header does not record the pinned service image %s", liveNeo4jImage)
	}
	for _, line := range []string{
		liveNeo4jAuthLine, liveNeo4jPortLine, liveNeo4jHealth,
		liveNeo4jURILine, liveNeo4jUserLine, liveNeo4jPassLine,
	} {
		if n := strings.Count(body, line); n != 1 {
			t.Errorf("live-neo4j carries %q %d times, want once", strings.TrimSpace(line), n)
		}
	}
	workflows, err := filepath.Glob(repoPath(".github", "workflows", "*"))
	if err != nil || len(workflows) == 0 {
		t.Fatalf("no workflow files found (%v)", err)
	}
	for _, workflow := range workflows {
		rel, err := filepath.Rel(repoRoot(), workflow)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		want := 0
		if filepath.Base(rel) == "ci.yml" {
			// Three steps set the URI: live-neo4j, dual-store
			// live-postgres-status (since PR5), and dual-store
			// live-impact (census L8). No other job may.
			want = 3
		}
		if n := strings.Count(stripComments(readFile(t, rel)), liveNeo4jEnv+":"); n != want {
			t.Errorf("%s sets %s %d times, want %d: only the live-neo4j, live-postgres-status, and live-impact steps may set it", rel, liveNeo4jEnv, n, want)
		}
	}
	script := stepRunScript(t, "live-neo4j")
	for _, want := range []string{
		"set -euo pipefail",
		`listing="$(go test -race "${pkgs[@]}" -list 'Live')"`,
		`go test -race "${pkgs[@]}" -run 'Live' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-neo4j run lacks %q", want)
		}
	}
}

// TestLiveNeo4jRegistersEveryProof requires every test line that names the
// Neo4j URI to sit in a Test function and package exactly one of the lanes
// that set it runs: live-neo4j (the graphread proofs),
// live-postgres-status (the dual-store status proofs in cmd/eshu-api,
// since PR5), or live-impact (the combined impact proof in
// cmd/eshu-api, census L8)
// (checkLiveProofRegistration, ci_live_lane_test.go).
func TestLiveNeo4jRegistersEveryProof(t *testing.T) {
	t.Parallel()

	checkLiveProofRegistration(t, liveNeo4jEnv, "live-neo4j", "live-postgres-status", "live-impact")
}

// TestLiveNeo4jFailOnSkip runs the live-neo4j script against a fake `go`
// (runLaneScriptCases, ci_live_lane_test.go): only a log where every listed
// proof passes and nothing skips may exit 0.
func TestLiveNeo4jFailOnSkip(t *testing.T) {
	t.Parallel()

	proof := []string{"TestLiveGraphReadProof"}
	two := []string{"TestLiveGraphReadProof", "TestLiveGraphReadSecond"}
	allPass := "=== RUN   TestLiveGraphReadProof\n--- PASS: TestLiveGraphReadProof (0.41s)\n" +
		"    --- PASS: TestLiveGraphReadProof/allowlisted_statement_reads_the_fixture (0.05s)\n" +
		"    --- PASS: TestLiveGraphReadProof/raw_READ-mode_CREATE_is_rejected_by_the_server (0.02s)\n" +
		"PASS\nok  \tgithub.com/eshu-hq/eshu-api/internal/graphread\t1.2s\n"
	runLaneScriptCases(t, "live-neo4j", []laneScriptCase{
		{name: "the proof passes", listed: proof, log: allPass, wantOK: true},
		{name: "proof skips", listed: proof, log: strings.Replace(allPass, "--- PASS: TestLiveGraphReadProof (", "--- SKIP: TestLiveGraphReadProof (", 1)},
		{name: "subtest skips", listed: proof, log: allPass + "    --- SKIP: TestLiveGraphReadProof/leg (0.00s)\n"},
		{name: "only subtests pass", listed: proof, log: strings.Replace(allPass, "--- PASS: TestLiveGraphReadProof (0.41s)\n", "", 1)},
		{name: "second listed proof absent from log", listed: two, log: allPass},
		{name: "no proof listed", listed: nil, log: allPass},
		{name: "go test fails", listed: proof, log: allPass, code: 1},
	})
}
