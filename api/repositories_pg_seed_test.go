// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories L1 PG canned worlds: the shaped graph plus the
// seeded PG behind the hermetic library mux (fakes live in
// api/repositories_pg_fakes_test.go and
// api/repositories_pg_graph_test.go).

import (
	"database/sql"
	"net/http"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// repositoriesSeedGraphRepos is the canned graph world: six
// repositories covering indexed and stub evidence, every
// selector branch, and both annotation labels.
func repositoriesSeedGraphRepos() []map[string]any {
	mk := func(id, name, slug, evidence string) map[string]any {
		return map[string]any{
			"id":              id,
			"name":            name,
			"path":            "/srv/" + slug,
			"local_path":      "/srv/" + slug,
			"remote_url":      "https://example.com/" + slug,
			"repo_slug":       slug,
			"has_remote":      true,
			"evidence_source": evidence,
		}
	}
	const canonical = "projector/canonical"
	return []map[string]any{
		mk("repo-current", "Current Svc", "acme/current", canonical),
		mk("repo-notselected", "Excluded Svc", "acme/excluded", canonical),
		mk("repo-retiring", "Legacy Svc", "acme/legacy", canonical),
		mk("repo-retired", "Retired Svc", "acme/retired", canonical),
		mk("repo-unknown", "Unknown Svc", "acme/unknown", canonical),
		mk("repo-billing", "billing-svc", "acme/billing", canonical),
	}
}

// repositoriesSeedGraphEdges is the canned DEPENDS_ON world
// behind the shaped graph: two edges across three canned
// repositories, so the list serve's dependency-evidence and
// group-decoration legs read real rows instead of the empty
// success. Targets gain the pin's is_dependency marker on both
// parity legs identically.
func repositoriesSeedGraphEdges() [][2]string {
	return [][2]string{
		{"repo-current", "repo-billing"},
		{"repo-billing", "repo-retired"},
	}
}

// repositoriesL1Seed is the canned PG world behind the shaped
// graph: catalog selector reads, tombstones, freshness
// composites, and annotation labels for the corpus.
func repositoriesL1Seed() *repositoriesPGSeed {
	now := time.Now().UTC().Truncate(time.Second)
	obs := func(selector, state string, since, evaluated time.Time) []any {
		return []any{selector, state, nil, since, int64(2), evaluated, int64(3600), nil, nil, nil}
	}
	excludedSince := now.Add(-11 * time.Minute)
	excludedAt := now.Add(-4 * time.Minute)
	gen := func(commit string) [9]any {
		return [9]any{"gen-1", "succeeded", "push", false, nil, commit, now.Add(-time.Hour), "repository", ""}
	}
	seed := &repositoriesPGSeed{
		built:   now,
		catalog: map[string][][8]any{},
		tombstone: map[string][2]string{
			"repo-retiring": {"pending", "ret-1"},
			"repo-retired":  {"complete", "ret-2"},
		},
		resolve: map[string][2]string{
			"repo-current":     {"scope-1", "gen-1"},
			"repo-notselected": {"scope-2", "gen-1"},
			"repo-billing":     {"scope-3", "gen-1"},
		},
		generation: map[string][9]any{
			"scope-1": gen("abc123"),
			"scope-2": gen("def456"),
			"scope-3": gen("789aaa"),
		},
		stageCounts:   map[string][][]any{},
		sharedPending: map[string][][]any{},
		webhook:       map[string][][]any{},
		observations: map[string][][]any{
			"scope-2": {obs("sel-1", "rule_excluded", excludedSince, excludedAt)},
			"scope-3": {obs("sel-9", "selected", now.Add(-time.Hour), now.Add(-30*time.Minute))},
		},
		latestGen: map[string]any{
			"scope-2": now.Add(-12 * time.Minute),
		},
		slugToScope: map[string]string{
			"acme/current":  "scope-1",
			"acme/excluded": "scope-2",
			"acme/billing":  "scope-3",
		},
		retirements: map[string][5]any{
			"repo-retiring": {"ret-1", "scope-9", "pending", "fenced", nil},
			"repo-retired":  {"ret-2", "scope-8", "complete", "purged", now.Add(-24 * time.Hour)},
		},
	}
	// The payments row's name is the selector itself: the pin's
	// content MatchRepositories leg returns this row for the
	// "payments" selector, and the pin then re-filters with
	// selector.CatalogMatches, which requires an exact field
	// match (id, name, path, local_path, remote_url, or
	// repo_slug). A display name here (e.g. "Current Svc")
	// matches nothing, so the selector 404s on both parity legs
	// and the catalog-hit path is never exercised. Naming the
	// row "payments" resolves it to repo-current (basis name)
	// on both legs.
	seed.catalog["payments"] = [][8]any{{
		"repo-current", "payments", "/srv/acme/current", "/srv/acme/current",
		"https://example.com/acme/current", "acme/current", true, "scope-1",
	}}
	seed.catalog["ambig"] = [][8]any{
		{"repo-current", "ambig", "/srv/a", "/srv/a", "", "acme/a", false, "scope-1"},
		{"repo-notselected", "ambig", "/srv/b", "/srv/b", "", "acme/b", false, "scope-2"},
	}
	return seed
}

// repositoriesTestQueryRunner builds the shared graphread runner
// over the dispatching fake sessions, mirroring testQueryRunner.
func repositoriesTestQueryRunner(t *testing.T, factory graphread.SessionFactory) *graphread.QueryRunner {
	t.Helper()
	q, err := graphread.NewQueryRunner(factory, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return q
}

// repositoriesMuxOver builds the pinned library mux over db and
// the shaped graph: the hermetic stand-in for the probed reader
// pool plus the shared graph runner.
func repositoriesMuxOver(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	fake := newRepositoriesFakeGraph(repositoriesSeedGraphRepos())
	fake.edges = repositoriesSeedGraphEdges()
	return repositoriesMuxOverFake(t, db, fake)
}

// repositoriesMuxOverFake builds the pinned library mux over db
// and one caller-held graph fake, so dispatch tests can inspect
// the statements the serve issued.
func repositoriesMuxOverFake(t *testing.T, db *sql.DB, fake *repositoriesFakeGraph) http.Handler {
	t.Helper()
	mux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     repositoriesTestQueryRunner(t, fake),
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// repositoriesSeededMux builds the pinned library mux over the
// canned PG seed and the shaped graph.
func repositoriesSeededMux(t *testing.T, seed *repositoriesPGSeed) http.Handler {
	t.Helper()
	return repositoriesMuxOver(t, repositoriesFakeDB(t, seed))
}
