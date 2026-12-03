// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"testing"
)

// Repositories L5 mixed differential parity, context (#262)
// (epic #69, repositories wave, census
// docs/decisions/repositories-census.md L5): the flipped
// route's flag-ON answer must be byte-identical to the pinned
// coreserve library mux served standalone and to the flag-OFF
// answer relayed from a core origin running that same mux.
// The muxes run over the L5 context seed (read-model-cold PG
// world plus file, entity, and manifest rows) and the shaped
// graph (edge-derived relationships plus count, runtime, api,
// and evidence arms), so the mixed-store fan-out exercises
// the pin's own handler paths on both legs. The seed is fixed
// at build, so every byte compares exactly with no clock
// normalization, including both Accepts, trailing-slash twins,
// the v1 alias, and the flipped-subtree garbage the local
// lane 404s exactly as the core forward does. The per-read
// degradation matrix runs the same three legs over
// failure-injected seeds in TestRepositoriesContextDegradationParity.
// Dead-DB, failure-injection (GraphError shapes, 499 cancel),
// and readiness shapes live in the zero suite. Scoped-class
// denial shapes are proven by ON-relay vs OFF-relay equality.

// mustRepositoriesContextHandler builds a fresh flag-ON
// db-ready dest server over the L5 context seed for validity
// spot checks.
func mustRepositoriesContextHandler(t *testing.T) http.Handler {
	t.Helper()
	_, handler, _, _ := repositoriesL1Server(t, repositoriesContextMux(t, repositoriesContextSeed()), true)
	return handler
}

// repositoriesContextInputs is the #262 corpus: the default
// and envelope shapes, the evidence_detail vocabulary
// (handles plus the invalid 400), the include_dev flag on
// and off, the selector reads (unknown, unknown-canonical,
// ambiguous, catalog-hit, graph), the empty worlds,
// Accepts, and the spelling twins.
var repositoriesContextInputs = []repositoriesParityInput{
	{"default", "/api/v0/repositories/repo-current/context", ""},
	{"default envelope", "/api/v0/repositories/repo-current/context", EnvelopeMIME},
	{"handles detail", "/api/v0/repositories/repo-current/context?evidence_detail=handles", ""},
	{"handles detail envelope", "/api/v0/repositories/repo-current/context?evidence_detail=handles", EnvelopeMIME},
	{"invalid detail", "/api/v0/repositories/repo-current/context?evidence_detail=bogus", ""},
	{"include dev off", "/api/v0/repositories/repo-current/context?include_dev_dependencies=false", ""},
	{"include dev on", "/api/v0/repositories/repo-current/context?include_dev_dependencies=true", ""},
	{"include dev on envelope", "/api/v0/repositories/repo-current/context?include_dev_dependencies=true", EnvelopeMIME},
	{"unknown selector", "/api/v0/repositories/no-such-repo/context", ""},
	{"unknown canonical", "/api/v0/repositories/repo-nope/context", ""},
	{"ambiguous selector", "/api/v0/repositories/ambig/context", ""},
	{"catalog selector", "/api/v0/repositories/payments/context", ""},
	{"catalog selector envelope", "/api/v0/repositories/payments/context", EnvelopeMIME},
	{"graph selector", "/api/v0/repositories/billing-svc/context", ""},
	{"graph selector envelope", "/api/v0/repositories/billing-svc/context", EnvelopeMIME},
	{"canonical short-circuit", "/api/v0/repositories/repo-current/context", ""},
	{"not selected", "/api/v0/repositories/repo-notselected/context", ""},
	{"retired", "/api/v0/repositories/repo-retired/context", ""},
	{"billing", "/api/v0/repositories/repo-billing/context", ""},
	{"trailing slash", "/api/v0/repositories/repo-current/context/", ""},
	{"v1 alias", "/api/v1/repositories/repo-current/context", ""},
	{"v1 alias envelope", "/api/v1/repositories/repo-current/context", EnvelopeMIME},
	{"v1 trailing slash", "/api/v1/repositories/repo-current/context/", ""},
	{"deep garbage", "/api/v0/repositories/repo-current/context/extra/deep", ""},
}

func TestRepositoriesContextParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferentialWithSeed(t, "repositories-context", repositoriesContextInputs, repositoriesContextSeed())

	handler := mustRepositoriesContextHandler(t)
	// Non-vacuous: the default page carries the repository
	// identity, the real fan-out counts, and one real row per
	// mixed-store panel with no partial reasons. Over a seed
	// with empty worlds every panel would still 200 with
	// empty lists, so these assertions must fail if the seed
	// ever loses its rows.
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/context", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("context = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"id":"repo-current"`, `"name":"Current Svc"`,
		`"file_count":17`, `"workload_count":2`, `"platform_count":1`, `"dependency_count":1`,
		`"name":"main"`, `"name":"handler"`,
		`"type":"K8sResource"`, `"type":"TerraformResource"`,
		`"language":"go"`, `"file_count":2`,
		`"package_name":"lodash"`, `"declared_range":"^4.17.21"`,
		`"runtime":"go"`, `"lowest_resolved_major":1`,
		`"target_name":"billing-svc"`, `"type":"DEPENDS_ON"`,
		`"artifact_family":"kubernetes"`, `"id":"ev-1"`,
		`"service_name":"web"`, `"workflow_name":"ci"`,
		`"path":"/api/things"`,
		`"partial_reasons":[]`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("context lacks %s (empty-world parity?): %.600q", want, rec.Body.String())
		}
	}

	// The catalog-hit resolves payments to repo-current and
	// serves its context, not a 404.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/payments/context", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"repo-current"`) {
		t.Errorf("context catalog selector = %d %q, want repo-current's context", rec.Code, rec.Body.String())
	}
	// The graph selector resolves through the graph and serves
	// the same mixed panels from graph-sourced rows.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/billing-svc/context", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("context graph selector = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"id":"repo-billing"`, `"file_count":4`, `"workload_count":1`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("context graph selector lacks %s: %.500q", want, rec.Body.String())
		}
	}
	// The include_dev flag changes the manifest panel: off
	// serves the runtime fact only, on adds the dev fact.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/context?include_dev_dependencies=true", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("context include_dev = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"package_name":"lodash"`, `"package_name":"eslint"`, `"count":2`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("context include_dev lacks %s: %.500q", want, rec.Body.String())
		}
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/context", "")
	if strings.Contains(rec.Body.String(), `"package_name":"eslint"`) {
		t.Errorf("context default carries the dev fact without the flag: %.500q", rec.Body.String())
	}
	// The invalid evidence_detail answers the 400 before any
	// store read.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/context?evidence_detail=bogus", "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid context evidence_detail") {
		t.Errorf("context bogus detail = %d %q, want the 400 shape", rec.Code, rec.Body.String())
	}
	// Selector verdict vocabulary on the local leg.
	for _, tc := range []struct {
		target string
		status int
		want   string
	}{
		{"/api/v0/repositories/no-such-repo/context", http.StatusNotFound, "did not match any indexed repository"},
		{"/api/v0/repositories/repo-nope/context", http.StatusNotFound, "repository not found"},
		{"/api/v0/repositories/ambig/context", http.StatusConflict, "matched multiple repositories"},
	} {
		rec := serveRepositoriesIdentical(handler, tc.target, "")
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("context %s = %d %q, want %d containing %q", tc.target, rec.Code, rec.Body.String(), tc.status, tc.want)
		}
	}
}

// TestRepositoriesContextSeedOrderInvariance is the
// adversarial-probe shape made permanent: swapping seed rows
// must not flip served bytes, because the served order comes
// from the fake's pin-order sorts (entry-points by
// (entity_name, relative_path), manifest facts by
// (observed_at, fact_id), type-filtered entities by
// (relative_path, start_line, entity_id)), never from the
// seed arrangement. The default leg covers the two-row
// entry-points sort; the include-dev leg covers the two-row
// manifest sort.
func TestRepositoriesContextSeedOrderInvariance(t *testing.T) {
	t.Parallel()
	serve := func(seed *repositoriesPGSeed) map[string]string {
		out := map[string]string{}
		for _, target := range []string{
			"/api/v0/repositories/repo-current/context",
			"/api/v0/repositories/repo-current/context?include_dev_dependencies=true",
		} {
			rec := serveRepositoriesIdentical(repositoriesContextMux(t, seed), target, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("context %s = %d, want the handler 200", target, rec.Code)
			}
			out[target] = rec.Body.String()
		}
		return out
	}
	// The swap flips the row arrangement in place on the
	// same seed build (same seed-fixed clock): any byte
	// change is order, never a clock second. The fake only
	// reads seed rows, so serving twice over one seed is
	// safe.
	seed := repositoriesContextSeed()
	base := serve(seed)
	// Pin direction, not just determinism: the pin serves
	// entry-points in (entity_name, relative_path) order
	// (handler before main) and manifest facts in
	// (observed_at, fact_id) order (lodash before eslint).
	// The seed arranges both pairs the other way around, so
	// these assertions fail if the sorts regress to seed
	// order or flip direction.
	def := base["/api/v0/repositories/repo-current/context"]
	if h, m := strings.Index(def, `"name":"handler"`), strings.Index(def, `"name":"main"`); h < 0 || m < 0 || h > m {
		t.Errorf("entry-points not in pin order (handler@%d main@%d): %.400q", h, m, def)
	}
	dev := base["/api/v0/repositories/repo-current/context?include_dev_dependencies=true"]
	if l, e := strings.Index(dev, `"package_name":"lodash"`), strings.Index(dev, `"package_name":"eslint"`); l < 0 || e < 0 || l > e {
		t.Errorf("manifest facts not in pin order (lodash@%d eslint@%d): %.400q", l, e, dev)
	}
	ents := seed.contextEntities["repo-current"]
	ents[0], ents[1] = ents[1], ents[0]
	ents[2], ents[3] = ents[3], ents[2]
	facts := seed.manifestFacts["repo-current"]
	facts[0], facts[1] = facts[1], facts[0]
	got := serve(seed)
	for target, want := range base {
		if got[target] == want {
			continue
		}
		at := 0
		for at < len(got[target]) && at < len(want) && got[target][at] == want[at] {
			at++
		}
		lo := at - 120
		if lo < 0 {
			lo = 0
		}
		hig := at + 200
		if hig > len(got[target]) {
			hig = len(got[target])
		}
		hiw := at + 200
		if hiw > len(want) {
			hiw = len(want)
		}
		t.Errorf("seed-row swap flipped %s bytes at offset %d:\n got ...%.300q...\nwant ...%.300q...", target, at, got[target][lo:hig], want[lo:hiw])
	}
}

// runRepositoriesContextDifferential is the
// seed-plus-graph-extra differential for corpora whose PG
// world references repositories outside the six canned graph
// rows: the same ON-vs-standalone and OFF-forward-vs-ON
// byte-parity legs as runRepositoriesDualDifferentialWithSeed
// over a caller-built library.
func runRepositoriesContextDifferential(t *testing.T, route string, inputs []repositoriesParityInput, library http.Handler) {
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
	counter.AssertZero(t, "repositories l5 "+route+" parity")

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

// TestRepositoriesContextTruncationParity pins truncation on the
// far-over-cap world in parity: over a world with 50001 indexed
// files the serve clips the file window at exactly 5000 and
// discloses the truncation reason, still 200 on all three
// legs. Exact-threshold behavior (4999/5000/5001 files) is not
// served here; it is covered implicitly by pin parity.
func TestRepositoriesContextTruncationParity(t *testing.T) {
	t.Parallel()
	seed := repositoriesContextCapSeed()
	library := repositoriesContextMux(t, seed, repositoriesCapGraphRow())
	runRepositoriesContextDifferential(t, "repositories-context-cap",
		[]repositoriesParityInput{
			{"window clips", "/api/v0/repositories/repo-huge/context", ""},
			{"window clips envelope", "/api/v0/repositories/repo-huge/context", EnvelopeMIME},
		}, library)

	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-huge/context", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("context cap = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"repository_context_file_read_truncated_at_5000"`,
		`"file_count":50001`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("context cap lacks %s (window never clipped?): %.600q", want, rec.Body.String())
		}
	}
}
