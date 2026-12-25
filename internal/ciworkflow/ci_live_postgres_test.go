// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"path/filepath"
	"strings"
	"testing"
)

// liveDSNEnv is the env the live PostgreSQL proofs read; liveDSNLine is
// the live-postgres step env line that sets it, pointed at that job's own
// service container. Only the seven live-postgres*/live-impact steps may set the env,
// each to its own container (eshu-hq/eshu-api#540; the supply-chain
// siblings' lines are supplyDSNLine, supplyImpactDSNLine and
// supplySweepsDSNLine in the ci_live_postgres_supplychain*_test.go files,
// the status sibling's is statusDSNLine in ci_live_postgres_status_test.go,
// the combined impact lane's is impactCombinedDSNLine in
// ci_live_impact_test.go, the content lane's is contentDSNLine in
// ci_live_postgres_content_test.go).
const (
	liveDSNEnv  = "ESHU_TEST_PG_DSN"
	liveDSNLine = "          " + liveDSNEnv + ": postgres://postgres:liveproof@localhost:5432/postgres?sslmode=disable\n"
)

// TestLivePostgresJobShape pins the #540 live-proof lane: it needs the
// classifier, runs on the run-test gate, gets the digest-pinned throwaway
// PostgreSQL mirror (postgresMirrorRef), points the DSN only at that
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
	if image == "" || strings.TrimPrefix(strings.TrimSpace(image), "image: ") != postgresMirrorRef {
		t.Errorf("live-postgres service image %q, want %q", image, postgresMirrorRef)
	}
	if strings.Count(body, liveDSNLine) != 1 {
		t.Errorf("live-postgres must set the DSN exactly once, to the service container:\n%s", liveDSNLine)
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
			want = 9
		}
		if n := strings.Count(stripComments(readFile(t, rel)), liveDSNEnv+":"); n != want {
			t.Errorf("%s sets %s %d times, want %d: only the live-postgres* steps may set it", rel, liveDSNEnv, n, want)
		}
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres")
	for _, want := range []string{
		"set -euo pipefail",
		`listing="$(go test -race "${pkgs[@]}" -list 'Live')"`,
		`mapfile -t proofs < <(grep '^Test' <<<"$listing" | grep -v '^TestSupplyChain' | grep -v '^TestStatus' | grep -v '^Test.*CombinedLive$' | grep -v '^TestContent' | grep -v '^TestSemanticSearch' | grep -v '^TestWorkItem' | grep -v '^TestServiceCatalog')`,
		`go test -race "${pkgs[@]}" -run 'Live' -skip '^Test(SupplyChain|Status|.*CombinedLive$|Content|SemanticSearch|WorkItem|ServiceCatalog)' -count=1 -timeout 10m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres run lacks %q", want)
		}
	}
}

// TestLivePostgresRegistersEveryProof walks the test sources: every line
// that names the live DSN must sit in a Test function exactly one of the
// live-postgres lanes lists and runs, in a package that lane names
// (checkLiveProofRegistration, ci_live_lane_test.go), so a new proof
// cannot skip unseen and the supply-chain partition cannot lose or
// double-run a proof.
func TestLivePostgresRegistersEveryProof(t *testing.T) {
	t.Parallel()

	checkLiveProofRegistration(t, liveDSNEnv, "live-postgres", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-status", "live-impact", "live-postgres-content", "live-postgres-search", "live-postgres-w8bnarrow-pg")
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
