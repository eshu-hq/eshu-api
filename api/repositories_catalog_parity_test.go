// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Catalog differential parity suite (epic #69, issue #198):
// proves GET /api/v0/catalog flag-ON responses are byte-identical to
// both the standalone coreserve.NewCoreServeMux and the flag-OFF
// forward relayed from a core origin running the same mux, across
// plain + envelope Accept, limit clamping, slash twin, v1 alias,
// populated/empty worlds, non-fatal degradations, and fatal 500s.

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

var repositoriesCatalogInputs = []repositoriesParityInput{
	{"default", "/api/v0/catalog", ""},
	{"default envelope", "/api/v0/catalog", EnvelopeMIME},
	{"limit 1 truncated", "/api/v0/catalog?limit=1", ""},
	{"limit 1 envelope", "/api/v0/catalog?limit=1", EnvelopeMIME},
	{"limit zero clamps default", "/api/v0/catalog?limit=0", ""},
	{"limit negative clamps default", "/api/v0/catalog?limit=-5", ""},
	{"limit over max clamps 5000", "/api/v0/catalog?limit=99999", ""},
	{"limit non-numeric clamps default", "/api/v0/catalog?limit=abc", ""},
	{"trailing slash", "/api/v0/catalog/", ""},
	{"trailing slash envelope", "/api/v0/catalog/", EnvelopeMIME},
	{"v1 alias", "/api/v1/catalog", ""},
	{"v1 alias envelope", "/api/v1/catalog", EnvelopeMIME},
	{"v1 trailing slash", "/api/v1/catalog/", ""},
	{"deep subpath", "/api/v0/catalog/extra", ""},
}

// runRepositoriesCatalogDifferential runs both ON-vs-standalone and
// OFF-forward-vs-ON byte-parity legs for catalog over library, with
// core-origin hit counting proving OFF forwards and ON never does.
func runRepositoriesCatalogDifferential(t *testing.T, label string, inputs []repositoriesParityInput, library http.Handler) {
	t.Helper()

	srv, handler, core, counter := catalogServer(t, library, true, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range inputs {
		want := serveRepositoriesIdentical(standalone, in.target, in.accept)
		got := serveRepositoriesIdentical(handler, in.target, in.accept)
		assertRepositoriesParity(t, label+"/"+in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("%s: core hits = %d, want 0", label, core.hits)
	}
	counter.AssertZero(t, "catalog "+label+" parity")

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
		fwd.WithCatalogCompute(false)
		before := coreHits.callCount()
		want := serveRepositoriesIdentical(fwdHandler, in.target, in.accept)
		if got := coreHits.callCount(); got != before+1 {
			t.Errorf("%s/%s: OFF leg core-origin hits %d -> %d, want exactly one forward", label, in.name, before, got)
		}
		fwd.WithCatalogCompute(true)
		got := serveRepositoriesIdentical(fwdHandler, in.target, in.accept)
		if hits := coreHits.callCount(); hits != before+1 {
			t.Errorf("%s/%s: ON leg core-origin hits %d -> %d, want no core contact", label, in.name, before+1, hits)
		}
		assertRepositoriesParity(t, label+"/off-forward/"+in.name, got, want)
	}
}

func TestRepositoriesCatalogParity(t *testing.T) {
	t.Parallel()

	pg, graph := catalogPopulatedWorld()
	library := catalogMuxOver(t, catalogFakeDB(t, pg), graph)
	runRepositoriesCatalogDifferential(t, "populated", repositoriesCatalogInputs, library)

	_, handler, _, _ := catalogServer(t, library, true, true)

	// Non-vacuous populated assertions: repositories, is_dependency,
	// graph workloads + environments + same_name_siblings, merged
	// identity-only workload, service-catalog correlation enrichment,
	// services filtering, and counts.
	rec := serveRepositoriesIdentical(handler, "/api/v0/catalog", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog = %d %q, want 200", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"id":"repo-api"`,
		`"id":"repo-shared"`, `"is_dependency":true`,
		`"id":"workload:repo-api:api-gw"`,
		`"environments":["eu-west","prod","staging"]`,
		`"same_name_siblings":1`,
		`"tier":"tier-1"`, `"category":"service"`, `"domain":"team-platform"`,
		`"name":"ledger"`, `"materialization_status":"identity_only"`,
		`"tier":"tier-2"`, `"domain":"team-payments"`,
		`"counts":{"repositories":3,"services":2,"workloads":3}`,
		`"count":6`,
		`"limit":2000`,
		`"truncated":false`,
		`"workloads_truncated":false`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("populated catalog body lacks %s:\n%s", want, body)
		}
	}

	// Verify limit=1 sets truncated=true and workloads_truncated=true.
	trunc := serveRepositoriesIdentical(handler, "/api/v0/catalog?limit=1", "")
	if trunc.Code != http.StatusOK {
		t.Fatalf("catalog limit=1 = %d %q, want 200", trunc.Code, trunc.Body.String())
	}
	for _, want := range []string{`"limit":1`, `"truncated":true`, `"workloads_truncated":true`} {
		if !strings.Contains(trunc.Body.String(), want) {
			t.Errorf("limit=1 body lacks %s: %s", want, trunc.Body.String())
		}
	}

	// Verify limit clamping upper bound (5000) and default (2000).
	hi := serveRepositoriesIdentical(handler, "/api/v0/catalog?limit=99999", "")
	if hi.Code != http.StatusOK || !strings.Contains(hi.Body.String(), `"limit":5000`) {
		t.Errorf("limit=99999 = %d %q, want limit clamped to 5000", hi.Code, hi.Body.String())
	}
	lo := serveRepositoriesIdentical(handler, "/api/v0/catalog?limit=-5", "")
	if lo.Code != http.StatusOK || !strings.Contains(lo.Body.String(), `"limit":2000`) {
		t.Errorf("limit=-5 = %d %q, want limit clamped to 2000", lo.Code, lo.Body.String())
	}

	// Slash twin matches core's 404.
	slash := serveRepositoriesIdentical(handler, "/api/v0/catalog/", "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("catalog trailing slash = %d %q, want 404", slash.Code, slash.Body.String())
	}
}

func TestRepositoriesCatalogEmptyParity(t *testing.T) {
	t.Parallel()

	pg, graph := catalogEmptyWorld()
	library := catalogMuxOver(t, catalogFakeDB(t, pg), graph)
	inputs := []repositoriesParityInput{
		{"empty", "/api/v0/catalog", ""},
		{"empty envelope", "/api/v0/catalog", EnvelopeMIME},
		{"empty v1", "/api/v1/catalog", ""},
	}
	runRepositoriesCatalogDifferential(t, "empty", inputs, library)

	_, handler, _, _ := catalogServer(t, library, true, true)
	rec := serveRepositoriesIdentical(handler, "/api/v0/catalog", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty catalog = %d %q, want 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"repositories":[]`, `"workloads":[]`, `"services":[]`,
		`"counts":{"repositories":0,"services":0,"workloads":0}`,
		`"count":0`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("empty catalog lacks %s: %s", want, rec.Body.String())
		}
	}
}

// TestRepositoriesCatalogDegradationAndErrorParity pins both
// non-fatal degradations (dependency-edge error discloses limitation
// without setting truncated; correlation PG error degrades to
// unenriched 200) and fatal store errors (500 with no backend text
// leakage) in full dual parity.
func TestRepositoriesCatalogDegradationAndErrorParity(t *testing.T) {
	t.Parallel()

	const marker = "catalog-forced-backend-secret-marker"

	t.Run("dependency edge degradation discloses limitation", func(t *testing.T) {
		t.Parallel()
		pg, graph := catalogPopulatedWorld()
		graph.fail = map[string]error{"target_ids": errors.New(marker)}
		library := catalogMuxOver(t, catalogFakeDB(t, pg), graph)
		runRepositoriesCatalogDifferential(t, "dep-degraded", []repositoriesParityInput{
			{"plain", "/api/v0/catalog", ""},
			{"envelope", "/api/v0/catalog", EnvelopeMIME},
		}, library)
		_, handler, _, _ := catalogServer(t, library, true, true)
		rec := serveRepositoriesIdentical(handler, "/api/v0/catalog", "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"dependency_marker_evidence_incomplete"`) {
			t.Errorf("dep degraded = %d %q, want 200 with limitation", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), marker) {
			t.Errorf("dep degraded leaked backend marker: %q", rec.Body.String())
		}
	})

	t.Run("correlation PG failure degrades gracefully", func(t *testing.T) {
		t.Parallel()
		pg, graph := catalogPopulatedWorld()
		pg.fail = map[string]error{"candidate_repository_ids": errors.New(marker)}
		library := catalogMuxOver(t, catalogFakeDB(t, pg), graph)
		runRepositoriesCatalogDifferential(t, "corr-degraded", []repositoriesParityInput{
			{"plain", "/api/v0/catalog", ""},
		}, library)
		_, handler, _, _ := catalogServer(t, library, true, true)
		rec := serveRepositoriesIdentical(handler, "/api/v0/catalog", "")
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"tier":"tier-1"`) {
			t.Errorf("corr degraded = %d %q, want unenriched 200", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), marker) {
			t.Errorf("corr degraded leaked backend marker: %q", rec.Body.String())
		}
	})

	fatalCases := []struct {
		name      string
		graphFrag string
		pgFrag    string
		deadDB    bool
	}{
		{"graph repo list error", "ORDER BY r.name, r.id", "", false},
		{"graph workload base error", "coalesce(w.kind, 'workload')", "", false},
		{"graph workload repo enrichment error", "repo.id AS repo_id", "", false},
		{"pg workload identities error", "", "reducer_workload_identity", false},
		{"dead db fails closed 500", "", "", true},
	}
	for _, tc := range fatalCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pg, graph := catalogPopulatedWorld()
			if tc.graphFrag != "" {
				graph.fail = map[string]error{tc.graphFrag: errors.New(marker)}
			}
			if tc.pgFrag != "" {
				pg.fail = map[string]error{tc.pgFrag: errors.New(marker)}
			}
			db := catalogFakeDB(t, pg)
			if tc.deadDB {
				db = repositoriesDeadDB(t)
			}
			library := catalogMuxOver(t, db, graph)
			runRepositoriesCatalogDifferential(t, tc.name, []repositoriesParityInput{
				{"plain", "/api/v0/catalog", ""},
				{"envelope", "/api/v0/catalog", EnvelopeMIME},
			}, library)
			_, handler, _, _ := catalogServer(t, library, true, true)
			rec := serveRepositoriesIdentical(handler, "/api/v0/catalog", "")
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("%s = %d %q, want 500", tc.name, rec.Code, rec.Body.String())
			}
			for _, leaked := range []string{marker, "127.0.0.1", "password", "dial"} {
				if strings.Contains(rec.Body.String(), leaked) {
					t.Errorf("%s leaked backend text %q: %q", tc.name, leaked, rec.Body.String())
				}
			}
		})
	}
}
