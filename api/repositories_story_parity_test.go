// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"testing"
)

// Repositories L6 story differential parity, story (#266)
// (epic #69, repositories wave, census
// docs/decisions/repositories-census.md L6): the flipped
// route's flag-ON answer must be byte-identical to the pinned
// coreserve library mux served standalone and to the flag-OFF
// answer relayed from a core origin running that same mux.
// The muxes run over the L6 story seed (warm read-model PG
// world plus file, entity, documentation, support, and
// run-correlation rows) and the shaped story graph
// (edge-derived relationships plus count, evidence, and
// string-row arms), so the whole story serve exercises the
// pin's own handler paths on both legs. The seed is fixed
// at build, so every byte compares exactly with no clock
// normalization, including both Accepts, trailing-slash
// twins, the v1 alias, and the flipped-subtree garbage the
// local lane 404s exactly as the core forward does. The
// per-read degradation matrix runs the same three legs over
// failure-injected seeds in
// TestRepositoriesStoryDegradationParity. Dead-DB,
// failure-injection (GraphError shapes, 499 cancel), and
// readiness shapes live in the zero suite. Scoped-class
// denial shapes are proven by ON-relay vs OFF-relay
// equality.

// mustRepositoriesStoryHandler builds a fresh flag-ON
// db-ready dest server over the L6 story seed for validity
// spot checks.
func mustRepositoriesStoryHandler(t *testing.T) http.Handler {
	t.Helper()
	_, handler, _, _ := repositoriesL1Server(t, repositoriesStoryMux(t, repositoriesStorySeed()), true)
	return handler
}

// repositoriesStoryInputs is the #266 corpus: the default
// and envelope shapes, the evidence_detail vocabulary
// (full, handles, invalid 400), the selector reads
// (unknown, unknown-canonical, ambiguous, catalog-hit,
// graph), the empty worlds, Accepts, and the spelling
// twins.
var repositoriesStoryInputs = []repositoriesParityInput{
	{"default", "/api/v0/repositories/repo-current/story", ""},
	{"default envelope", "/api/v0/repositories/repo-current/story", EnvelopeMIME},
	{"full detail", "/api/v0/repositories/repo-current/story?evidence_detail=full", ""},
	{"handles detail", "/api/v0/repositories/repo-current/story?evidence_detail=handles", ""},
	{"handles detail envelope", "/api/v0/repositories/repo-current/story?evidence_detail=handles", EnvelopeMIME},
	{"invalid detail", "/api/v0/repositories/repo-current/story?evidence_detail=bogus", ""},
	{"unknown selector", "/api/v0/repositories/no-such-repo/story", ""},
	{"unknown canonical", "/api/v0/repositories/repo-nope/story", ""},
	{"ambiguous selector", "/api/v0/repositories/ambig/story", ""},
	{"catalog selector", "/api/v0/repositories/payments/story", ""},
	{"catalog selector envelope", "/api/v0/repositories/payments/story", EnvelopeMIME},
	{"graph selector", "/api/v0/repositories/billing-svc/story", ""},
	{"graph selector envelope", "/api/v0/repositories/billing-svc/story", EnvelopeMIME},
	{"canonical short-circuit", "/api/v0/repositories/repo-current/story", ""},
	{"not selected", "/api/v0/repositories/repo-notselected/story", ""},
	{"retired", "/api/v0/repositories/repo-retired/story", ""},
	{"billing", "/api/v0/repositories/repo-billing/story", ""},
	{"trailing slash", "/api/v0/repositories/repo-current/story/", ""},
	{"v1 alias", "/api/v1/repositories/repo-current/story", ""},
	{"v1 alias envelope", "/api/v1/repositories/repo-current/story", EnvelopeMIME},
	{"v1 trailing slash", "/api/v1/repositories/repo-current/story/", ""},
	{"deep garbage", "/api/v0/repositories/repo-current/story/extra/deep", ""},
}

func TestRepositoriesStoryParity(t *testing.T) {
	t.Parallel()
	library := repositoriesStoryMux(t, repositoriesStorySeed())
	runRepositoriesStoryDifferential(t, "repositories-story", repositoriesStoryInputs, library)

	handler := mustRepositoriesStoryHandler(t)
	// Non-vacuous: the default page carries the repository
	// identity, the read-model summary, and one real row
	// per story panel with no partial reasons. Over a seed
	// with empty worlds every panel would still 200 with
	// empty lists, so these assertions must fail if the seed
	// ever loses its rows.
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"id":"repo-current"`, `"name":"Current Svc"`,
		`"workloads":["api","web"]`, `"dependency_count":1`,
		`"platforms":[]`,
		`"finding_count":1`, `"target_support":`,
		`"live_run_correlations":`,
		`"deployment_evidence"`,
		`"partial_reasons":[]`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("story lacks %s (empty-world parity?): %.600q", want, rec.Body.String())
		}
	}

	// The catalog-hit resolves payments to repo-current and
	// serves its story, not a 404.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/payments/story", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"repo-current"`) {
		t.Errorf("story catalog selector = %d %q, want repo-current's story", rec.Code, rec.Body.String())
	}
	// The graph selector resolves through the graph and
	// serves the same warm panels from graph-sourced rows.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/billing-svc/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story graph selector = %d, want the handler 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"id":"repo-billing"`) {
		t.Errorf("story graph selector lacks repo-billing: %.500q", rec.Body.String())
	}
	// The invalid evidence_detail answers the 400 before any
	// store read.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/story?evidence_detail=bogus", "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid context evidence_detail") {
		t.Errorf("story bogus detail = %d %q, want the 400 shape", rec.Code, rec.Body.String())
	}
	// Selector verdict vocabulary on the local leg.
	for _, tc := range []struct {
		target string
		status int
		want   string
	}{
		{"/api/v0/repositories/no-such-repo/story", http.StatusNotFound, "did not match any indexed repository"},
		{"/api/v0/repositories/repo-nope/story", http.StatusNotFound, "repository not found"},
		{"/api/v0/repositories/ambig/story", http.StatusConflict, "matched multiple repositories"},
	} {
		rec := serveRepositoriesIdentical(handler, tc.target, "")
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("story %s = %d %q, want %d containing %q", tc.target, rec.Code, rec.Body.String(), tc.status, tc.want)
		}
	}
}

// runRepositoriesStoryDifferential is the seed-plus-graph
// differential for the story corpora: the same ON-vs-standalone
// and OFF-forward-vs-ON byte-parity legs as
// runRepositoriesDualDifferentialWithSeed over a caller-built
// library (the story seed needs the story graph extras the
// shared builder cannot take).
func runRepositoriesStoryDifferential(t *testing.T, route string, inputs []repositoriesParityInput, library http.Handler) {
	t.Helper()
	srv, handler, core, counter := repositoriesL1Server(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range inputs {
		want := serveRepositoriesIdentical(standalone, in.target, in.accept)
		got := serveRepositoriesIdentical(handler, in.target, in.accept)
		assertRepositoriesParity(t, route+"/"+in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("%s: core hits = %d, want 0", route, core.hits)
	}
	counter.AssertZero(t, "repositories l6 "+route+" parity")

	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(coreServer.URL, skeletonTestKey).
		WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)
	for _, in := range inputs {
		fwd.WithRepositoriesCompute(false)
		before := coreHits.callCount()
		want := serveRepositoriesIdentical(fwdHandler, in.target, in.accept)
		if got := coreHits.callCount(); got != before+1 {
			t.Errorf("%s/%s: OFF leg core-origin hits %d -> %d, want exactly one forward", route, in.name, before, got)
		}
		fwd.WithRepositoriesCompute(true)
		got := serveRepositoriesIdentical(fwdHandler, in.target, in.accept)
		if hits := coreHits.callCount(); hits != before+1 {
			t.Errorf("%s/%s: ON leg core-origin hits %d -> %d, want no core contact", route, in.name, before+1, hits)
		}
		assertRepositoriesParity(t, route+"/off-forward/"+in.name, got, want)
	}
}
