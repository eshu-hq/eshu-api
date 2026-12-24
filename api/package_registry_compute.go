// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Package-registry local compute (epic #69, issues #248-#254): the
// seven D4 package-registry GETs keep their wave entries
// (api/d4_wave.go) behind d4ReadGate and answer locally through
// servePackageRegistryLocalAs. A missing library or an unready store
// answers the local 503.

// PackageRegistryRequestBudget bounds one local package-registry
// library call end to end. It equals the dispatch timeout and stays
// under the server write timeout (45 s).
const PackageRegistryRequestBudget = 30 * time.Second

// packageRegistryBudgetRetryAfter is the Retry-After the expiry 503 carries.
const packageRegistryBudgetRetryAfter = "1"

// packageRegistryBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const packageRegistryBudgetMessage = "eshu-api: the package registry compute library did not answer within the request budget; retry"

// packageRegistryLane is the package-registry compute lane state held
// on the Server.
type packageRegistryLane struct {
	// library is the coreserve library mux behind the local lane.
	// Nil is the unconfigured lane: calls answer the local 503.
	library http.Handler
	// graphReady reports whether the library was built over an opened
	// graph source. False keeps calls on the local 503.
	graphReady bool
	// dbReady reports whether the library was built over a probed
	// package-registry reader pool.
	dbReady bool
	// budget bounds one library call. Zero is
	// PackageRegistryRequestBudget; tests shorten it.
	budget time.Duration
}

// packageRegistryRequestBudget is the budget this server applies: the
// configured value, or PackageRegistryRequestBudget when it is unset.
func (s *Server) packageRegistryRequestBudget() time.Duration {
	if s.packageRegistry.budget > 0 {
		return s.packageRegistry.budget
	}
	return PackageRegistryRequestBudget
}

// WithPackageRegistryLibrary attaches h as the library handler for the
// package-registry routes and returns the server for chaining. A nil h
// is the unconfigured lane: calls answer the local 503.
func (s *Server) WithPackageRegistryLibrary(h http.Handler) *Server {
	s.packageRegistry.library = h
	return s
}

// WithPackageRegistryGraphReady reports whether the attached library
// was built over an opened graph source and returns the server for
// chaining.
func (s *Server) WithPackageRegistryGraphReady(ready bool) *Server {
	s.packageRegistry.graphReady = ready
	return s
}

// WithPackageRegistryDBReady reports whether the attached library was
// built over a probed package-registry reader pool and returns the
// server for chaining.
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
