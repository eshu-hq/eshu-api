// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"testing"
)

// Repositories L6 story hermetic dispatch proof (epic #69,
// repositories wave, census docs/decisions/repositories-
// census.md L6): the fakes answer every statement the story
// serve issues with per-statement deltas and fail closed on
// unknown shapes. The canonical serve issues 24 PG + 3 graph
// statements with real rows; the corpus totals below pin the
// whole proof. Any unknown shape fails closed in both fakes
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
	if pgTotal != 24 || graphTotal != 3 {
		t.Errorf("story dispatch issued %d pg + %d graph statements, want 24 + 3", pgTotal, graphTotal)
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
	if pgTotal != 308 || graphTotal != 69 {
		t.Errorf("story corpus dispatch issued %d pg + %d graph statements, want 308 + 69", pgTotal, graphTotal)
	}
}
