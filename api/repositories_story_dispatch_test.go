// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql/driver"
	"testing"
)

// Repositories L6 story hermetic dispatch proof (epic #69,
// repositories wave, census docs/decisions/repositories-
// census.md L6): the fakes answer every statement the story
// serve issues with per-statement deltas and fail closed on
// unknown shapes. The canonical serve issues 24 PG + 8 graph
// statements (3 prior + 5 deployed-infrastructure summary Cypher
// legs added in #12222/#12368) with real rows; the corpus totals
// below pin the whole proof. Any unknown shape fails closed in
// both fakes
// and would 500 (fatal legs) or add an unexpected partial
// reason (degrading legs) on both parity legs.

// TestRepositoriesStoryDispatch pins the per-statement
// dispatch of the canonical story serve: PG legs (coverage,
// scope lookup, workload names, platform count, dependency
// count, entities, files, type-filtered entities, window,
// non-blank check, hydration, deployment-evidence read
// model, run correlations, findings, target facts,
// source-only counts, support links, incident routing, jira
// links) and graph legs (base row, relationship
// dependencies, related artifact sources).
func TestRepositoriesStoryDispatch(t *testing.T) {
	t.Parallel()
	seed := repositoriesStorySeed()
	fake := repositoriesStoryGraph(t, seed)
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-current/story", "")
	if rec.Code != 200 {
		t.Fatalf("story dispatch = %d, want the handler 200", rec.Code)
	}
	seed.mu.Lock()
	pgTotal := len(seed.stmts)
	seed.mu.Unlock()
	fake.mu.Lock()
	graphTotal := len(fake.stmts)
	fake.mu.Unlock()
	if pgTotal != 23 || graphTotal != 8 {
		t.Errorf("story dispatch issued %d pg + %d graph statements, want 23 + 8", pgTotal, graphTotal)
	}
}

// TestRepositoriesStoryByTypeDispatch pins the P1 shadowing
// fix at the fake level: a by-type entity read over the
// mixed-type story seed returns only the requested types in
// pin order ((relative_path, start_line, entity_id)) with
// the caller's $3 limit — exactly like the pin's
// ListRepoEntitiesByTypes SQL — never the unfiltered
// full-scan shape the story ORDER BY arm used to serve.
func TestRepositoriesStoryByTypeDispatch(t *testing.T) {
	t.Parallel()
	seed := repositoriesStoryMixedInfraSeed()
	const byTypeSQL = `SELECT entity_id, repo_id, relative_path, entity_type, entity_name,
	       start_line, end_line, coalesce(language, ''), coalesce(source_cache, ''),
	       metadata
		FROM content_entities
		WHERE repo_id = $1 AND entity_type = ANY($2::text[])
		ORDER BY relative_path, start_line, entity_id
		LIMIT $3`
	query := func(limit int64) ([][]driver.Value, error) {
		_, vals, err := seed.query(byTypeSQL, []driver.NamedValue{
			{Ordinal: 1, Value: "repo-inframixed"},
			{Ordinal: 2, Value: repositoriesFakeArrayValuer(`{"TerraformResource"}`)},
			{Ordinal: 3, Value: limit},
		})
		return vals, err
	}
	vals, err := query(5001)
	if err != nil {
		t.Fatalf("by-type query: %v, want rows", err)
	}
	if len(vals) != 3000 {
		t.Fatalf("by-type query returned %d rows, want the 3,000 TerraformResource rows", len(vals))
	}
	for i, row := range vals {
		if typ, _ := row[3].(string); typ != "TerraformResource" {
			t.Fatalf("by-type row %d has type %q, want only TerraformResource", i, typ)
		}
		if repo, _ := row[1].(string); repo != "repo-inframixed" {
			t.Fatalf("by-type row %d has repo %q, want repo-inframixed", i, repo)
		}
	}
	for i := 1; i < len(vals); i++ {
		pi, pj := vals[i-1][2].(string), vals[i][2].(string)
		si, sj := vals[i-1][5].(int64), vals[i][5].(int64)
		ii, ij := vals[i-1][0].(string), vals[i][0].(string)
		if pi > pj || (pi == pj && (si > sj || (si == sj && ii > ij))) {
			t.Fatalf("by-type rows out of pin order at %d: (%q,%d,%q) before (%q,%d,%q)",
				i, pi, si, ii, pj, sj, ij)
		}
	}
	capped, err := query(7)
	if err != nil {
		t.Fatalf("capped by-type query: %v, want rows", err)
	}
	if len(capped) != 7 {
		t.Fatalf("capped by-type query returned %d rows, want the first 7", len(capped))
	}
	for i := range capped {
		if capped[i][0].(string) != vals[i][0].(string) {
			t.Fatalf("capped by-type row %d = %q, want the pin-order first-7 %q",
				i, capped[i][0].(string), vals[i][0].(string))
		}
	}
}

// TestRepositoriesStoryCorpusDispatch pins the whole-corpus
// dispatch totals over the canonical seed: every corpus
// input served with zero undispatched statements on either
// store.
func TestRepositoriesStoryCorpusDispatch(t *testing.T) {
	t.Parallel()
	seed := repositoriesStorySeed()
	fake := repositoriesStoryGraph(t, seed)
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	for _, in := range repositoriesStoryInputs {
		rec := serveRepositoriesIdentical(library, in.target, in.accept)
		if rec.Code < 200 || rec.Code > 499 {
			t.Fatalf("story corpus %s = %d, want a served answer", in.name, rec.Code)
		}
	}
	seed.mu.Lock()
	pgTotal := len(seed.stmts)
	seed.mu.Unlock()
	fake.mu.Lock()
	graphTotal := len(fake.stmts)
	fake.mu.Unlock()
	if pgTotal != 295 || graphTotal != 134 {
		t.Errorf("story corpus dispatch issued %d pg + %d graph statements, want 295 + 134", pgTotal, graphTotal)
	}
}
