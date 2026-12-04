// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #248 deny, flag-OFF identity, zero-core, readiness,
// budget, and telemetry proof (census
// docs/decisions/package-registry-census.md, #248 section). The route
// is graph + PG (needsDB=true): the shared-key class is served locally
// only when BOTH the graph source and the reader pool are ready,
// because a library without the pool has no Content catalog and a
// failing correlation store, shapes core never answers. Foreign
// credential classes still relay explicitly and credential-less
// callers still take the standing 401 with zero core contact.

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Valid correlation queries, one per local-evidence shape: resolved
// through the Content catalog (non-empty), through the graph fallback
// (non-empty), and an empty page (the readiness probe runs).
const (
	packageRegistryCorrelationsCatalogQuery = "?repository_id=payments&limit=10"
	packageRegistryCorrelationsGraphQuery   = "?repository_id=legacy&limit=10"
	packageRegistryCorrelationsEmptyQuery   = "?repository_id=quiet&limit=10"
)

// packageRegistryCorrelationsSpellings are the census-valid shared-key
// spellings of the flipped route: exact, slash twin, and both v1 forms.
var packageRegistryCorrelationsSpellings = []string{
	packageRegistryCorrelationsTarget,
	packageRegistryCorrelationsTarget + "/",
	"/api/v1/package-registry/correlations",
	"/api/v1/package-registry/correlations/",
}

// packageRegistryCorrelationsSeededLibrary is the pinned library over
// the scripted world with the collector configured.
func packageRegistryCorrelationsSeededLibrary(t *testing.T) http.Handler {
	t.Helper()
	return packageRegistryCorrelationsLibrary(t,
		newPackageRegistryCorrelationsWorld(packageRegistryCollectorKind), newPackageRegistryCorrelationsGraph())
}

// TestZeroCore_PackageRegistryCorrelationsClaim is the static zero-core
// half for #248: the flipped terminal's handler closure reaches no
// core sink.
func TestZeroCore_PackageRegistryCorrelationsClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/package-registry/correlations", Handler: "Server.servePackageRegistryCorrelationsLocal", Credential: "shared-key"},
	})
}

// TestPackageRegistryCorrelationsDenyMatrix pins the credential classes
// with the flag ON: foreign and session relay to core explicitly, junk
// and none take the standing 401 with zero core contact, and the
// library is never entered by a non-shared-key class.
func TestPackageRegistryCorrelationsDenyMatrix(t *testing.T) {
	t.Parallel()
	for _, spelling := range packageRegistryCorrelationsSpellings {
		target := spelling + packageRegistryCorrelationsCatalogQuery
		t.Run(spelling, func(t *testing.T) {
			t.Parallel()
			library := &packageRegistryCountingMux{Handler: packageRegistryCorrelationsSeededLibrary(t)}
			h := newPackageRegistryHarness(t, library, true)
			for _, class := range []string{"foreign", "session"} {
				before := h.core.hits
				rec := servePackageRegistryClass(t, h.handler, target, class)
				if h.core.hits != before+1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Errorf("%s: %d %q with core hits %d->%d, want the explicit relay", class, rec.Code, rec.Body.String(), before, h.core.hits)
				}
			}
			for _, class := range []string{"junk", "none"} {
				before := h.core.hits
				rec := servePackageRegistryClass(t, h.handler, target, class)
				if rec.Code != http.StatusUnauthorized || h.core.hits != before {
					t.Errorf("%s: %d with core hits %d->%d, want the standing 401 and no core contact", class, rec.Code, before, h.core.hits)
				}
			}
			if got := library.calls.Load(); got != 0 {
				t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
			}
		})
	}
}

// TestPackageRegistryCorrelationsDenyTelemetry pins the authorizer and
// dispatch observations: a shared-key call files authorizer allow and a
// local_ok dispatch; a non-all-scopes caller on the local seam files
// authorizer deny and a denied dispatch, with the library untouched.
func TestPackageRegistryCorrelationsDenyTelemetry(t *testing.T) {
	t.Parallel()
	library := &packageRegistryCountingMux{Handler: packageRegistryCorrelationsSeededLibrary(t)}
	h := newPackageRegistryHarness(t, library, true)
	if rec := servePackageRegistryClass(t, h.handler, packageRegistryCorrelationsTarget+packageRegistryCorrelationsCatalogQuery, "shared-key"); rec.Code != http.StatusOK {
		t.Fatalf("shared-key = %d %q, want the library 200", rec.Code, rec.Body.String())
	}
	snap := h.tel.snapshot()
	if got := snap.authorizer["package_registry"]["allow"]; got != 1 {
		t.Errorf("authorizer allow = %d, want 1", got)
	}
	if got := snap.dispatches["package_registry"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("dispatch local_ok = %d, want 1", got)
	}

	denied := newPackageRegistryHarness(t, library, true)
	before := library.calls.Load()
	rec := httptest.NewRecorder()
	denied.srv.servePackageRegistryLocalAs(rec, authedRequest(http.MethodGet, packageRegistryCorrelationsTarget+packageRegistryCorrelationsCatalogQuery), false, true)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), d4FamilyDenyMessage) {
		t.Errorf("non-all-scopes = %d %q, want the documented family 403", rec.Code, rec.Body.String())
	}
	snap = denied.tel.snapshot()
	if got := snap.authorizer["package_registry"]["deny"]; got != 1 {
		t.Errorf("authorizer deny = %d, want 1", got)
	}
	if got := snap.dispatches["package_registry"][viaNative][outcomeDenied]; got != 1 {
		t.Errorf("dispatch denied = %d, want 1", got)
	}
	if library.calls.Load() != before {
		t.Errorf("library calls moved on a deny: %d -> %d", before, library.calls.Load())
	}
	denied.counter.AssertZero(t, "package registry correlations deny telemetry")
}

// TestPackageRegistryCorrelationsFlagOffIdentity pins the rollback:
// with the flag OFF every spelling and selector form forwards exactly
// once, the core bytes come back untouched, and the attached library is
// never entered.
func TestPackageRegistryCorrelationsFlagOffIdentity(t *testing.T) {
	t.Parallel()
	core := &stubCore{
		status: http.StatusOK, body: `{"relayed":true,"n":42}`,
		header: http.Header{"X-Core-Marker": []string{"core-origin"}},
	}
	upstream := newLingerServer(t, core.handler())
	t.Cleanup(upstream.Close)
	library := &countingLibrary{body: `{"local":true}`}
	handler := NewServer(upstream.URL, skeletonTestKey).
		WithPackageRegistryLibrary(library).WithPackageRegistryGraphReady(true).WithPackageRegistryDBReady(true).
		Handler(DefaultV0Sunset)
	var targets []string
	for _, spelling := range packageRegistryCorrelationsSpellings {
		targets = append(targets, spelling+packageRegistryCorrelationsCatalogQuery)
	}
	targets = append(targets,
		packageRegistryCorrelationsTarget+packageRegistryCorrelationsGraphQuery,
		packageRegistryCorrelationsTarget+packageRegistryCorrelationsEmptyQuery,
		packageRegistryCorrelationsTarget+"?package_id=pkg:npm/left-pad&limit=5")
	for _, target := range targets {
		before := core.hits
		rec := serveRepositoriesGet(handler, target)
		if core.hits != before+1 {
			t.Errorf("%s: core hits %d -> %d, want exactly one forward", target, before, core.hits)
		}
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true,"n":42}` || rec.Header().Get("X-Core-Marker") != "core-origin" {
			t.Errorf("%s: %d %q marker=%q, want the untouched core answer", target, rec.Code, rec.Body.String(), rec.Header().Get("X-Core-Marker"))
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0 with the flag OFF", library.callCount())
	}
}

// TestPackageRegistryCorrelationsOnUsesNoCore pins the full runtime
// zero-core claim on the real library serve over the scripted world:
// every spelling answers locally (exact and v1 the handler 200, the
// slash twins the library's own 404), the core counter, the stub core,
// and http.DefaultTransport stay at zero, and the library's own
// correlations span is observed. The catalog query proves the Content
// catalog read the local Postgres world; the graph query proves the
// selector fallback read the local graph (neo4j store span); the empty
// query proves the readiness probe read the local world. Not parallel:
// it swaps http.DefaultTransport.
func TestPackageRegistryCorrelationsOnUsesNoCore(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })
	spans := installPackageRegistryLibrarySpans()

	for _, spelling := range packageRegistryCorrelationsSpellings {
		for _, query := range []string{packageRegistryCorrelationsCatalogQuery, packageRegistryCorrelationsGraphQuery, packageRegistryCorrelationsEmptyQuery} {
			target := spelling + query
			world := newPackageRegistryCorrelationsWorld(packageRegistryCollectorKind)
			h := newPackageRegistryHarness(t, packageRegistryCorrelationsLibrary(t, world, newPackageRegistryCorrelationsGraph()), true)

			recorder := &storespans.RecordingStoreSpans{}
			req := authedRequest(http.MethodGet, target)
			req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
			req, traceID, endScope := spans.withRequestScope(req)
			rec := httptest.NewRecorder()
			h.handler.ServeHTTP(rec, req)
			endScope()
			if strings.HasSuffix(spelling, "/") {
				if rec.Code != http.StatusNotFound {
					t.Errorf("%s: = %d %q, want the library's local 404", target, rec.Code, rec.Body.String())
				}
			} else {
				if rec.Code != http.StatusOK {
					t.Fatalf("%s: = %d %q, want the local handler 200", target, rec.Code, rec.Body.String())
				}
				assertPackageRegistryCorrelationsLocalEvidence(t, target, query, rec, recorder, spans.spanNamesFor(traceID), world)
			}
			if got := tripwire.calls.Load(); got != 0 {
				t.Fatalf("%s: http.DefaultClient calls = %d, want 0", target, got)
			}
			if h.core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", target, h.core.hits)
			}
			h.counter.AssertZero(t, "package registry correlations "+target)
		}
	}
}

// assertPackageRegistryCorrelationsLocalEvidence checks the local-serve
// evidence of one 200: the library span, the catalog read against the
// local world, the neo4j store span exactly when the selector fell back
// to the graph, and the readiness probe exactly when the page was empty.
func assertPackageRegistryCorrelationsLocalEvidence(t *testing.T, target, query string, rec *httptest.ResponseRecorder, recorder *storespans.RecordingStoreSpans, libSpans []string, world *packageRegistryCorrelationsWorld) {
	t.Helper()
	if names := strings.Join(libSpans, ","); !strings.Contains(names, "query.package_registry_correlations") {
		t.Errorf("%s: library spans %q lack query.package_registry_correlations", target, names)
	}
	if reads := world.catalogReads(); len(reads) != 1 {
		t.Errorf("%s: catalog reads = %q, want one from the local Postgres world", target, reads)
	}
	if reads := world.factReads(); len(reads) != 1 {
		t.Errorf("%s: correlation reads = %q, want one from the local Postgres world", target, reads)
	}
	graphSpan := false
	for _, span := range recorder.Snapshot() {
		if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
			graphSpan = true
		}
	}
	// Only the graph-fallback selector reads the graph; the catalog
	// resolves the other two (quiet is a catalog row with no facts).
	if want := query == packageRegistryCorrelationsGraphQuery; graphSpan != want {
		t.Errorf("%s: neo4j span = %v, want %v", target, graphSpan, want)
	}
	probes := world.pg.collectorProbes()
	if query == packageRegistryCorrelationsEmptyQuery {
		if len(probes) != 1 || probes[0] != packageRegistryCollectorKind {
			t.Errorf("%s: readiness probes = %q, want one %s probe from the local Postgres world", target, probes, packageRegistryCollectorKind)
		}
		packageRegistryAssertBody(t, target, rec.Body.String(), `"readiness_state":"ready_zero_results"`)
		return
	}
	if len(probes) != 0 {
		t.Errorf("%s: readiness probes = %q, want none on a non-empty page", target, probes)
	}
}

// TestPackageRegistryCorrelationsReadiness pins the readiness split: an
// unready reader pool, an unready graph, or an absent library each
// answer the not-configured 503 before the library is touched, with
// zero core contact. The unready-pool leg first pins the premise on a
// library built with no pool: it answers a 500 for a package_id
// selector (no correlation store) where core answers 200.
func TestPackageRegistryCorrelationsReadiness(t *testing.T) {
	t.Parallel()
	queries := []string{packageRegistryCorrelationsCatalogQuery, packageRegistryCorrelationsGraphQuery, packageRegistryCorrelationsEmptyQuery, "?package_id=pkg:npm/left-pad&limit=5"}
	t.Run("both ready serves", func(t *testing.T) {
		t.Parallel()
		library := &packageRegistryCountingMux{Handler: packageRegistryCorrelationsSeededLibrary(t)}
		h := newPackageRegistryHarness(t, library, true)
		rec := serveRepositoriesGet(h.handler, packageRegistryCorrelationsTarget+packageRegistryCorrelationsCatalogQuery)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"correlation_id":"fact-001"`) {
			t.Errorf("got %d %q, want the library 200", rec.Code, rec.Body.String())
		}
		if library.calls.Load() != 1 || h.core.hits != 0 {
			t.Errorf("library calls %d core hits %d, want 1/0", library.calls.Load(), h.core.hits)
		}
	})
	t.Run("db unready", func(t *testing.T) {
		t.Parallel()
		var noPool *sql.DB
		library := &packageRegistryCountingMux{Handler: packageRegistryLibraryOver(t, noPool, newPackageRegistryCorrelationsGraph())}
		leak := servePackageRegistryIdentical(library.Handler, packageRegistryCorrelationsTarget+"?package_id=pkg:npm/left-pad&limit=5", "")
		if leak.Code != http.StatusInternalServerError {
			t.Fatalf("poolless library = %d %q, want the 500 the dbReady gate exists to keep off the wire", leak.Code, leak.Body.String())
		}
		library.calls.Store(0)
		h := newPackageRegistryHarness(t, library, false)
		for _, spelling := range packageRegistryCorrelationsSpellings {
			for _, query := range queries {
				packageRegistryNotConfigured(t, serveRepositoriesGet(h.handler, spelling+query))
			}
		}
		if library.calls.Load() != 0 || h.core.hits != 0 {
			t.Errorf("library calls %d core hits %d, want 0/0", library.calls.Load(), h.core.hits)
		}
		want := uint64(len(queries) * len(packageRegistryCorrelationsSpellings))
		if got := h.tel.snapshot().dispatches["package_registry"][viaNative][outcomeLocal503]; got != want {
			t.Errorf("local_503 = %d, want %d", got, want)
		}
		h.counter.AssertZero(t, "package registry correlations db unready")
	})
	t.Run("graph unready", func(t *testing.T) {
		t.Parallel()
		library := &packageRegistryCountingMux{Handler: packageRegistryCorrelationsSeededLibrary(t)}
		h := newPackageRegistryHarness(t, library, true)
		h.srv.WithPackageRegistryGraphReady(false)
		for _, spelling := range packageRegistryCorrelationsSpellings {
			packageRegistryNotConfigured(t, serveRepositoriesGet(h.handler, spelling+packageRegistryCorrelationsCatalogQuery))
		}
		if library.calls.Load() != 0 || h.core.hits != 0 {
			t.Errorf("library calls %d core hits %d, want 0/0", library.calls.Load(), h.core.hits)
		}
		if got := h.tel.snapshot().dispatches["package_registry"][viaNative][outcomeLocal503]; got != uint64(len(packageRegistryCorrelationsSpellings)) {
			t.Errorf("local_503 = %d, want %d", got, len(packageRegistryCorrelationsSpellings))
		}
		h.counter.AssertZero(t, "package registry correlations graph unready")
	})
	t.Run("library absent", func(t *testing.T) {
		t.Parallel()
		h := newPackageRegistryHarness(t, nil, true)
		h.srv.WithPackageRegistryLibrary(nil)
		packageRegistryNotConfigured(t, serveRepositoriesGet(h.handler, packageRegistryCorrelationsTarget+packageRegistryCorrelationsCatalogQuery))
		if h.core.hits != 0 {
			t.Errorf("core hits = %d, want 0", h.core.hits)
		}
	})
}

// TestPackageRegistryCorrelationsBudgetExpiry pins the retryable 503
// through the full chain: a library that never answers, a short
// budget, the fixed message and Retry-After, zero core contact, and the
// dispatch filed from the answer written.
func TestPackageRegistryCorrelationsBudgetExpiry(t *testing.T) {
	t.Parallel()
	h := newPackageRegistryHarness(t, silentRepositoriesLibrary{}, true)
	h.srv.WithPackageRegistryRequestBudget(packageRegistryTestBudget)
	rec := serveRepositoriesGet(h.handler, packageRegistryCorrelationsTarget+packageRegistryCorrelationsCatalogQuery)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d %q, want the expiry 503", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != packageRegistryBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), packageRegistryBudgetRetryAfter)
	}
	packageRegistryAssertBody(t, "expiry", rec.Body.String(), "did not answer within the request budget")
	if got := h.tel.snapshot().dispatches["package_registry"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("local_retryable_503 = %d, want 1", got)
	}
	if h.core.hits != 0 {
		t.Errorf("core hits = %d, want 0", h.core.hits)
	}
	h.counter.AssertZero(t, "package registry correlations budget expiry")
}
