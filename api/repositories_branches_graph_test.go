// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"testing"
)

// Repositories L2 branches hermetic dispatch proof (epic
// #69, repositories wave, census
// docs/decisions/repositories-census.md L2): the fake graph
// and the fake PG answer every statement the branches serve
// issues, with real rows flowing into the served bytes. An
// undispatched statement fails closed in both fakes (an
// error naming its head/fragment, never an empty success),
// so gutted coverage would 500 both parity legs instead of
// passing empty. The scan below counts every issued
// statement on both stores and requires zero undispatched
// ones; the row assertions require the canned rows to reach
// the served bytes non-vacuously (L1 P1 lesson).

// repositoriesBranchesKnownGraphShapes is every cypher
// shape the branches serve may issue: the selector match
// (Run) and its zero-row fallback (RunSingle) for
// non-canonical selectors, and the repository base row
// (RunSingle) every request resolves before reading refs.
var repositoriesBranchesKnownGraphShapes = []string{
	"$repo_selector",
	"{id: $repo_id}",
}

// repositoriesBranchesKnownPGShapes is every PG shape the
// branches serve may issue: the selector catalog match, the
// refs list, and the four commit-fallback legs (file
// window, file count, max indexed_at, language buckets,
// entity groups).
var repositoriesBranchesKnownPGShapes = []string{
	"local_path' = $1",
	"FROM repository_refs",
	"ORDER BY relative_path",
	"FROM repository_content_coverage_summaries",
	"max(indexed_at) AS indexed_at",
	"FROM content_entities",
}

// TestRepositoriesL2BranchesDispatchesEveryStatement
// serves the branches corpus shapes through caller-held
// fakes and pins that every issued statement on both stores
// dispatches to a canned shape with real rows: the
// selector/graph legs, the refs list, and the fallback file
// and coverage legs. The seeded ref names and the fallback
// commit SHA in the bodies prove the rows flow into the
// served bytes instead of an empty success.
func TestRepositoriesL2BranchesDispatchesEveryStatement(t *testing.T) {
	t.Parallel()
	fake := newRepositoriesFakeGraph(repositoriesSeedGraphRepos())
	fake.edges = repositoriesSeedGraphEdges()
	seed := repositoriesBranchesSeed()
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	targets := []struct {
		target string
		rows   []string
	}{
		{"/api/v0/repositories/repo-current/branches", []string{`"name":"feature/a"`, `"name":"v2.0"`, `"default_branch":"main"`}},
		{"/api/v0/repositories/payments/branches", []string{`"name":"feature/a"`, `"name":"v2.0"`, `"default_branch":"main"`}},
		{"/api/v0/repositories/billing-svc/branches", []string{`"name":"main"`, `"name":"v0.9"`}},
		{"/api/v0/repositories/repo-unknown/branches", []string{`"head_sha":"deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"`}},
		{"/api/v0/repositories/repo-notselected/branches", []string{`"branches":[]`}},
	}
	for _, tc := range targets {
		rec := serveRepositoriesIdentical(library, tc.target, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %q, want the handler 200", tc.target, rec.Code, rec.Body.String())
		}
		for _, want := range tc.rows {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s body lacks %s, the fake rows never reached the bytes: %.500q", tc.target, want, rec.Body.String())
			}
		}
	}
	// The unknown selector exercises the selector miss path
	// on both stores (content match, graph Run, graph
	// RunSingle) and answers the pin's 404.
	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/no-such-repo/branches", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown selector = %d %q, want the 404 no-match shape", rec.Code, rec.Body.String())
	}

	joinedGraph := strings.Join(fake.stmts, "\n")
	for _, shape := range repositoriesBranchesKnownGraphShapes {
		if !strings.Contains(joinedGraph, shape) {
			t.Errorf("branches serve never issued a %q statement; issued:\n%s", shape, joinedGraph)
		}
	}
	for _, stmt := range fake.stmts {
		known := false
		for _, shape := range repositoriesBranchesKnownGraphShapes {
			if strings.Contains(stmt, shape) {
				known = true
				break
			}
		}
		if !known {
			t.Errorf("undispatched graph statement (fake would fail it closed): %.200q", stmt)
		}
	}
	t.Logf("branches serve issued %d graph statements", len(fake.stmts))

	seed.mu.Lock()
	pgStmts := append([]string(nil), seed.stmts...)
	seed.mu.Unlock()
	joinedPG := strings.Join(pgStmts, "\n")
	for _, shape := range repositoriesBranchesKnownPGShapes {
		if !strings.Contains(joinedPG, shape) {
			t.Errorf("branches serve never issued a %q query; issued:\n%s", shape, joinedPG)
		}
	}
	for _, stmt := range pgStmts {
		known := false
		for _, shape := range repositoriesBranchesKnownPGShapes {
			if strings.Contains(stmt, shape) {
				known = true
				break
			}
		}
		if !known {
			t.Errorf("undispatched PG query (fake would fail it closed): %.200q", stmt)
		}
	}
	t.Logf("branches serve issued %d PG queries", len(pgStmts))
}
