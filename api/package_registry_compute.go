// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

// Package-registry flag-gated local compute (epic #69, issues
// #248-#254): the seven D4 package-registry GETs keep their wave
// entries (api/d4_wave.go) and the D4 loop picks their terminals
// through d4FamilyTerminal (api/d4_family_terminal.go), behind the
// untouched d4ReadGate — the repositories shape
// (api/repositories_compute.go).
//
// The lane started as a vehicle that flipped nothing; each leaf then
// added one `case` per path in packageRegistryWaveTerminal, pointing
// that route at servePackageRegistryLocalAs. All seven rows are now
// flipped (#252, #253, #251, #254, #249, #248, #250; the flip set is
// pinned in api/package_registry_flipset_test.go), so with the flag
// ON no package-registry row forwards for the shared-key class. Flag
// OFF (default) leaves every row on serveD4Terminated, the core
// forward, and the library is never touched. Once a leaf flips a
// route, ON never falls back to core on it: a missing library or an
// unready store answers the local 503, never the relay (ADR-0002
// binary ownership). The readiness gate guarantees only that the boot
// never hands the library a nil Graph or DB, so its unconfigured
// fail-closed shapes are unreachable; once a flipped route is ready,
// servePackageRegistryLocalAs passes the library's own request-time
// responses through unchanged and rewrites only the silent-deadline
// case.
//
// Readiness splits by store class: a graph-only route is handed to
// the library iff the graph source opened (WithPackageRegistryGraphReady);
// a PG-legged route additionally requires the db-ready gate
// (WithPackageRegistryDBReady). Foreign credential classes still
// reach core through d4ReadGate, exactly as on every sibling lane.

// PackageRegistryComputeEnvVar is the package-registry compute flag.
// Read once at boot by cmd/eshu-api; unset or any other value keeps
// the family on its core forwards. "1" or "true" (trimmed,
// case-insensitive) switches the flipped routes' shared-key class to
// local computation. It is deliberately not any other family's flag:
// rollback for the whole family is this one boolean, with no data
// migration.
const PackageRegistryComputeEnvVar = "ESHU_API_PACKAGE_REGISTRY_COMPUTE"

// PackageRegistryRequestBudget bounds one local package-registry
// library call end to end. It equals the relay dispatch timeout and
// stays under the server write timeout (45 s), the impact and
// repositories choice.
const PackageRegistryRequestBudget = 30 * time.Second

// packageRegistryBudgetRetryAfter is the Retry-After the expiry 503 carries.
const packageRegistryBudgetRetryAfter = "1"

// packageRegistryBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const packageRegistryBudgetMessage = "eshu-api: the package registry compute library did not answer within the request budget; retry"

// packageRegistryLane is the package-registry compute lane state held
// on the Server. The zero value is off: the core forward, byte for
// byte.
type packageRegistryLane struct {
	// compute is the flag. Default off.
	compute bool
	// library is the coreserve library mux behind the flag-ON lane.
	// Nil is the unconfigured lane: flag-ON flipped-route calls answer
	// the local 503 and never forward.
	library http.Handler
	// graphReady reports whether the library was built over an opened
	// graph source. False keeps flipped calls on the local 503.
	graphReady bool
	// dbReady reports whether the library was built over a probed
	// package-registry reader pool. The boot builds the library only
	// when both graph and pool are ready, so a missing pool leaves
	// every flipped route on the local 503. Every route is flipped
	// now; needsDB is the per-route gate a flipped route uses once the
	// boot may build the mux without a pool.
	dbReady bool
	// budget bounds one library call. Zero is
	// PackageRegistryRequestBudget; tests shorten it.
	budget time.Duration
}

// PackageRegistryComputeEnabled reports whether the package-registry
// compute flag is switched on for this process. Default off: today's
// behavior.
func PackageRegistryComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(PackageRegistryComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// packageRegistryRequestBudget is the budget this server applies: the
// configured value, or PackageRegistryRequestBudget when it is unset.
func (s *Server) packageRegistryRequestBudget() time.Duration {
	if s.packageRegistry.budget > 0 {
		return s.packageRegistry.budget
	}
	return PackageRegistryRequestBudget
}

// WithPackageRegistryCompute switches the package-registry compute
// flag on this server and returns the server for chaining. Default
// (zero value) is off: the core forward, byte for byte.
func (s *Server) WithPackageRegistryCompute(on bool) *Server {
	s.packageRegistry.compute = on
	return s
}

// WithPackageRegistryLibrary attaches h as the flag-ON library handler
// for the flipped package-registry routes and returns the server for
// chaining. A nil h is the unconfigured lane: flag-ON flipped calls
// answer the local 503 and never forward. Tests attach fakes.
func (s *Server) WithPackageRegistryLibrary(h http.Handler) *Server {
	s.packageRegistry.library = h
	return s
}

// WithPackageRegistryGraphReady reports whether the attached library
// was built over an opened graph source, so the flipped routes may be
// handed to it, and returns the server for chaining. Default (zero
// value) is not ready: flag-ON flipped calls answer the local 503
// before the library is touched — handing the request to a library
// whose Graph is nil would leak the library's fail-closed shape where
// every sibling lane answers the not-configured 503.
func (s *Server) WithPackageRegistryGraphReady(ready bool) *Server {
	s.packageRegistry.graphReady = ready
	return s
}

// WithPackageRegistryDBReady reports whether the attached library was
// built over a probed package-registry reader pool, so the PG-legged
// flipped routes may be handed to it, and returns the server for
// chaining. Default (zero value) is not ready: flag-ON PG-legged
// calls answer the local 503 before the library is touched. The
// boot builds the library only with both graph and pool, so a
// missing pool leaves every flipped route on the local 503. Each
// leaf's flip is what turned a missing piece into the local 503, and
// all seven routes are flipped; the per-route needsDB split exists
// for a later change that relaxes the both-pieces build.
func (s *Server) WithPackageRegistryDBReady(ready bool) *Server {
	s.packageRegistry.dbReady = ready
	return s
}

// WithPackageRegistryRequestBudget sets the per-call library budget
// and returns the server for chaining. Zero or negative restores the
// PackageRegistryRequestBudget default; tests shorten it.
func (s *Server) WithPackageRegistryRequestBudget(d time.Duration) *Server {
	s.packageRegistry.budget = d
	return s
}

// packageRegistryWaveTerminal picks the terminal for one
// package_registry wave entry. A row no leaf has named keeps the core
// forward; each leaf adds one `case` per path here, behind the flag,
// pointing at its routed handler.
func (s *Server) packageRegistryWaveTerminal(entry d4Route) http.HandlerFunc {
	switch entry.Path {
	case packageRegistryCorrelationsPath:
		return s.servePackageRegistryCorrelationsRouted
	case packageRegistryDependenciesPath:
		return s.servePackageRegistryDependenciesRouted
	case packageRegistryDependencyChainsPath:
		return s.servePackageRegistryDependencyChainsRouted
	case packageRegistryPackagesCountPath:
		return s.servePackageRegistryPackagesCountRouted
	case packageRegistryPackagesInventoryPath:
		return s.servePackageRegistryPackagesInventoryRouted
	case packageRegistryPackagesPath:
		return s.servePackageRegistryPackagesRouted
	case packageRegistryVersionsPath:
		return s.servePackageRegistryVersionsRouted
	default:
		return s.serveD4Terminated
	}
}

// servePackageRegistryLocalAs is the testable core of the local lane;
// allScopes is the resolved caller scope (always true behind the wave
// gate today) and needsDB splits the PG-legged routes from the
// graph-only ones. Order mirrors serveRepositoriesLocalAs:
// unconfigured origin, family authorizer, then the library under the
// request budget — reached only when the boot reported the graph
// ready, and on a PG-legged route only when it also reported the
// reader ready. The dispatch outcome is filed from the answer
// actually written.
func (s *Server) servePackageRegistryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, needsDB bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeD4SharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			d4FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	lane := s.packageRegistry
	if lane.library == nil || !lane.graphReady || (needsDB && !lane.dbReady) {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: package registry compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.packageRegistryRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 instead of
		// filing local_ok on an implicit empty 200, through the
		// status writer so the dispatch outcome files from the real
		// answer.
		sw.Header().Set("Retry-After", packageRegistryBudgetRetryAfter)
		writeBackendUnavailable(sw, r, packageRegistryBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
