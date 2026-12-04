// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #252 deny, flag-OFF identity, zero-core, readiness,
// budget, and telemetry proof (census
// docs/decisions/package-registry-census.md, #252 section). The route
// is graph-only: it never touches Postgres, so the shared-key class is
// served locally whenever the graph is ready, with or without the
// reader pool; foreign credential classes still relay explicitly and
// credential-less callers still take the standing 401 with zero core
// contact.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// packageRegistryCountSpellings are the census-valid shared-key
// spellings of the flipped route: exact, slash twin, and both v1 forms.
var packageRegistryCountSpellings = []string{
	packageRegistryCountTarget,
	packageRegistryCountTarget + "/",
	"/api/v1/package-registry/packages/count",
	"/api/v1/package-registry/packages/count/",
}

// TestZeroCore_PackageRegistryCountClaim is the static zero-core half
// for #252: the flipped terminal's handler closure reaches no core sink.
func TestZeroCore_PackageRegistryCountClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/package-registry/packages/count", Handler: "Server.servePackageRegistryPackagesCountLocal", Credential: "shared-key"},
	})
}

// TestPackageRegistryCountDenyMatrix pins the credential classes with
// the flag ON: foreign and session relay to core explicitly, junk and
// none take the standing 401 with zero core contact, and the library is
// never entered by a non-shared-key class.
func TestPackageRegistryCountDenyMatrix(t *testing.T) {
	t.Parallel()
	for _, target := range packageRegistryCountSpellings {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			library := &packageRegistryCountingMux{Handler: packageRegistryLibraryOver(t, nil,
				newPackageRegistryFakeGraph(packageRegistrySeedPackages()))}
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

// TestPackageRegistryCountDenyTelemetry pins the authorizer and
// dispatch observations: a shared-key call files authorizer allow and a
// local_ok dispatch; a non-all-scopes caller on the local seam files
// authorizer deny and a denied dispatch, with the library untouched.
func TestPackageRegistryCountDenyTelemetry(t *testing.T) {
	t.Parallel()
	library := &packageRegistryCountingMux{Handler: packageRegistryLibraryOver(t, nil,
		newPackageRegistryFakeGraph(packageRegistrySeedPackages()))}
	h := newPackageRegistryHarness(t, library, true)
	if rec := servePackageRegistryClass(t, h.handler, packageRegistryCountTarget, "shared-key"); rec.Code != http.StatusOK {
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
	denied.srv.servePackageRegistryLocalAs(rec, authedRequest(http.MethodGet, packageRegistryCountTarget), false, false)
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
	denied.counter.AssertZero(t, "package registry count deny telemetry")
}

// TestPackageRegistryCountFlagOffIdentity pins the rollback: with the
// flag OFF every spelling forwards exactly once, the core bytes come
// back untouched, and the attached library is never entered.
func TestPackageRegistryCountFlagOffIdentity(t *testing.T) {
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
	for _, target := range append(append([]string(nil), packageRegistryCountSpellings...),
		packageRegistryCountTarget+"?ecosystem=npm&visibility=public") {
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

// TestPackageRegistryCountOnUsesNoCore pins the full runtime zero-core
// claim on the real library serve over a graph-only fake and a DEAD
// database handle: every spelling answers the handler 200 locally, the
// core counter, the stub core, and http.DefaultTransport stay at zero,
// the graph store span is the local evidence, and the library's own
// aggregate span is observed. A dead DB that never errors proves the
// route reads no Postgres. Not parallel: it swaps http.DefaultTransport.
func TestPackageRegistryCountOnUsesNoCore(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })
	spans := installPackageRegistryLibrarySpans()

	for _, target := range packageRegistryCountSpellings {
		fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
		library := packageRegistryLibraryOver(t, packageRegistryDeadDB(t), fake)
		h := newPackageRegistryHarness(t, library, true)

		recorder := &storespans.RecordingStoreSpans{}
		req := authedRequest(http.MethodGet, target)
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
		req, traceID, endScope := spans.withRequestScope(req)
		rec := httptest.NewRecorder()
		h.handler.ServeHTTP(rec, req)
		endScope()
		if strings.HasSuffix(target, "/") {
			// The library mounts the exact path only; the twin answers its
			// 404, locally. Parity pins the equality with core.
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s: = %d %q, want the library's local 404", target, rec.Code, rec.Body.String())
			}
		} else {
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: = %d %q, want the local handler 200", target, rec.Code, rec.Body.String())
			}
			packageRegistryAssertBody(t, target, rec.Body.String(), `"total_packages":8`)
			found := false
			for _, span := range recorder.Snapshot() {
				if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: no %s neo4j span in %v, want the local graph read", target, graphread.ImpactSpanName, recorder.Snapshot())
			}
			names := strings.Join(spans.spanNamesFor(traceID), ",")
			if !strings.Contains(names, "query.package_registry_aggregate") {
				t.Errorf("%s: library spans %q lack query.package_registry_aggregate", target, names)
			}
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", target, got)
		}
		if h.core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", target, h.core.hits)
		}
		h.counter.AssertZero(t, "package registry count "+target)
	}
}

// TestPackageRegistryCountReadiness pins the readiness split: the
// route is graph-only, so an unready reader pool still serves, while an
// unready graph or an absent library answers the not-configured 503
// before the library is touched, with zero core contact.
func TestPackageRegistryCountReadiness(t *testing.T) {
	t.Parallel()
	t.Run("db unready still serves", func(t *testing.T) {
		t.Parallel()
		library := &packageRegistryCountingMux{Handler: packageRegistryLibraryOver(t, nil,
			newPackageRegistryFakeGraph(packageRegistrySeedPackages()))}
		h := newPackageRegistryHarness(t, library, false)
		rec := serveRepositoriesGet(h.handler, packageRegistryCountTarget)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total_packages":8`) {
			t.Errorf("got %d %q, want the library 200 with the reader pool unready", rec.Code, rec.Body.String())
		}
		if library.calls.Load() != 1 || h.core.hits != 0 {
			t.Errorf("library calls %d core hits %d, want 1/0", library.calls.Load(), h.core.hits)
		}
	})
	t.Run("graph unready", func(t *testing.T) {
		t.Parallel()
		library := &packageRegistryCountingMux{Handler: packageRegistryLibraryOver(t, nil,
			newPackageRegistryFakeGraph(packageRegistrySeedPackages()))}
		h := newPackageRegistryHarness(t, library, true)
		h.srv.WithPackageRegistryGraphReady(false)
		for _, target := range packageRegistryCountSpellings {
			rec := serveRepositoriesGet(h.handler, target)
			packageRegistryNotConfigured(t, rec)
		}
		if library.calls.Load() != 0 || h.core.hits != 0 {
			t.Errorf("library calls %d core hits %d, want 0/0", library.calls.Load(), h.core.hits)
		}
		if got := h.tel.snapshot().dispatches["package_registry"][viaNative][outcomeLocal503]; got != uint64(len(packageRegistryCountSpellings)) {
			t.Errorf("local_503 = %d, want %d", got, len(packageRegistryCountSpellings))
		}
		h.counter.AssertZero(t, "package registry count graph unready")
	})
	t.Run("library absent", func(t *testing.T) {
		t.Parallel()
		h := newPackageRegistryHarness(t, nil, true)
		h.srv.WithPackageRegistryLibrary(nil)
		rec := serveRepositoriesGet(h.handler, packageRegistryCountTarget)
		packageRegistryNotConfigured(t, rec)
		if h.core.hits != 0 {
			t.Errorf("core hits = %d, want 0", h.core.hits)
		}
	})
}

// TestPackageRegistryCountBudgetExpiry pins the retryable 503 through
// the full chain: a library that never answers, a short budget, the
// fixed message and Retry-After, zero core contact, and the dispatch
// filed from the answer written.
func TestPackageRegistryCountBudgetExpiry(t *testing.T) {
	t.Parallel()
	h := newPackageRegistryHarness(t, silentRepositoriesLibrary{}, true)
	h.srv.WithPackageRegistryRequestBudget(packageRegistryTestBudget)
	rec := serveRepositoriesGet(h.handler, packageRegistryCountTarget)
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
	h.counter.AssertZero(t, "package registry count budget expiry")
}
