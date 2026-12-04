// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #251 deny, flag-OFF identity, zero-core, readiness,
// budget, and telemetry proof (census
// docs/decisions/package-registry-census.md, #251 section). The route
// is graph + PG (needsDB=true): the shared-key class is served locally
// only when BOTH the graph source and the reader pool are ready,
// because a library without the pool would answer an empty page with a
// 200 readiness_unavailable body where core answers its own verdict.
// Foreign credential classes still relay explicitly and
// credential-less callers still take the standing 401 with zero core
// contact.

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// packageRegistryPackagesQuery is a valid non-empty page query.
const packageRegistryPackagesQuery = "?ecosystem=npm&limit=10"

// packageRegistryPackagesEmptyQuery is a valid empty page query: the
// route runs the readiness probe.
const packageRegistryPackagesEmptyQuery = "?ecosystem=cargo&limit=10"

// packageRegistryPackagesSpellings are the census-valid shared-key
// spellings of the flipped route: exact, slash twin, and both v1 forms.
var packageRegistryPackagesSpellings = []string{
	packageRegistryPackagesTarget,
	packageRegistryPackagesTarget + "/",
	"/api/v1/package-registry/packages",
	"/api/v1/package-registry/packages/",
}

// packageRegistryPackagesSeededLibrary is the pinned library over the
// seeded graph and a world whose collector is configured.
func packageRegistryPackagesSeededLibrary(t *testing.T) http.Handler {
	t.Helper()
	library, _ := packageRegistryPackagesLibrary(t,
		newPackageRegistryPGWorld(packageRegistryCollectorKind),
		newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions))
	return library
}

// TestZeroCore_PackageRegistryPackagesClaim is the static zero-core
// half for #251: the flipped terminal's handler closure reaches no
// core sink.
func TestZeroCore_PackageRegistryPackagesClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/package-registry/packages", Handler: "Server.servePackageRegistryPackagesLocal", Credential: "shared-key"},
	})
}

// TestPackageRegistryPackagesDenyMatrix pins the credential classes
// with the flag ON: foreign and session relay to core explicitly, junk
// and none take the standing 401 with zero core contact, and the
// library is never entered by a non-shared-key class.
func TestPackageRegistryPackagesDenyMatrix(t *testing.T) {
	t.Parallel()
	for _, spelling := range packageRegistryPackagesSpellings {
		target := spelling + packageRegistryPackagesQuery
		t.Run(spelling, func(t *testing.T) {
			t.Parallel()
			library := &packageRegistryCountingMux{Handler: packageRegistryPackagesSeededLibrary(t)}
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

// TestPackageRegistryPackagesDenyTelemetry pins the authorizer and
// dispatch observations: a shared-key call files authorizer allow and a
// local_ok dispatch; a non-all-scopes caller on the local seam files
// authorizer deny and a denied dispatch, with the library untouched.
func TestPackageRegistryPackagesDenyTelemetry(t *testing.T) {
	t.Parallel()
	library := &packageRegistryCountingMux{Handler: packageRegistryPackagesSeededLibrary(t)}
	h := newPackageRegistryHarness(t, library, true)
	if rec := servePackageRegistryClass(t, h.handler, packageRegistryPackagesTarget+packageRegistryPackagesQuery, "shared-key"); rec.Code != http.StatusOK {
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
	denied.srv.servePackageRegistryLocalAs(rec, authedRequest(http.MethodGet, packageRegistryPackagesTarget+packageRegistryPackagesQuery), false, true)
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
	denied.counter.AssertZero(t, "package registry packages deny telemetry")
}

// TestPackageRegistryPackagesFlagOffIdentity pins the rollback: with
// the flag OFF every spelling forwards exactly once, the core bytes
// come back untouched, and the attached library is never entered.
func TestPackageRegistryPackagesFlagOffIdentity(t *testing.T) {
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
	for _, spelling := range packageRegistryPackagesSpellings {
		targets = append(targets, spelling+packageRegistryPackagesQuery)
	}
	targets = append(targets, packageRegistryPackagesTarget+packageRegistryPackagesEmptyQuery)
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

// TestPackageRegistryPackagesOnUsesNoCore pins the full runtime
// zero-core claim on the real library serve over the scripted graph
// and Postgres world: every spelling answers locally (the exact and v1
// spellings the handler 200, the slash twins the library's own 404),
// the core counter, the stub core, and http.DefaultTransport stay at
// zero, the graph store span is the local evidence, and the library's
// own packages span is observed. An EMPTY-page serve additionally
// proves the readiness probe read the Postgres world, not core. Not
// parallel: it swaps http.DefaultTransport.
func TestPackageRegistryPackagesOnUsesNoCore(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })
	spans := installPackageRegistryLibrarySpans()

	for _, spelling := range packageRegistryPackagesSpellings {
		for _, query := range []string{packageRegistryPackagesQuery, packageRegistryPackagesEmptyQuery} {
			target := spelling + query
			world := newPackageRegistryPGWorld(packageRegistryCollectorKind)
			library, _ := packageRegistryPackagesLibrary(t, world,
				newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions))
			h := newPackageRegistryHarness(t, library, true)

			recorder := &storespans.RecordingStoreSpans{}
			req := authedRequest(http.MethodGet, target)
			req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
			req, traceID, endScope := spans.withRequestScope(req)
			rec := httptest.NewRecorder()
			h.handler.ServeHTTP(rec, req)
			endScope()
			if strings.HasSuffix(spelling, "/") {
				// The library mounts the exact path only; the twin answers
				// its 404, locally. Parity pins the equality with core.
				if rec.Code != http.StatusNotFound {
					t.Errorf("%s: = %d %q, want the library's local 404", target, rec.Code, rec.Body.String())
				}
			} else {
				if rec.Code != http.StatusOK {
					t.Fatalf("%s: = %d %q, want the local handler 200", target, rec.Code, rec.Body.String())
				}
				assertPackageRegistryPackagesLocalEvidence(t, target, query, rec, recorder, spans.spanNamesFor(traceID), world)
			}
			if got := tripwire.calls.Load(); got != 0 {
				t.Fatalf("%s: http.DefaultClient calls = %d, want 0", target, got)
			}
			if h.core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", target, h.core.hits)
			}
			h.counter.AssertZero(t, "package registry packages "+target)
		}
	}
}

// assertPackageRegistryPackagesLocalEvidence checks the local-serve
// evidence of one 200: the neo4j store span, the library span, and
// the readiness probe running exactly when the page was empty.
func assertPackageRegistryPackagesLocalEvidence(t *testing.T, target, query string, rec *httptest.ResponseRecorder, recorder *storespans.RecordingStoreSpans, libSpans []string, world *packageRegistryPGWorld) {
	t.Helper()
	found := false
	for _, span := range recorder.Snapshot() {
		if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
			found = true
		}
	}
	if !found {
		t.Errorf("%s: no %s neo4j span in %v, want the local graph read", target, graphread.ImpactSpanName, recorder.Snapshot())
	}
	if names := strings.Join(libSpans, ","); !strings.Contains(names, "query.package_registry_packages") {
		t.Errorf("%s: library spans %q lack query.package_registry_packages", target, names)
	}
	probes := world.collectorProbes()
	if query == packageRegistryPackagesEmptyQuery {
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

// TestPackageRegistryPackagesReadiness pins the readiness split: the
// route is graph + PG, so an unready reader pool, an unready graph, or
// an absent library each answer the not-configured 503 before the
// library is touched, with zero core contact. The unready-pool leg
// runs an EMPTY page over a library built with no pool (the exact
// shape that would otherwise ship a 200 readiness_unavailable): it
// must 503 locally and never reach the library.
func TestPackageRegistryPackagesReadiness(t *testing.T) {
	t.Parallel()
	t.Run("both ready serves", func(t *testing.T) {
		t.Parallel()
		library := &packageRegistryCountingMux{Handler: packageRegistryPackagesSeededLibrary(t)}
		h := newPackageRegistryHarness(t, library, true)
		rec := serveRepositoriesGet(h.handler, packageRegistryPackagesTarget+packageRegistryPackagesQuery)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"pkg:npm/left-pad"`) {
			t.Errorf("got %d %q, want the library 200", rec.Code, rec.Body.String())
		}
		if library.calls.Load() != 1 || h.core.hits != 0 {
			t.Errorf("library calls %d core hits %d, want 1/0", library.calls.Load(), h.core.hits)
		}
	})
	t.Run("db unready", func(t *testing.T) {
		t.Parallel()
		var noPool *sql.DB
		library := &packageRegistryCountingMux{Handler: packageRegistryLibraryOver(t, noPool,
			newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions))}
		// Pin the premise: the unguarded library answers an empty page
		// with the silent readiness_unavailable 200 the gate prevents.
		leak := servePackageRegistryIdentical(library.Handler, packageRegistryPackagesTarget+packageRegistryPackagesEmptyQuery, "")
		if leak.Code != http.StatusOK || !strings.Contains(leak.Body.String(), `"readiness_state":"readiness_unavailable"`) {
			t.Fatalf("poolless library = %d %q, want the readiness_unavailable 200 the dbReady gate exists to keep off the wire", leak.Code, leak.Body.String())
		}
		h := newPackageRegistryHarness(t, library, false)
		for _, spelling := range packageRegistryPackagesSpellings {
			for _, query := range []string{packageRegistryPackagesQuery, packageRegistryPackagesEmptyQuery} {
				packageRegistryNotConfigured(t, serveRepositoriesGet(h.handler, spelling+query))
			}
		}
		if library.calls.Load() != 0 || h.core.hits != 0 {
			t.Errorf("library calls %d core hits %d, want 0/0", library.calls.Load(), h.core.hits)
		}
		want := uint64(2 * len(packageRegistryPackagesSpellings))
		if got := h.tel.snapshot().dispatches["package_registry"][viaNative][outcomeLocal503]; got != want {
			t.Errorf("local_503 = %d, want %d", got, want)
		}
		h.counter.AssertZero(t, "package registry packages db unready")
	})
	t.Run("graph unready", func(t *testing.T) {
		t.Parallel()
		library := &packageRegistryCountingMux{Handler: packageRegistryPackagesSeededLibrary(t)}
		h := newPackageRegistryHarness(t, library, true)
		h.srv.WithPackageRegistryGraphReady(false)
		for _, spelling := range packageRegistryPackagesSpellings {
			packageRegistryNotConfigured(t, serveRepositoriesGet(h.handler, spelling+packageRegistryPackagesQuery))
		}
		if library.calls.Load() != 0 || h.core.hits != 0 {
			t.Errorf("library calls %d core hits %d, want 0/0", library.calls.Load(), h.core.hits)
		}
		if got := h.tel.snapshot().dispatches["package_registry"][viaNative][outcomeLocal503]; got != uint64(len(packageRegistryPackagesSpellings)) {
			t.Errorf("local_503 = %d, want %d", got, len(packageRegistryPackagesSpellings))
		}
		h.counter.AssertZero(t, "package registry packages graph unready")
	})
	t.Run("library absent", func(t *testing.T) {
		t.Parallel()
		h := newPackageRegistryHarness(t, nil, true)
		h.srv.WithPackageRegistryLibrary(nil)
		packageRegistryNotConfigured(t, serveRepositoriesGet(h.handler, packageRegistryPackagesTarget+packageRegistryPackagesQuery))
		if h.core.hits != 0 {
			t.Errorf("core hits = %d, want 0", h.core.hits)
		}
	})
}

// TestPackageRegistryPackagesBudgetExpiry pins the retryable 503
// through the full chain: a library that never answers, a short
// budget, the fixed message and Retry-After, zero core contact, and
// the dispatch filed from the answer written.
func TestPackageRegistryPackagesBudgetExpiry(t *testing.T) {
	t.Parallel()
	h := newPackageRegistryHarness(t, silentRepositoriesLibrary{}, true)
	h.srv.WithPackageRegistryRequestBudget(packageRegistryTestBudget)
	rec := serveRepositoriesGet(h.handler, packageRegistryPackagesTarget+packageRegistryPackagesQuery)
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
	h.counter.AssertZero(t, "package registry packages budget expiry")
}
