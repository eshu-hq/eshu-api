// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"strings"
	"testing"
)

const w8bNarrowPGDSNLine = "          " + liveDSNEnv + ": postgres://postgres:w8bnarrowlive@localhost:5432/postgres?sslmode=disable\n"

// TestLivePostgresW8bNarrowPGJobShape pins the live-postgres-w8bnarrow-pg
// job in .github/workflows/ci.yml: triggers cleanly from changes, uses
// the pinned Postgres container, sets CGO_CFLAGS: -std=gnu17, lists and
// runs ^Test(WorkItem|ServiceCatalog).*Live$ across ./cmd/eshu-api/,
// ./internal/workitemread/, and ./internal/servicecatalogread/, and
// fails on any SKIP or missing PASS.
func TestLivePostgresW8bNarrowPGJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-postgres-w8bnarrow-pg")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-postgres-w8bnarrow-pg must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-postgres-w8bnarrow-pg gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-postgres-w8bnarrow-pg service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, w8bNarrowPGDSNLine) != 1 {
		t.Errorf("live-postgres-w8bnarrow-pg must set the DSN exactly once, to the service container:\n%s", w8bNarrowPGDSNLine)
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres-w8bnarrow-pg step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres-w8bnarrow-pg")
	for _, want := range []string{
		"set -euo pipefail",
		"pkgs=(./cmd/eshu-api/ ./internal/workitemread/ ./internal/servicecatalogread/)",
		`listing="$(go test -race "${pkgs[@]}" -list '^Test(WorkItem|ServiceCatalog).*Live$')"`,
		`go test -race "${pkgs[@]}" -run '^Test(WorkItem|ServiceCatalog).*Live$' -count=1 -timeout 10m -v -p 1`,
		"--- SKIP",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres-w8bnarrow-pg run lacks %q", want)
		}
	}
}

// TestLivePostgresW8bNarrowPGFailOnSkip runs the job's script against a
// fake go command so any skipped proof/subtest or missing PASS fails.
func TestLivePostgresW8bNarrowPGFailOnSkip(t *testing.T) {
	t.Parallel()

	proofs := []string{
		"TestWorkItemReadGrantsLive",
		"TestServiceCatalogReadGrantsLive",
		"TestWorkItemEvidenceLive",
		"TestServiceCatalogCorrelationsLive",
	}
	allPass := "=== RUN   TestWorkItemReadGrantsLive\n--- PASS: TestWorkItemReadGrantsLive (0.20s)\n" +
		"=== RUN   TestServiceCatalogReadGrantsLive\n--- PASS: TestServiceCatalogReadGrantsLive (0.20s)\n" +
		"=== RUN   TestWorkItemEvidenceLive\n--- PASS: TestWorkItemEvidenceLive (0.40s)\n" +
		"=== RUN   TestServiceCatalogCorrelationsLive\n--- PASS: TestServiceCatalogCorrelationsLive (0.40s)\nPASS\nok\n"

	runLaneScriptCases(t, "live-postgres-w8bnarrow-pg", []laneScriptCase{
		{name: "all pass", listed: proofs, log: allPass, wantOK: true},
		{name: "a proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestServiceCatalogCorrelationsLive", "--- SKIP: TestServiceCatalogCorrelationsLive", 1)},
		{name: "a subtest skips", listed: proofs, log: allPass + "    --- SKIP: TestWorkItemEvidenceLive/subtest (0.00s)\n"},
		{name: "a proof is absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestWorkItemReadGrantsLive (0.20s)\n", "", 1)},
	})
}
