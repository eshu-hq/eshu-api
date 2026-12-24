// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Capabilities local compute (epic #69, issue #197, census
// docs/decisions/capabilities-census.md): GET /api/v0/capabilities
// keeps its frozen Leaf B wave entry (api/leafb_wave.go) and serves the
// shared-key class locally through the pinned coreserve library mux
// (NewCoreServeMux with DB: nil, Graph: nil, Getenv: nil, Profile:
// production, built by cmd/eshu-api/capabilities_boot.go) with zero
// core-origin HTTP calls, zero PG queries, zero Neo4j queries, and zero
// poolbudget impact. A missing library answers the local 503 (no
// Retry-After).

// capabilitiesPath is the frozen Leaf B wave path for #197.
const capabilitiesPath = "/api/v0/capabilities"

// CapabilitiesRequestBudget bounds one local capabilities library call
// end to end. It equals dispatchTimeout and stays under the
// server write timeout (45 s), uniform with sibling compute seams.
const CapabilitiesRequestBudget = 30 * time.Second

// capabilitiesBudgetRetryAfter is the Retry-After the expiry 503 carries.
const capabilitiesBudgetRetryAfter = "1"

// capabilitiesBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const capabilitiesBudgetMessage = "eshu-api: the capabilities compute library did not answer within the request budget; retry"

// capabilitiesLane is the capabilities compute lane state held on the
// Server.
type capabilitiesLane struct {
	// library is the coreserve library mux behind the local lane.
	// Nil is the unconfigured lane: calls answer the local 503.
	library http.Handler
	// budget bounds one library call. Zero is
	// CapabilitiesRequestBudget; tests shorten it.
	budget time.Duration
}

// capabilitiesRequestBudget is the budget this server applies: the
// configured value, or CapabilitiesRequestBudget when it is unset.
func (s *Server) capabilitiesRequestBudget() time.Duration {
	if s.capabilities.budget > 0 {
		return s.capabilities.budget
	}
	return CapabilitiesRequestBudget
}

// WithCapabilitiesLibrary attaches h as the library handler for
// GET /api/v0/capabilities and returns the server for chaining. A nil h
// is the unconfigured lane: calls answer the local 503.
func (s *Server) WithCapabilitiesLibrary(h http.Handler) *Server {
	s.capabilities.library = h
	return s
}

// WithCapabilitiesBudget sets the per-call library budget and returns
// the server for chaining. Zero or negative restores the
// CapabilitiesRequestBudget default; tests shorten it.
func (s *Server) WithCapabilitiesBudget(d time.Duration) *Server {
	s.capabilities.budget = d
	return s
}

// serveCapabilitiesRouted routes GET /api/v0/capabilities directly to
// the local compute lane.
func (s *Server) serveCapabilitiesRouted(w http.ResponseWriter, r *http.Request) {
	s.serveCapabilitiesLocal(w, r)
}

// serveCapabilitiesLocal terminates one shared-key capabilities GET
// locally with zero core contact.
func (s *Server) serveCapabilitiesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCapabilitiesLocalAs(w, r, true)
}

// serveCapabilitiesLocalAs is the testable core of the local lane;
// allScopes is the resolved caller scope (always true behind the wave
// gate today). Order mirrors serveLeafBTerminatedAs and sibling local
// compute lanes: family authorizer (skipped under unifiedAuth, which
// judges locally), then the library under the request budget. The
// dispatch outcome is filed from the answer actually written.
func (s *Server) serveCapabilitiesLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeLeafBSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			leafbFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	library := s.capabilities.library
	if library == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: capabilities compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.capabilitiesRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 instead of
		// filing local_ok on an implicit empty 200, through the status
		// writer so the dispatch outcome files from the real answer.
		sw.Header().Set("Retry-After", capabilitiesBudgetRetryAfter)
		writeBackendUnavailable(sw, r, capabilitiesBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
