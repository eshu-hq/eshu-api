// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Codeowners local compute (epic #69, issue #205, census
// docs/decisions/codeowners-census.md, binding arbiter ruling Option
// 3A): GET /api/v0/codeowners/ownership keeps its frozen wave entry in
// api/w8bnarrow_wave.go behind w8bNarrowReadGate and serves locally.
// A missing library or an unready graph or reader pool answers local
// 503 (no Retry-After), preventing the boxed-nil
// ServiceCatalogCorrelationStore 500 trap in pinned serve_router.go.

// CodeownersRequestBudget bounds one local codeowners library call end
// to end. It equals the dispatch timeout and stays under the server
// write timeout (45 s).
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
type codeownersLane struct {
	library    http.Handler
	graphReady bool
	dbReady    bool
	budget     time.Duration
}

func (s *Server) codeownersRequestBudget() time.Duration {
	if s.codeowners.budget > 0 {
		return s.codeowners.budget
	}
	return CodeownersRequestBudget
}

// WithCodeownersLibrary attaches h as the library handler for
// GET /api/v0/codeowners/ownership and returns the server for chaining.
// A nil h is the unconfigured lane: calls answer local 503.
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

// serveCodeownersOwnershipRouted routes GET /api/v0/codeowners/ownership
// directly to the local compute lane.
func (s *Server) serveCodeownersOwnershipRouted(w http.ResponseWriter, r *http.Request) {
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
