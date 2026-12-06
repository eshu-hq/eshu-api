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

// Codeowners flag-gated local compute (epic #69, issue #205, census
// docs/decisions/codeowners-census.md, binding arbiter ruling Option
// 3A): GET /api/v0/codeowners/ownership keeps its frozen wave entry in
// api/w8bnarrow_wave.go behind the untouched w8bNarrowReadGate, and
// w8bNarrowWaveTerminal picks serveCodeownersOwnershipRouted for its
// path.
//
// Flag OFF (default) leaves the route on serveW8bNarrowTerminated (the
// core forward, byte for byte) and never touches the library. Flag ON
// never falls back to core for shared-key callers: an unconfigured
// origin, a missing library, or an unready graph or reader pool answers
// the dest local 503 (no Retry-After), preventing the boxed-nil
// ServiceCatalogCorrelationStore 500 trap in pinned serve_router.go.
// Foreign credential classes (non-key Bearer, session cookie) keep
// relaying explicitly through w8bNarrowReadGate; credential-less and
// junk-cookie callers keep taking dest 401 with zero core contact.

// CodeownersComputeEnvVar is the codeowners local-compute flag. Read
// once at boot by cmd/eshu-api; unset or any other value keeps the
// route on its core forward. "1" or "true" (trimmed, case-insensitive)
// switches shared-key calls to local computation.
const CodeownersComputeEnvVar = "ESHU_API_CODEOWNERS_COMPUTE"

// CodeownersRequestBudget bounds one local codeowners library call end
// to end. It equals the relay dispatch timeout and stays under the
// server write timeout (45 s).
const CodeownersRequestBudget = 30 * time.Second

// codeownersOwnershipPath is the frozen W8b-narrow route path handled
// by this lane.
const codeownersOwnershipPath = "/api/v0/codeowners/ownership"

// codeownersBudgetRetryAfter is the Retry-After the expiry 503 carries.
const codeownersBudgetRetryAfter = "1"

// codeownersBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const codeownersBudgetMessage = "eshu-api: the codeowners compute library did not answer within the request budget; retry"

// codeownersLane holds the codeowners compute lane state on Server.
// The zero value is OFF: the core forward, byte for byte.
type codeownersLane struct {
	compute    bool
	library    http.Handler
	graphReady bool
	dbReady    bool
	budget     time.Duration
}

// CodeownersComputeEnabled reports whether ESHU_API_CODEOWNERS_COMPUTE
// is switched on for this process. Default off.
func CodeownersComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(CodeownersComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func (s *Server) codeownersRequestBudget() time.Duration {
	if s.codeowners.budget > 0 {
		return s.codeowners.budget
	}
	return CodeownersRequestBudget
}

// WithCodeownersCompute switches the codeowners compute flag on this
// server and returns the server for chaining. Default is off.
func (s *Server) WithCodeownersCompute(on bool) *Server {
	s.codeowners.compute = on
	return s
}

// WithCodeownersLibrary attaches h as the flag-ON library handler for
// GET /api/v0/codeowners/ownership and returns the server for chaining.
// A nil h is the unconfigured lane: flag-ON calls answer the local 503
// and never forward.
func (s *Server) WithCodeownersLibrary(h http.Handler) *Server {
	s.codeowners.library = h
	return s
}

// WithCodeownersGraphReady reports whether the attached library was
// built over an opened graph source and returns the server for
// chaining. Default is not ready (local 503).
func (s *Server) WithCodeownersGraphReady(ready bool) *Server {
	s.codeowners.graphReady = ready
	return s
}

// WithCodeownersDBReady reports whether the attached library was built
// over a probed codeowners reader pool and returns the server for
// chaining. Default is not ready (local 503, preventing the boxed-nil
// ServiceCatalogCorrelationStore 500 trap).
func (s *Server) WithCodeownersDBReady(ready bool) *Server {
	s.codeowners.dbReady = ready
	return s
}

// WithCodeownersRequestBudget sets the per-call library budget and
// returns the server for chaining. Zero or negative restores
// CodeownersRequestBudget; tests shorten it.
func (s *Server) WithCodeownersRequestBudget(d time.Duration) *Server {
	s.codeowners.budget = d
	return s
}

// serveCodeownersOwnershipRouted is the terminal selected by
// w8bNarrowWaveTerminal for GET /api/v0/codeowners/ownership. Flag OFF
// delegates directly to serveW8bNarrowTerminated; flag ON enters the
// local compute lane with zero core-origin path.
func (s *Server) serveCodeownersOwnershipRouted(w http.ResponseWriter, r *http.Request) {
	if !s.codeowners.compute {
		s.serveW8bNarrowTerminated(w, r)
		return
	}
	s.serveCodeownersOwnershipLocal(w, r)
}

// serveCodeownersOwnershipLocal serves a shared-key call locally.
// Claimed by TestZeroCore_CodeownersClaim: its call graph reaches zero
// core sinks.
func (s *Server) serveCodeownersOwnershipLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeownersOwnershipLocalAs(w, r, true)
}

// serveCodeownersOwnershipLocalAs is the testable core of the local
// codeowners lane. Order mirrors servePackageRegistryLocalAs:
// unconfigured core origin, W8b-narrow family authorizer, mandatory
// dual-store readiness gate (library != nil && graphReady && dbReady),
// then the library under the 30 s request budget.
func (s *Server) serveCodeownersOwnershipLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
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
	lane := s.codeowners
	if lane.library == nil || !lane.graphReady || !lane.dbReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: codeowners compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.codeownersRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", codeownersBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeownersBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
