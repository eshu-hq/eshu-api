// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql/driver"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Repositories L4 content-B dispatch proof (epic #69,
// repositories wave, census docs/decisions/repositories-
// census.md L4): the fakes answer every statement the three
// flipped serves issue — the single-file content read, the
// catalog match, the ref validation, the coverage aggregate
// plus its language/entity/indexed-at legs, and the selector
// and base-ref graph legs — with real rows, pinned per
// statement delta on the serve itself. Any still-undispatched
// shape fails closed in both fakes and would 500 both parity
// legs instead of passing empty.

// TestRepositoriesContentBPGUnknownFailsClosed pins the
// fail-closed contract for the L4 arm (an unmatched query
// errors, never an empty success).
func TestRepositoriesContentBPGUnknownFailsClosed(t *testing.T) {
	t.Parallel()
	seed := repositoriesContentBSeed()
	if _, _, ok, _ := seed.queryContentB(`SELECT 1 FROM content_files WHERE nonsense = 1`, nil); ok {
		t.Error("queryContentB: unknown query reported handled, want fail-closed")
	}
	if _, _, err := seed.query(`SELECT 1 FROM nope`, nil); err == nil {
		t.Error("query: unknown query returned nil error, want fail-closed")
	}
}

// TestRepositoriesL4DispatchesEveryStatement serves one
// request per flipped shape through a caller-held seed and
// graph fake and pins that every PG and graph statement the
// serve issues dispatches to a canned shape with real rows:
// the content file read plus its selector, base-ref, catalog,
// and ref-validation legs, the coverage aggregate and its
// graph-free content path, and the stats identity plus the
// same aggregate. Canonical selectors short-circuit in the
// pin (LooksCanonicalRepositoryID: "repo-*" resolves with zero
// store calls), so only the repository base row reaches the
// graph on canonical serves.
func TestRepositoriesL4DispatchesEveryStatement(t *testing.T) {
	t.Parallel()
	fake := repositoriesContentGraph(t)
	seed := repositoriesContentBSeed()
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	serve := func(target string) *httptest.ResponseRecorder {
		return serveRepositoriesIdentical(library, target, "")
	}
	for _, tc := range []struct {
		target string
		status int
		pg     []string
		graph  []string
		// wantPG/wantGraph pin the exact per-serve
		// statement deltas: 1,2,2,2,4,4,4 PG and
		// 1,1,2,1,0,1,1 graph across the 7-serve corpus,
		// 19 PG + 7 graph in total. A new store leg on any
		// serve fails here, not as a silent totals drift.
		wantPG    int
		wantGraph int
	}{
		{
			"/api/v0/repositories/repo-current/content?path=cmd/api/main.go",
			http.StatusOK,
			[]string{"AND relative_path = $2"},
			[]string{"{id: $repo_id}"},
			1, 1,
		},
		{
			"/api/v0/repositories/payments/content?path=cmd/api/main.go",
			http.StatusOK,
			[]string{"local_path' = $1", "AND relative_path = $2"},
			[]string{"{id: $repo_id}"},
			2, 1,
		},
		{
			"/api/v0/repositories/billing-svc/content?path=main.py",
			http.StatusOK,
			[]string{"local_path' = $1", "AND relative_path = $2"},
			[]string{"$repo_selector", "{id: $repo_id}"},
			2, 2,
		},
		{
			"/api/v0/repositories/repo-current/content?path=cmd/api/main.go&ref=" + repositoriesContentStaleName,
			http.StatusConflict,
			[]string{"AND relative_path = $2", "FROM repository_refs"},
			[]string{"{id: $repo_id}"},
			2, 1,
		},
		{
			"/api/v0/repositories/repo-current/coverage",
			http.StatusOK,
			[]string{"SELECT count(*) FROM content_files", "max(indexed_at)", "coalesce(language, 'unknown') as language", "FROM content_entities"},
			nil,
			4, 0,
		},
		{
			"/api/v0/repositories/repo-current/stats",
			http.StatusOK,
			[]string{"SELECT count(*) FROM content_files", "max(indexed_at)", "coalesce(language, 'unknown') as language", "FROM content_entities"},
			[]string{"{id: $repo_id}"},
			4, 1,
		},
		{
			"/api/v0/repositories/repo-notselected/stats",
			http.StatusOK,
			[]string{"SELECT count(*) FROM content_files", "max(indexed_at)", "coalesce(language, 'unknown') as language", "FROM content_entities"},
			[]string{"{id: $repo_id}"},
			4, 1,
		},
	} {
		pgBefore, graphBefore := repositoriesParityStmtCounts(seed, fake)
		rec := serve(tc.target)
		if rec.Code != tc.status {
			t.Fatalf("%s = %d %q, want the handler %d", tc.target, rec.Code, rec.Body.String(), tc.status)
		}
		pgNew, graphNew := repositoriesParityNewStmts(t, seed, fake, pgBefore, graphBefore)
		if len(pgNew) != tc.wantPG || len(graphNew) != tc.wantGraph {
			t.Errorf("%s issued %d pg + %d graph statements, want %d + %d:\npg:\n%s\ngraph:\n%s",
				tc.target, len(pgNew), len(graphNew), tc.wantPG, tc.wantGraph,
				strings.Join(pgNew, "\n"), strings.Join(graphNew, "\n"))
		}
		joinedPG, joinedGraph := strings.Join(pgNew, "\n"), strings.Join(graphNew, "\n")
		for _, shape := range tc.pg {
			if !strings.Contains(joinedPG, shape) {
				t.Errorf("%s issued no %q PG statement on its own serve; pg since serve start:\n%s", tc.target, shape, joinedPG)
			}
		}
		for _, shape := range tc.graph {
			if !strings.Contains(joinedGraph, shape) {
				t.Errorf("%s issued no %q graph statement on its own serve; graph since serve start:\n%s", tc.target, shape, joinedGraph)
			}
		}
	}
	seed.mu.Lock()
	pgTotal := len(seed.stmts)
	seed.mu.Unlock()
	fake.mu.Lock()
	graphTotal := len(fake.stmts)
	fake.mu.Unlock()
	if pgTotal != 19 || graphTotal != 7 {
		t.Errorf("l4 dispatch corpus issued %d pg + %d graph statements, want 19 + 7", pgTotal, graphTotal)
	}
}

// TestRepositoriesL4FakeDriverValuerArgs is covered by the L3
// Valuer suite (the language and grant sets decode through
// the same driver authority); the L4 arms take only scalar
// arguments. This test pins that the GetFile path argument
// decodes positionally: repo first, path second.
func TestRepositoriesL4GetFileArgOrder(t *testing.T) {
	t.Parallel()
	args := []driver.NamedValue{
		{Ordinal: 1, Value: "repo-current"},
		{Ordinal: 2, Value: "cmd/api/main.go"},
	}
	if got := fakeArgString(args, 0); got != "repo-current" {
		t.Errorf("arg 0 = %q, want the repo id", got)
	}
	if got := fakeArgString(args, 1); got != "cmd/api/main.go" {
		t.Errorf("arg 1 = %q, want the relative path", got)
	}
}
