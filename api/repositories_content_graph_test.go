// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql/driver"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// repositoriesFakeArrayValuer stands in for the array.Of
// wrapper the pin passes: a driver.Valuer rendering the
// Postgres text-array wire literal.
type repositoriesFakeArrayValuer string

func (v repositoriesFakeArrayValuer) Value() (driver.Value, error) { return string(v), nil }

// Repositories L3 content-A dispatch proof (epic #69,
// repositories wave, census docs/decisions/repositories-census.md
// L3): the fakes answer every statement the three flipped
// serves issue — the by-language aggregate-plus-page and its
// limit==0 count shape, the inventory aggregate, and the tree
// file reads (fallback list, pushed-down path context,
// language, and path legs) plus the selector and base-ref
// graph legs — with real rows, pinned per statement delta on
// the serve itself. Any still-undispatched shape fails closed
// in both fakes and would 500 both parity legs instead of
// passing empty.

// TestRepositoriesContentPGUnknownFailsClosed pins the
// fail-closed contract for the L3 arms (an unmatched query
// errors, never an empty success), alongside the array-literal
// parser the language and grant sets decode through.
func TestRepositoriesContentPGUnknownFailsClosed(t *testing.T) {
	t.Parallel()
	seed := repositoriesContentSeed()
	if _, _, ok, _ := seed.queryContentL3(`SELECT 1 FROM content_files WHERE nonsense = 1`, nil); ok {
		t.Error("queryContentL3: unknown query reported handled, want fail-closed")
	}
	if _, _, err := seed.query(`SELECT 1 FROM nope`, nil); err == nil {
		t.Error("query: unknown query returned nil error, want fail-closed")
	}
	for _, tc := range []struct {
		raw   string
		want  []string
		valid bool
	}{
		{`{"go"}`, []string{"go"}, true},
		{`{"typescript","tsx"}`, []string{"typescript", "tsx"}, true},
		{`{}`, []string{}, true},
		{`{"a b","c,d"}`, []string{"a b", "c,d"}, true},
		{`{"esc\"aped","back\\slash"}`, []string{`esc"aped`, `back\slash`}, true},
		{`go`, nil, false},
		{`{"unterminated`, nil, false},
		{`{}extra`, nil, false},
	} {
		got, ok := parsePGStringArrayLiteral(tc.raw)
		if ok != tc.valid {
			t.Errorf("parse %q: valid = %v, want %v", tc.raw, ok, tc.valid)
			continue
		}
		if ok && strings.Join(got, "\x00") != strings.Join(tc.want, "\x00") {
			t.Errorf("parse %q = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

// TestRepositoriesContentFakeGraphUnknownFailsClosed pins the
// shared graph fake's fail-closed contract on the tree legs
// (the content-A routes reuse the L1 graph fake).
func TestRepositoriesContentFakeGraphUnknownFailsClosed(t *testing.T) {
	t.Parallel()
	f := newRepositoriesFakeGraph(repositoriesSeedGraphRepos())
	ctx := context.Background()
	sess := &repositoriesFakeGraphSession{f: f}
	if _, err := sess.Run(ctx, `MATCH (n:Nope) RETURN n`, nil, time.Second); err == nil {
		t.Error("Run: unknown cypher returned nil error, want fail-closed")
	}
	if _, err := sess.RunSingle(ctx, `MATCH (n:Nope) RETURN n`, nil, time.Second); err == nil {
		t.Error("RunSingle: unknown cypher returned nil error, want fail-closed")
	}
}

// TestRepositoriesL3DispatchesEveryStatement serves one request
// per flipped route through a caller-held seed and graph fake
// and pins that every PG and graph statement the serve issues
// dispatches to a canned shape with real rows: the
// by-language aggregate-plus-page (and its count shape), the
// inventory aggregate, and the tree selector, base-ref, and
// fallback file reads. The language-filtered and path-scoped
// tree legs dispatch through the same shapes over the same
// serve, so the pushed-down SQL is proven per statement
// delta, not by corpus membership alone.
func TestRepositoriesL3DispatchesEveryStatement(t *testing.T) {
	t.Parallel()
	fake := repositoriesContentGraph(t)
	seed := repositoriesContentSeed()
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	serve := func(target string) *httptest.ResponseRecorder {
		return serveRepositoriesIdentical(library, target, "")
	}
	for _, tc := range []struct {
		target string
		status int
		pg     []string
		graph  []string
		// wantPG/wantGraph pin the exact per-serve statement
		// deltas: 1,1,1,1+1,2+1,2+1,2+1,2+1,2+2 across the
		// 9-serve corpus, 14 PG + 7 graph in total. A new
		// store leg on any serve fails here, not as a silent
		// totals drift.
		wantPG    int
		wantGraph int
	}{
		{
			"/api/v0/repositories/by-language?language=go",
			http.StatusOK,
			[]string{"language_rows AS MATERIALIZED"},
			nil,
			1, 0,
		},
		{
			"/api/v0/repositories/by-language?language=go&limit=0",
			http.StatusOK,
			[]string{"COUNT(DISTINCT repo_id)"},
			nil,
			1, 0,
		},
		{
			"/api/v0/repositories/language-inventory",
			http.StatusOK,
			[]string{"per_repo AS"},
			nil,
			1, 0,
		},
		// Canonical selectors short-circuit in the pin
		// (LooksCanonicalRepositoryID: "repo-*" resolves with
		// zero store calls), so only the repository base row
		// reaches the graph on these serves.
		{
			"/api/v0/repositories/repo-current/tree",
			http.StatusOK,
			[]string{"ORDER BY relative_path"},
			[]string{"{id: $repo_id}"},
			1, 1,
		},
		{
			"/api/v0/repositories/repo-current/tree?language=go",
			http.StatusOK,
			[]string{"language = ANY($2::text[])", "EXISTS ("},
			[]string{"{id: $repo_id}"},
			2, 1,
		},
		{
			"/api/v0/repositories/repo-current/tree?path=cmd",
			http.StatusOK,
			[]string{"relative_path LIKE $2 ESCAPE", "EXISTS ("},
			[]string{"{id: $repo_id}"},
			2, 1,
		},
		{
			"/api/v0/repositories/repo-current/tree?ref=" + repositoriesContentStaleName,
			http.StatusConflict,
			[]string{"FROM repository_refs"},
			[]string{"{id: $repo_id}"},
			2, 1,
		},
		// Non-canonical selectors resolve through the
		// content catalog match (payments) or the graph
		// selector read (billing-svc) before the base row.
		{
			"/api/v0/repositories/payments/tree",
			http.StatusOK,
			[]string{"local_path' = $1", "ORDER BY relative_path"},
			[]string{"{id: $repo_id}"},
			2, 1,
		},
		{
			"/api/v0/repositories/billing-svc/tree",
			http.StatusOK,
			[]string{"local_path' = $1", "ORDER BY relative_path"},
			[]string{"$repo_selector", "{id: $repo_id}"},
			2, 2,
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
	if pgTotal != 14 || graphTotal != 7 {
		t.Errorf("l3 dispatch corpus issued %d pg + %d graph statements, want 14 + 7", pgTotal, graphTotal)
	}
}

// TestRepositoriesL3FakeDriverValuerArgs pins the Valuer
// authority the L3 language and grant sets decode through: an
// array.Of argument resolves to its wire literal before the
// scalar checks, and anything else still fails closed.
func TestRepositoriesL3FakeDriverValuerArgs(t *testing.T) {
	t.Parallel()
	conn := &repositoriesFakeConn{seed: repositoriesContentSeed()}
	nv := driver.NamedValue{Ordinal: 1, Value: repositoriesFakeArrayValuer(`{"go","tsx"}`)}
	if err := conn.CheckNamedValue(&nv); err != nil {
		t.Fatalf("CheckNamedValue array.Of: %v", err)
	}
	got, ok := nv.Value.(string)
	if !ok || got != `{"go","tsx"}` {
		t.Fatalf("CheckNamedValue array.Of = %#v, want the wire literal", nv.Value)
	}
	set, ok := fakeArgStringSet([]driver.NamedValue{nv}, 0)
	if !ok || strings.Join(set, ",") != "go,tsx" {
		t.Fatalf("fakeArgStringSet = %q,%v, want go,tsx,true", set, ok)
	}
	nv = driver.NamedValue{Ordinal: 1, Value: struct{}{}}
	if err := conn.CheckNamedValue(&nv); err == nil {
		t.Error("CheckNamedValue struct: nil error, want fail-closed")
	}
}
