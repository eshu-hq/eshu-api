// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #253 deny, flag-OFF identity, zero-core, readiness,
// budget, and telemetry proof (census
// docs/decisions/package-registry-census.md, #253 section). Like
// count, the route is graph-only: it never touches Postgres, so the
// shared-key class is served locally whenever the graph is ready, with
// or without the reader pool; foreign credential classes still relay
// explicitly and credential-less callers still take the standing 401
// with zero core contact.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// packageRegistryInventorySpellings are the census-valid shared-key
// spellings of the flipped route: exact, slash twin, and both v1 forms.
var packageRegistryInventorySpellings = []string{
	packageRegistryInventoryTarget,
	packageRegistryInventoryTarget + "/",
	"/api/v1/package-registry/packages/inventory",
	"/api/v1/package-registry/packages/inventory/",
}

// TestZeroCore_PackageRegistryInventoryClaim is the static zero-core
// half for #253: the flipped terminal's handler closure reaches no core
// sink.
func TestZeroCore_PackageRegistryInventoryClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/package-registry/packages/inventory", Handler: "Server.servePackageRegistryPackagesInventoryLocal", Credential: "shared-key"},
	})
}

// TestPackageRegistryInventoryDenyMatrix pins the credential classes
// with the flag ON: foreign and session relay to core explicitly, junk
// and none take the standing 401 with zero core contact, and the
// library is never entered by a non-shared-key class.
func TestPackageRegistryInventoryDenyMatrix(t *testing.T) {
	t.Parallel()
	for _, target := range packageRegistryInventorySpellings {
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

// TestPackageRegistryInventoryDenyTelemetry pins the authorizer and
// dispatch observations: a shared-key call files authorizer allow and a
// local_ok dispatch; a non-all-scopes caller on the local seam files
// authorizer deny and a denied dispatch, with the library untouched.
func TestPackageRegistryInventoryDenyTelemetry(t *testing.T) {
	t.Parallel()
	library := &packageRegistryCountingMux{Handler: packageRegistryLibraryOver(t, nil,
		newPackageRegistryFakeGraph(packageRegistrySeedPackages()))}
	h := newPackageRegistryHarness(t, library, true)
	if rec := servePackageRegistryClass(t, h.handler, packageRegistryInventoryTarget, "shared-key"); rec.Code != http.StatusOK {
		t.Fatalf("shared-key = %d %q, want the library 200", rec.Code, rec.Body.String())
	}
	snap := h.tel.snapshot()
	if got := snap.authorizer["package_registry"]["allow"]; got != 1 {
		t.Errorf("authorizer allow = %d, want 1", got)
	}
	if got := snap.dispatches["package_registry"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("dispatch local_ok = %d, want 1", got)
	}
	// A library 4xx is a written answer the lane relays verbatim; only
	// 503 is split out, so it files local_ok like every library answer.
	if rec := servePackageRegistryClass(t, h.handler, packageRegistryInventoryTarget+"?limit=0", "shared-key"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad limit = %d %q, want the handler 400", rec.Code, rec.Body.String())
	}
	if got := h.tel.snapshot().dispatches["package_registry"][viaNative][outcomeLocalOK]; got != 2 {
		t.Errorf("dispatch local_ok after a 400 = %d, want 2: a library answer files from the written status", got)
	}

	denied := newPackageRegistryHarness(t, library, true)
	before := library.calls.Load()
	rec := httptest.NewRecorder()
	denied.srv.servePackageRegistryLocalAs(rec, authedRequest(http.MethodGet, packageRegistryInventoryTarget), false, false)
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
	denied.counter.AssertZero(t, "package registry inventory deny telemetry")
}

// TestPackageRegistryInventoryFlagOffIdentity pins the rollback: with
// the flag OFF every spelling forwards exactly once, the core bytes
// come back untouched, and the attached library is never entered.
func TestPackageRegistryInventoryFlagOffIdentity(t *testing.T) {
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
	for _, target := range append(append([]string(nil), packageRegistryInventorySpellings...),
		packageRegistryInventoryTarget+"?group_by=registry&limit=2&offset=1") {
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

// TestPackageRegistryInventoryOnUsesNoCore pins the full runtime
// zero-core claim on the real library serve over a graph-only fake and
// a DEAD database handle: every spelling answers the handler 200
// locally (the slash twins the library's own 404), the core counter,
// the stub core, and http.DefaultTransport stay at zero, the graph
// store span is the local evidence, and the library's own aggregate
// span is observed for the inventory route. A dead DB that never
// errors proves the route reads no Postgres. Not parallel: it swaps
// http.DefaultTransport.
func TestPackageRegistryInventoryOnUsesNoCore(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })
	spans := installPackageRegistryLibrarySpans()

	for _, target := range packageRegistryInventorySpellings {
		fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
		library := packageRegistryLibraryOver(t, packageRegistryDeadDB(t), fake)
		h := newPackageRegistryHarness(t, library, true)

		recorder := &storespans.RecordingStoreSpans{}
		req := authedRequest(http.MethodGet, target+optionalQuery(target, "?group_by=registry"))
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
			found := false
			for _, span := range recorder.Snapshot() {
				if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: no %s neo4j span in %v, want the local graph read", target, graphread.ImpactSpanName, recorder.Snapshot())
			}
			if !packageRegistryInventorySpanSeen(spans, traceID) {
				t.Errorf("%s: library spans %q lack query.package_registry_aggregate for the inventory route",
					target, strings.Join(spans.spanNamesFor(traceID), ","))
			}
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", target, got)
		}
		if h.core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", target, h.core.hits)
		}
		h.counter.AssertZero(t, "package registry inventory "+target)
	}
}

// optionalQuery returns query for a target that is the exact
// (non-slash) spelling, so the served page is a grouped one rather
// than the default; the slash twins stay bare.
func optionalQuery(target, query string) string {
	if strings.HasSuffix(target, "/") {
		return ""
	}
	return query
}

// packageRegistryInventorySpanSeen reports whether the library
// recorded its aggregate handler span for the inventory route under
// traceID (the count route shares the span name, so the http.route
// attribute is what tells them apart).
func packageRegistryInventorySpanSeen(spans *packageRegistryLibrarySpans, traceID string) bool {
	for _, span := range spans.recorder.Ended() {
		if span.SpanContext().TraceID().String() != traceID || span.Name() != "query.package_registry_aggregate" {
			continue
		}
		for _, attr := range span.Attributes() {
			if string(attr.Key) == "http.route" && attr.Value.AsString() == "GET "+packageRegistryInventoryTarget {
				return true
			}
		}
	}
	return false
}

// TestPackageRegistryInventoryReadiness pins the readiness split: the
// route is graph-only, so an unready reader pool still serves, while an
// unready graph or an absent library answers the not-configured 503
// before the library is touched, with zero core contact.
func TestPackageRegistryInventoryReadiness(t *testing.T) {
	t.Parallel()
	t.Run("db unready still serves", func(t *testing.T) {
		t.Parallel()
		library := &packageRegistryCountingMux{Handler: packageRegistryLibraryOver(t, nil,
			newPackageRegistryFakeGraph(packageRegistrySeedPackages()))}
		h := newPackageRegistryHarness(t, library, false)
		rec := serveRepositoriesGet(h.handler, packageRegistryInventoryTarget)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"dimension":"ecosystem","value":"npm","count":3`) {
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
		for _, target := range packageRegistryInventorySpellings {
			rec := serveRepositoriesGet(h.handler, target)
			packageRegistryNotConfigured(t, rec)
		}
		if library.calls.Load() != 0 || h.core.hits != 0 {
			t.Errorf("library calls %d core hits %d, want 0/0", library.calls.Load(), h.core.hits)
		}
		if got := h.tel.snapshot().dispatches["package_registry"][viaNative][outcomeLocal503]; got != uint64(len(packageRegistryInventorySpellings)) {
			t.Errorf("local_503 = %d, want %d", got, len(packageRegistryInventorySpellings))
		}
		h.counter.AssertZero(t, "package registry inventory graph unready")
	})
	t.Run("library absent", func(t *testing.T) {
		t.Parallel()
		h := newPackageRegistryHarness(t, nil, true)
		h.srv.WithPackageRegistryLibrary(nil)
		rec := serveRepositoriesGet(h.handler, packageRegistryInventoryTarget)
		packageRegistryNotConfigured(t, rec)
		if h.core.hits != 0 {
			t.Errorf("core hits = %d, want 0", h.core.hits)
		}
	})
}

// TestPackageRegistryInventoryBudgetExpiry pins the retryable 503
// through the full chain: a library that never answers, a short
// budget, the fixed message and Retry-After, zero core contact, and the
// dispatch filed from the answer written.
func TestPackageRegistryInventoryBudgetExpiry(t *testing.T) {
	t.Parallel()
	h := newPackageRegistryHarness(t, silentRepositoriesLibrary{}, true)
	h.srv.WithPackageRegistryRequestBudget(packageRegistryTestBudget)
	rec := serveRepositoriesGet(h.handler, packageRegistryInventoryTarget)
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
	h.counter.AssertZero(t, "package registry inventory budget expiry")
}

// TestPackageRegistryInventoryGraphFailureFilesFromWrittenAnswer pins
// that the dispatch outcome follows the answer the library actually
// wrote: the handler's fixed 500 and a graph deadline's 504 file
// local_error, while the graph-unavailable verdict's retryable 503
// (Retry-After set) files local_retryable_503, and none touches core.
func TestPackageRegistryInventoryGraphFailureFilesFromWrittenAnswer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		err     error
		status  int
		outcome string
	}{
		{"read failure", errors.New("inventory-forced-failure"), http.StatusInternalServerError, outcomeLocalError},
		{"graph deadline", context.DeadlineExceeded, http.StatusGatewayTimeout, outcomeLocalError},
		{"graph unavailable", apilibadmin.ErrGraphUnavailable, http.StatusServiceUnavailable, outcomeLocalRetryable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
			fake.fail = map[string]error{"bucket_count": tc.err}
			h := newPackageRegistryHarness(t, packageRegistryLibraryOver(t, nil, fake), true)
			rec := serveRepositoriesGet(h.handler, packageRegistryInventoryTarget)
			if rec.Code != tc.status {
				t.Fatalf("got %d %q, want %d", rec.Code, rec.Body.String(), tc.status)
			}
			if got := h.tel.snapshot().dispatches["package_registry"][viaNative][tc.outcome]; got != 1 {
				t.Errorf("dispatches %v, want one %s", h.tel.snapshot().dispatches["package_registry"][viaNative], tc.outcome)
			}
			if h.core.hits != 0 {
				t.Errorf("core hits = %d, want 0", h.core.hits)
			}
			h.counter.AssertZero(t, "package registry inventory graph failure "+tc.name)
		})
	}
}
