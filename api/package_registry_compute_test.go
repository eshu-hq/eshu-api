// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry vehicle matrix (epic #69, issues #248-#254): the
// flag, the family-scoped terminal picker, and the local lane's
// testable core (unconfigured origin, family deny, graph/db
// readiness gates, budget expiry, dispatch outcome). The vehicle
// flips nothing; every row not listed in packageRegistryFlippedPaths
// (api/package_registry_flipset_test.go) keeps the core forward with
// the flag ON and the library ready. Each leaf adds one case per path,
// its flip-set entry, and its own parity proof.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// packageRegistryTestBudget is the short budget the expiry test runs
// with, mirroring repositoriesTestBudget.
const packageRegistryTestBudget = 40 * time.Millisecond

// packageRegistryTargets is the seven wave rows' exact spellings.
var packageRegistryTargets = []string{
	"/api/v0/package-registry/correlations",
	"/api/v0/package-registry/dependencies",
	"/api/v0/package-registry/dependency-chains",
	"/api/v0/package-registry/packages",
	"/api/v0/package-registry/packages/count",
	"/api/v0/package-registry/packages/inventory",
	"/api/v0/package-registry/versions",
}

// checkPackageRegistryStillForwards pins that every package-registry
// wave row, on its exact spelling and trailing-slash twin, forwards
// to core exactly once and never reaches the attached library, so
// the flag-ON and flag-OFF handlers answer identically. With
// skipFlipped, rows in packageRegistryFlippedPaths are skipped (their
// shared-key class answers locally behind the flag, pinned per leaf);
// every other row is still held to the forward, so a leaf cannot
// weaken the matrix for a row it did not flip. It returns how many
// rows it held to the forward and how many it skipped, so a caller
// can assert the split and never pass on an empty set.
func checkPackageRegistryStillForwards(t *testing.T, handler http.Handler, core *stubCore, library *countingLibrary, skipFlipped bool) (forwarded, skipped int) {
	t.Helper()
	base := library.callCount()
	rows := 0
	for _, entry := range d4Wave {
		if entry.Family != "package_registry" {
			continue
		}
		rows++
		if skipFlipped && packageRegistryFlippedPaths[entry.Path] {
			skipped++
			continue
		}
		forwarded++
		targets := []string{entry.Path}
		if !d4SlashSkip[entry.Method+" "+entry.Path] {
			targets = append(targets, entry.Path+"/")
		}
		for _, target := range targets {
			before := core.hits
			rec := serveRepositoriesGet(handler, target)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("%s: %d %s, want the forwarded core answer", target, rec.Code, rec.Body.String())
			}
			if core.hits != before+1 {
				t.Errorf("%s: core hits %d -> %d, want one forward", target, before, core.hits)
			}
		}
	}
	if rows != len(packageRegistryTargets) {
		t.Fatalf("package_registry wave rows = %d, want %d", rows, len(packageRegistryTargets))
	}
	if got := library.callCount() - base; got != 0 {
		t.Errorf("library calls = %d new, want 0: no unflipped route reaches the library", got)
	}
	return forwarded, skipped
}

func packageRegistryForwardHarness(t *testing.T, compute bool) (http.Handler, *stubCore, *countingLibrary) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithPackageRegistryCompute(compute).WithPackageRegistryLibrary(library).
		WithPackageRegistryGraphReady(true).WithPackageRegistryDBReady(true)
	return srv.Handler(DefaultV0Sunset), core, library
}

// TestPackageRegistryComputeFlagParses pins the flag forms and name.
func TestPackageRegistryComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if PackageRegistryComputeEnvVar != "ESHU_API_PACKAGE_REGISTRY_COMPUTE" {
		t.Fatalf("flag name = %q", PackageRegistryComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := PackageRegistryComputeEnabled(func(key string) string {
			if key == PackageRegistryComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	if PackageRegistryComputeEnabled(nil) {
		t.Error("nil getenv with the flag unset must stay off")
	}
	if PackageRegistryRequestBudget != 30*time.Second {
		t.Errorf("budget = %v, want the relay-bound 30s", PackageRegistryRequestBudget)
	}
}

// TestPackageRegistryVehicleFlagOffIsByteIdentical pins the rollback
// inverse: flag OFF serves all seven rows, flipped ones included,
// through the core forward.
func TestPackageRegistryVehicleFlagOffIsByteIdentical(t *testing.T) {
	t.Parallel()
	handler, core, library := packageRegistryForwardHarness(t, false)
	forwarded, skipped := checkPackageRegistryStillForwards(t, handler, core, library, false)
	if forwarded != len(packageRegistryTargets) || skipped != 0 {
		t.Errorf("flag OFF held %d rows to the forward and skipped %d, want all %d held and none skipped", forwarded, skipped, len(packageRegistryTargets))
	}
}

// TestPackageRegistryVehicleFlagOnForwardsUnflippedRows pins the seam
// state: flag ON, library attached, both stores ready, and every row
// no leaf has flipped still forwards to core with zero library
// contact. Flipped rows are skipped here and pinned by their own
// leaf suite. With the last leaf (#250) all seven rows are flipped,
// so this matrix has no unflipped row left to hold: the last leaf
// removed the interim "an unflipped row still forwards while both
// flags are on" case. The test therefore also asserts the skip set
// is exactly the whole wave table, so it cannot pass vacuously on an
// empty set if a row is ever added to the wave without a flip.
// TestPackageRegistryFlagOnLeavesOtherFamiliesForwarding keeps the
// forward case alive for the family picker's default arm.
func TestPackageRegistryVehicleFlagOnForwardsUnflippedRows(t *testing.T) {
	t.Parallel()
	handler, core, library := packageRegistryForwardHarness(t, true)
	forwarded, skipped := checkPackageRegistryStillForwards(t, handler, core, library, true)
	if skipped != len(packageRegistryTargets) {
		t.Errorf("skipped %d rows, want all %d package_registry wave rows flipped", skipped, len(packageRegistryTargets))
	}
	if want := len(packageRegistryTargets) - len(packageRegistryFlippedPaths); forwarded != want {
		t.Errorf("held %d rows to the forward, want %d unflipped rows", forwarded, want)
	}
}

// TestPackageRegistryFlagOnLeavesOtherFamiliesForwarding pins the
// family picker's default arm: with the package-registry flag ON and
// both stores ready, a D4 row of another family (documentation,
// cicd) is untouched by the package-registry lane. It still reaches
// serveD4Terminated, the core forward, exactly once per spelling and
// never reaches the package-registry library.
func TestPackageRegistryFlagOnLeavesOtherFamiliesForwarding(t *testing.T) {
	t.Parallel()
	handler, core, library := packageRegistryForwardHarness(t, true)
	targets := []string{
		"/api/v0/documentation/facts",
		"/api/v0/ci-cd/run-correlations",
	}
	for _, path := range targets {
		var family string
		for _, entry := range d4Wave {
			if entry.Path == path {
				family = entry.Family
			}
		}
		if family == "" || family == "package_registry" || family == "repositories" {
			t.Fatalf("%s: wave family %q, want a family other than package_registry or repositories", path, family)
		}
		for _, target := range []string{path, path + "/"} {
			before := core.hits
			rec := serveRepositoriesGet(handler, target)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("%s: %d %s, want the forwarded core answer", target, rec.Code, rec.Body.String())
			}
			if core.hits != before+1 {
				t.Errorf("%s: core hits %d -> %d, want one forward", target, before, core.hits)
			}
		}
	}
	if got := library.callCount(); got != 0 {
		t.Errorf("package-registry library calls = %d, want 0 for other families", got)
	}
}

// TestPackageRegistryTerminalSeamKeepsRepositories pins the repointed
// family picker: with both flags ON, a repositories flipped route
// answers the repositories library and a package-registry flipped
// route answers the package-registry library, neither one crossing
// into the other's library or into core. dependency-chains (#250) is
// the package-registry row: every row of the family is flipped once
// all seven leaves land, so no still-forwarding row remains to use.
func TestPackageRegistryTerminalSeamKeepsRepositories(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()
	repos := &countingLibrary{body: `{"repos":true}`}
	pkgs := &countingLibrary{body: `{"pkgs":true}`}
	handler := NewServer(upstream.URL, skeletonTestKey).
		WithRepositoriesCompute(true).WithRepositoriesLibrary(repos).
		WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true).
		WithPackageRegistryCompute(true).WithPackageRegistryLibrary(pkgs).
		WithPackageRegistryGraphReady(true).WithPackageRegistryDBReady(true).
		Handler(DefaultV0Sunset)

	rec := serveRepositoriesGet(handler, "/api/v0/repositories")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"repos":true}` {
		t.Errorf("repositories list: %d %s, want the repositories library answer", rec.Code, rec.Body.String())
	}
	rec = serveRepositoriesGet(handler, "/api/v0/package-registry/dependency-chains")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"pkgs":true}` {
		t.Errorf("package-registry dependency-chains: %d %s, want the package-registry library answer", rec.Code, rec.Body.String())
	}
	if repos.callCount() != 1 || pkgs.callCount() != 1 || core.hits != 0 {
		t.Errorf("repos=%d pkgs=%d core=%d, want 1/1/0", repos.callCount(), pkgs.callCount(), core.hits)
	}
}

// packageRegistryLocalServer builds a flag-ON server over library with
// the given readiness and a telemetry sink.
func packageRegistryLocalServer(coreURL string, library http.Handler, graphReady, dbReady bool) (*Server, *Telemetry) {
	tel := NewTelemetry(nil)
	srv := NewServer(coreURL, skeletonTestKey).WithTelemetry(tel).WithPackageRegistryCompute(true).
		WithPackageRegistryGraphReady(graphReady).WithPackageRegistryDBReady(dbReady)
	if library != nil {
		srv.WithPackageRegistryLibrary(library)
	}
	return srv, tel
}

func packageRegistryNotConfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "package registry compute is not configured") {
		t.Errorf("got %d %s, want the not-configured 503", rec.Code, rec.Body.String())
	}
}

// TestPackageRegistryLocalAsMatrix pins the local lane's order:
// origin, authorizer, readiness gates, library under budget, with the
// dispatch outcome filed from the answer actually written.
func TestPackageRegistryLocalAsMatrix(t *testing.T) {
	t.Parallel()
	newReq := func() *http.Request {
		return authedRequest(http.MethodGet, "/api/v0/package-registry/packages")
	}
	outcomes := func(tel *Telemetry) map[string]uint64 {
		return tel.snapshot().dispatches["package_registry"][viaNative]
	}

	t.Run("unconfigured origin", func(t *testing.T) {
		t.Parallel()
		srv, tel := packageRegistryLocalServer("", &countingLibrary{body: `{}`}, true, true)
		rec := httptest.NewRecorder()
		srv.servePackageRegistryLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") {
			t.Errorf("got %d %s, want the unconfigured-origin 503", rec.Code, rec.Body.String())
		}
		if got := outcomes(tel)[outcomeLocal503]; got != 1 {
			t.Errorf("local_503 = %d, want 1", got)
		}
	})

	t.Run("non shared-key path is denied before the library", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{}`}
		srv, tel := packageRegistryLocalServer("http://core.invalid", library, true, true)
		rec := httptest.NewRecorder()
		srv.servePackageRegistryLocalAs(rec, newReq(), false, false)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), d4FamilyDenyMessage) {
			t.Errorf("got %d %s, want the documented family 403", rec.Code, rec.Body.String())
		}
		if library.callCount() != 0 {
			t.Errorf("library calls = %d, want 0 on a deny", library.callCount())
		}
		if got := outcomes(tel)[outcomeDenied]; got != 1 {
			t.Errorf("denied = %d, want 1", got)
		}
	})

	t.Run("nil library is the not-configured 503", func(t *testing.T) {
		t.Parallel()
		srv, _ := packageRegistryLocalServer("http://core.invalid", nil, true, true)
		rec := httptest.NewRecorder()
		srv.servePackageRegistryLocalAs(rec, newReq(), true, false)
		packageRegistryNotConfigured(t, rec)
	})

	t.Run("graph unready stops before the library", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{}`}
		srv, tel := packageRegistryLocalServer("http://core.invalid", library, false, true)
		rec := httptest.NewRecorder()
		srv.servePackageRegistryLocalAs(rec, newReq(), true, false)
		packageRegistryNotConfigured(t, rec)
		if library.callCount() != 0 {
			t.Errorf("library calls = %d, want 0 while the graph is unready", library.callCount())
		}
		if got := outcomes(tel)[outcomeLocal503]; got != 1 {
			t.Errorf("local_503 = %d, want 1", got)
		}
	})

	t.Run("needsDB with db unready stops before the library", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{}`}
		srv, _ := packageRegistryLocalServer("http://core.invalid", library, true, false)
		rec := httptest.NewRecorder()
		srv.servePackageRegistryLocalAs(rec, newReq(), true, true)
		packageRegistryNotConfigured(t, rec)
		if library.callCount() != 0 {
			t.Errorf("library calls = %d, want 0 while the db is unready", library.callCount())
		}
	})

	t.Run("graph-only route reaches the library with db unready", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv, tel := packageRegistryLocalServer("http://core.invalid", library, true, false)
		rec := httptest.NewRecorder()
		srv.servePackageRegistryLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
			t.Errorf("got %d %s, want the library answer", rec.Code, rec.Body.String())
		}
		if got := outcomes(tel)[outcomeLocalOK]; got != 1 {
			t.Errorf("local_ok = %d, want 1", got)
		}
	})

	t.Run("needsDB serves with graph and db ready", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv, _ := packageRegistryLocalServer("http://core.invalid", library, true, true)
		rec := httptest.NewRecorder()
		srv.servePackageRegistryLocalAs(rec, newReq(), true, true)
		if rec.Code != http.StatusOK || library.callCount() != 1 {
			t.Errorf("got %d (library calls %d), want the library answer once", rec.Code, library.callCount())
		}
	})

	t.Run("budget expiry is the retryable 503", func(t *testing.T) {
		t.Parallel()
		srv, tel := packageRegistryLocalServer("http://core.invalid", silentRepositoriesLibrary{}, true, true)
		srv.WithPackageRegistryRequestBudget(packageRegistryTestBudget)
		rec := httptest.NewRecorder()
		srv.servePackageRegistryLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d %s, want the expiry 503", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != packageRegistryBudgetRetryAfter {
			t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), packageRegistryBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), "did not answer within the request budget") {
			t.Errorf("body = %s, want the fixed expiry message", rec.Body.String())
		}
		if got := outcomes(tel)[outcomeLocalRetryable]; got != 1 {
			t.Errorf("local_retryable_503 = %d, want 1", got)
		}
	})
}
