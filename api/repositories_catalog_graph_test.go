// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Catalog recorded-statement Cypher corpus proof (epic #69, issue
// #198): records every Cypher statement issued by the real pinned
// coreserve catalog handler through the real graphread.QueryRunner
// across both the normal unscoped dependency path (8 statements) and
// the over-cap group-size pre-pass path (adding the 9th statement,
// RepositoryDependencyGroupSizeCypher), and proves
// graphread.WriteFindings(stmt) == nil for all 9 distinct Cypher
// shapes. Also verifies both Postgres statements
// (ListWorkloadIdentities and ListServiceCatalogCorrelations) run.

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestRepositoriesCatalogFakesFailClosed pins the fail-closed
// contract on the catalog PG and graph fakes: unrecognized queries
// always error instead of passing silently.
func TestRepositoriesCatalogFakesFailClosed(t *testing.T) {
	t.Parallel()

	pg, graph := catalogPopulatedWorld()
	if _, _, err := pg.query(`SELECT 1 FROM unknown_table`, nil); err == nil {
		t.Error("catalog PG fake: unknown query returned nil error, want fail-closed")
	}
	sess := &catalogFakeGraphSession{f: graph}
	if _, err := sess.Run(context.Background(), `MATCH (n:Unknown) RETURN n`, nil, time.Second); err == nil {
		t.Error("catalog graph fake Run: unknown cypher returned nil error, want fail-closed")
	}
	if _, err := sess.RunSingle(context.Background(), `MATCH (n:Unknown) RETURN n`, nil, time.Second); err == nil {
		t.Error("catalog graph fake RunSingle: unknown cypher returned nil error, want fail-closed")
	}
}

// TestRepositoriesCatalogScannerCorpus records all 9 catalog Cypher
// shapes from the real pinned handler through the real QueryRunner
// and verifies zero write findings under graphread.WriteFindings.
func TestRepositoriesCatalogScannerCorpus(t *testing.T) {
	t.Parallel()

	distinct := map[string]bool{}

	// Pass 1: normal unscoped path (8 distinct Cypher shapes + 2 PG statements).
	pg1, graph1 := catalogPopulatedWorld()
	lib1 := catalogMuxOver(t, catalogFakeDB(t, pg1), graph1)
	_, handler1, core1, counter1 := catalogServer(t, lib1, true, true)
	for _, accept := range []string{"", EnvelopeMIME} {
		rec := serveRepositoriesIdentical(handler1, "/api/v0/catalog", accept)
		if rec.Code != http.StatusOK {
			t.Fatalf("catalog normal accept=%q = %d %q, want 200", accept, rec.Code, rec.Body.String())
		}
	}
	if core1.hits != 0 {
		t.Errorf("normal pass core hits = %d, want 0", core1.hits)
	}
	counter1.AssertZero(t, "catalog corpus normal pass")
	for _, stmt := range graph1.recorded() {
		distinct[stmt] = true
	}

	pgJoined := strings.Join(pg1.recorded(), "\n")
	for _, wantPG := range []string{
		"reducer_workload_identity",
		"candidate_repository_ids",
	} {
		if !strings.Contains(pgJoined, wantPG) {
			t.Errorf("PG corpus missing %q; recorded:\n%s", wantPG, pgJoined)
		}
	}

	// Pass 2: probe count > repositoryDependencyClusterEdgeLimit (50000)
	// exercises the 9th Cypher shape (RepositoryDependencyGroupSizeCypher).
	pg2, graph2 := catalogPopulatedWorld()
	graph2.edgeCountOverride = 50001
	lib2 := catalogMuxOver(t, catalogFakeDB(t, pg2), graph2)
	_, handler2, core2, counter2 := catalogServer(t, lib2, true, true)
	rec := serveRepositoriesIdentical(handler2, "/api/v0/catalog", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog over-cap probe = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if core2.hits != 0 {
		t.Errorf("over-cap pass core hits = %d, want 0", core2.hits)
	}
	counter2.AssertZero(t, "catalog corpus over-cap pass")
	for _, stmt := range graph2.recorded() {
		distinct[stmt] = true
	}

	// Verify all 9 distinct catalog Cypher shapes were recorded and
	// every single one scans clean under graphread.WriteFindings.
	if len(distinct) != 9 {
		var all []string
		for s := range distinct {
			all = append(all, strings.TrimSpace(s))
		}
		t.Fatalf("recorded %d distinct catalog Cypher shapes, want 9:\n%s", len(distinct), strings.Join(all, "\n---\n"))
	}

	wantShapes := []string{
		"ORDER BY r.name, r.id",
		"RETURN count(r) AS edge_count",
		"collect(t.id) AS target_ids",
		"count(t) AS target_count",
		"coalesce(w.kind, 'workload') AS kind",
		"repo.id AS repo_id",
		"collect(DISTINCT inst.environment) AS environments",
		"TARGETS_ENVIRONMENT",
		"SAME_NAME",
	}
	var allRecorded []string
	for stmt := range distinct {
		allRecorded = append(allRecorded, stmt)
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("catalog Cypher scans with write findings %v:\n%s", findings, stmt)
		}
	}
	joinedGraph := strings.Join(allRecorded, "\n")
	for _, shape := range wantShapes {
		if !strings.Contains(joinedGraph, shape) {
			t.Errorf("recorded catalog Cypher corpus missing shape %q", shape)
		}
	}
}
