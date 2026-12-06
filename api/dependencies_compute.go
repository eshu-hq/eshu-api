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

// Dependencies flag-gated local compute (epic #69, eshu-hq/eshu-api#212;
// census docs/decisions/dependencies-census.md): GET /api/v0/dependencies
// keeps its W8b-narrow wave entry (api/w8bnarrow_wave.go) and untouched
// w8bNarrowReadGate (api/w8bnarrow_terminate.go). w8bNarrowWaveTerminal
// routes the path to serveDependenciesRouted while the other 14 frozen
// W8b-narrow entries keep serveW8bNarrowTerminated.
//
// Flag OFF (default) is byte-for-byte today's behavior:
// serveDependenciesRouted delegates straight to serveW8bNarrowTerminated
// and the library is never touched. Flag ON serves the shared-key class
// locally through the pinned coreserve library mux over the shared
// graphread QueryRunner (zero PostgreSQL pools, zero core-origin HTTP
// calls). ON never falls back to core: a missing library or an unready
// graph answers the local 503 before the library is touched. Foreign
// credential classes (scoped Bearer, OIDC, session cookie) still relay
// explicitly through w8bNarrowReadGate; credential-less and junk-cookie
// callers keep the standing dest 401 with zero core contact.

// DependenciesComputeEnvVar is the dependencies compute flag. Read once
// at boot by cmd/eshu-api; unset or any value other than "1" or "true"
// (trimmed, case-insensitive) keeps GET /api/v0/dependencies on its core
// forward. Rollback is unsetting this flag, with no data migration.
const DependenciesComputeEnvVar = "ESHU_API_DEPENDENCIES_COMPUTE"

// dependenciesPath is the W8b-narrow wave path claimed by #212.
const dependenciesPath = "/api/v0/dependencies"

// DependenciesRequestBudget bounds one local dependencies library call
// end to end. It equals the relay dispatch timeout and stays under the
// server write timeout (45 s); the handler and graphread QueryRunner each
// enforce their own 10 s Cypher timeout inside it.
const DependenciesRequestBudget = 30 * time.Second

// dependenciesBudgetRetryAfter is the Retry-After the expiry 503 carries.
const dependenciesBudgetRetryAfter = "1"

// dependenciesBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const dependenciesBudgetMessage = "eshu-api: the dependencies compute library did not answer within the request budget; retry"

// dependenciesLane is the dependencies compute lane state held on Server.
// The zero value is off: the core forward, byte for byte.
type dependenciesLane struct {
	// compute is the flag. Default off.
	compute bool
	// library is the coreserve library mux behind the flag-ON lane.
	// Nil is the unconfigured lane: flag-ON calls answer the local 503
	// and never forward.
	library http.Handler
	// graphReady reports whether the attached library was built over an
	// opened graph source. False keeps flag-ON calls on the local 503
	// before the library is touched.
	graphReady bool
	// budget bounds one library call. Zero is DependenciesRequestBudget;
	// tests shorten it.
	budget time.Duration
}

// DependenciesComputeEnabled reports whether the dependencies compute
// flag is switched on for this process. Default off: today's behavior.
func DependenciesComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(DependenciesComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// dependenciesRequestBudget returns the per-call library budget: the
// configured value, or DependenciesRequestBudget when unset.
func (s *Server) dependenciesRequestBudget() time.Duration {
	if s.dependencies.budget > 0 {
		return s.dependencies.budget
	}
	return DependenciesRequestBudget
}

// WithDependenciesCompute switches the dependencies compute flag on this
// server and returns the server for chaining. Default (zero value) is
// off: the core forward, byte for byte.
func (s *Server) WithDependenciesCompute(on bool) *Server {
	s.dependencies.compute = on
	return s
}

// WithDependenciesLibrary attaches h as the flag-ON library handler for
// GET /api/v0/dependencies and returns the server for chaining. A nil h
// is the unconfigured lane: flag-ON calls answer the local 503 and never
// forward. Tests attach fakes.
func (s *Server) WithDependenciesLibrary(h http.Handler) *Server {
	s.dependencies.library = h
	return s
}

// WithDependenciesGraphReady reports whether the attached library mux was
// built over an opened graph source and returns the server for chaining.
// Default (zero value) is not ready: flag-ON calls answer the local 503
// before the library is touched, keeping not-configured 503s uniform
// across sibling lanes.
func (s *Server) WithDependenciesGraphReady(ready bool) *Server {
	s.dependencies.graphReady = ready
	return s
}

// WithDependenciesBudget sets the per-call library budget and returns the
// server for chaining. Zero or negative restores the
// DependenciesRequestBudget default; tests shorten it.
func (s *Server) WithDependenciesBudget(d time.Duration) *Server {
	s.dependencies.budget = d
	return s
}

// serveDependenciesRouted is the flag switch for GET /api/v0/dependencies:
// OFF serves the W8b-narrow core forward untouched; ON serves the local
// lane. The two branches stay textually separate so the zero-core census
// can certify serveDependenciesLocal core-free while OFF keeps its forward.
func (s *Server) serveDependenciesRouted(w http.ResponseWriter, r *http.Request) {
	if s.dependencies.compute {
		s.serveDependenciesLocal(w, r)
		return
	}
	s.serveW8bNarrowTerminated(w, r)
}

// serveDependenciesLocal terminates one shared-key dependencies GET
// locally with zero core contact.
func (s *Server) serveDependenciesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveDependenciesLocalAs(w, r, true)
}

// serveDependenciesLocalAs is the testable core of the dependencies local
// lane; allScopes is the resolved caller scope (always true behind
// w8bNarrowReadGate today). Order mirrors serveW8bNarrowTerminatedAs and
// sibling local lanes: unconfigured origin, W8b-narrow family authorizer,
// readiness gate (library non-nil and graphReady), then library under the
// request budget. The dispatch outcome is filed from the answer written.
func (s *Server) serveDependenciesLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeW8bNarrowSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			w8bNarrowFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	lane := s.dependencies
	if lane.library == nil || !lane.graphReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: dependencies compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.dependenciesRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request budget
		// expired: answer the lane's retryable 503 instead of filing
		// local_ok on an implicit empty 200.
		sw.Header().Set("Retry-After", dependenciesBudgetRetryAfter)
		writeBackendUnavailable(sw, r, dependenciesBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
