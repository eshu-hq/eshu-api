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

// Capabilities flag-gated local compute (epic #69, issue #197, census
// docs/decisions/capabilities-census.md): GET /api/v0/capabilities
// keeps its frozen Leaf B wave entry (api/leafb_wave.go) and the
// Leaf B loop picks its terminal through leafbWaveTerminal, behind the
// untouched leafbWaveGate and authG6Seam.
//
// Flag OFF (default) is byte-for-byte today's behavior: the terminal
// runs serveLeafBTerminated, the core forward, and the library is
// never touched. Flag ON serves the shared-key class locally through
// the pinned coreserve library mux (NewCoreServeMux with DB: nil,
// Graph: nil, Getenv: nil, Profile: production, built by
// cmd/eshu-api/capabilities_boot.go) with zero core-origin HTTP calls,
// zero PG queries, zero Neo4j queries, and zero poolbudget impact. ON
// never falls back to core: a missing library answers the local 503
// (no Retry-After), never the relay (ADR-0002 binary ownership).
// Foreign credential classes (scoped tokens, OIDC bearers, browser
// session cookies) continue to relay explicitly through leafbWaveGate.

// CapabilitiesComputeEnvVar is the capabilities compute flag. Read
// once at boot by cmd/eshu-api; unset or any other value keeps the
// route on its core forward. "1" or "true" (trimmed, case-insensitive)
// switches the shared-key class to local computation. Rollback is this
// one boolean, with no data migration or pool teardown.
const CapabilitiesComputeEnvVar = "ESHU_API_CAPABILITIES_COMPUTE"

// capabilitiesPath is the frozen Leaf B wave path for #197.
const capabilitiesPath = "/api/v0/capabilities"

// CapabilitiesRequestBudget bounds one local capabilities library call
// end to end. It equals the relay dispatch timeout and stays under the
// server write timeout (45 s), uniform with sibling compute seams.
const CapabilitiesRequestBudget = 30 * time.Second

// capabilitiesBudgetRetryAfter is the Retry-After the expiry 503 carries.
const capabilitiesBudgetRetryAfter = "1"

// capabilitiesBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const capabilitiesBudgetMessage = "eshu-api: the capabilities compute library did not answer within the request budget; retry"

// capabilitiesLane is the capabilities compute lane state held on the
// Server. The zero value is off: the core forward, byte for byte.
type capabilitiesLane struct {
	// compute is the flag. Default off.
	compute bool
	// library is the coreserve library mux behind the flag-ON lane.
	// Nil is the unconfigured lane: flag-ON calls answer the local 503
	// and never forward.
	library http.Handler
	// budget bounds one library call. Zero is
	// CapabilitiesRequestBudget; tests shorten it.
	budget time.Duration
}

// CapabilitiesComputeEnabled reports whether the capabilities compute
// flag is switched on for this process. Default off: today's behavior.
func CapabilitiesComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(CapabilitiesComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// capabilitiesRequestBudget is the budget this server applies: the
// configured value, or CapabilitiesRequestBudget when it is unset.
func (s *Server) capabilitiesRequestBudget() time.Duration {
	if s.capabilities.budget > 0 {
		return s.capabilities.budget
	}
	return CapabilitiesRequestBudget
}

// WithCapabilitiesCompute switches the capabilities compute flag on
// this server and returns the server for chaining. Default (zero
// value) is off: the core forward, byte for byte.
func (s *Server) WithCapabilitiesCompute(on bool) *Server {
	s.capabilities.compute = on
	return s
}

// WithCapabilitiesLibrary attaches h as the flag-ON library handler
// for GET /api/v0/capabilities and returns the server for chaining. A
// nil h is the unconfigured lane: flag-ON calls answer the local 503
// and never forward. Tests attach fakes or standalone coreserve muxes.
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

// serveCapabilitiesRouted is the flag switch: OFF serves the core
// forward untouched; ON serves the local lane. The two branches stay
// textually separate so the zero-core census certifies
// Server.serveCapabilitiesLocal core-free while the OFF lane keeps its
// documented forward.
func (s *Server) serveCapabilitiesRouted(w http.ResponseWriter, r *http.Request) {
	if s.capabilities.compute {
		s.serveCapabilitiesLocal(w, r)
		return
	}
	s.serveLeafBTerminated(w, r)
}

// serveCapabilitiesLocal terminates one shared-key capabilities GET
// locally with zero core contact.
func (s *Server) serveCapabilitiesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCapabilitiesLocalAs(w, r, true)
}

// serveCapabilitiesLocalAs is the testable core of the local lane;
// allScopes is the resolved caller scope (always true behind the wave
// gate today). Order mirrors serveLeafBTerminatedAs and sibling local
// compute lanes: unconfigured origin, family authorizer, then the
// library under the request budget. The dispatch outcome is filed from
// the answer actually written.
func (s *Server) serveCapabilitiesLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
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
