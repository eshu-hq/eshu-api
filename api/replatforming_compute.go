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

// Replatforming flag-gated local compute (epic #69, issues #256
// selectors, #435 ownership-packets, #436 plans, #437 rollups; census
// docs/decisions/replatforming-census.md): the four W8a replatforming
// routes keep their frozen entries in api/w8a_wave.go behind the
// untouched w8aReadGate, and w8aWaveTerminal selects
// serveReplatformingRouted for those four paths via
// replatformingTerminal while leaving every other w8aWave row untouched.
//
// Flag OFF (default) leaves all four routes on serveW8aTerminated (the
// core forward, byte for byte) and never touches the library. Flag ON
// serves shared-key calls locally over PostgreSQL only (0 Neo4j) and
// never falls back to core: an unconfigured origin, a missing library,
// or an unready reader pool answers the dest local 503 (no Retry-After),
// closing the nil-DB panic trap inside coreserve's
// NewPostgresIaCManagementStoreWithReadStore. Foreign credential classes
// (non-key Bearer, session cookie) keep relaying explicitly through
// w8aReadGate; credential-less and junk-cookie callers keep taking dest
// 401 with zero core contact.

// ReplatformingComputeEnvVar is the replatforming local-compute flag.
// Read once at boot by cmd/eshu-api; unset or any other value keeps all
// four routes on their core forward. "1" or "true" (trimmed,
// case-insensitive) switches shared-key calls to local computation.
const ReplatformingComputeEnvVar = "ESHU_API_REPLATFORMING_COMPUTE"

// ReplatformingRequestBudget bounds one local replatforming library
// call end to end. It equals the relay dispatch timeout and stays under
// the server write timeout (45 s).
const ReplatformingRequestBudget = 30 * time.Second

// The four frozen W8a wave replatforming route paths handled by this
// lane on coreserve v0.9.1.
const (
	replatformingSelectorsPath        = "/api/v0/replatforming/selectors"
	replatformingOwnershipPacketsPath = "/api/v0/replatforming/ownership-packets"
	replatformingPlansPath            = "/api/v0/replatforming/plans"
	replatformingRollupsPath          = "/api/v0/replatforming/rollups"
)

// replatformingBudgetRetryAfter is the Retry-After the expiry 503 carries.
const replatformingBudgetRetryAfter = "1"

// replatformingBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const replatformingBudgetMessage = "eshu-api: the replatforming compute library did not answer within the request budget; retry"

// replatformingLane holds the replatforming compute lane state on
// Server. The zero value is OFF: the core forward, byte for byte.
type replatformingLane struct {
	compute bool
	library http.Handler
	dbReady bool
	budget  time.Duration
}

// ReplatformingComputeEnabled reports whether
// ESHU_API_REPLATFORMING_COMPUTE is switched on for this process.
// Default off.
func ReplatformingComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(ReplatformingComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func (s *Server) replatformingRequestBudget() time.Duration {
	if s.replatforming.budget > 0 {
		return s.replatforming.budget
	}
	return ReplatformingRequestBudget
}

// WithReplatformingCompute switches the replatforming compute flag on
// this server and returns the server for chaining. Default is off.
func (s *Server) WithReplatformingCompute(on bool) *Server {
	s.replatforming.compute = on
	return s
}

// WithReplatformingLibrary attaches h as the flag-ON library handler
// for the four replatforming routes and returns the server for
// chaining. A nil h is the unconfigured lane: flag-ON calls answer the
// local 503 and never forward.
func (s *Server) WithReplatformingLibrary(h http.Handler) *Server {
	s.replatforming.library = h
	return s
}

// WithReplatformingDBReady reports whether the attached library was
// built over a probed replatforming reader pool and returns the server
// for chaining. Default is not ready (local 503).
func (s *Server) WithReplatformingDBReady(ready bool) *Server {
	s.replatforming.dbReady = ready
	return s
}

// WithReplatformingRequestBudget sets the per-call library budget and
// returns the server for chaining. Zero or negative restores
// ReplatformingRequestBudget; tests shorten it.
func (s *Server) WithReplatformingRequestBudget(d time.Duration) *Server {
	s.replatforming.budget = d
	return s
}

// replatformingTerminal returns serveReplatformingRouted for the four
// replatforming paths and nil for every other path.
func (s *Server) replatformingTerminal(path string) http.HandlerFunc {
	switch path {
	case replatformingSelectorsPath,
		replatformingOwnershipPacketsPath,
		replatformingPlansPath,
		replatformingRollupsPath:
		return s.serveReplatformingRouted
	default:
		return nil
	}
}

// serveReplatformingRouted is the terminal selected by w8aWaveTerminal
// for the four replatforming paths. Flag OFF delegates directly to
// serveW8aTerminated; flag ON enters the local compute lane with zero
// core-origin path.
func (s *Server) serveReplatformingRouted(w http.ResponseWriter, r *http.Request) {
	if s.replatforming.compute {
		s.serveReplatformingLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

// serveReplatformingLocal serves a shared-key call locally. Claimed by
// TestZeroCore_ReplatformingClaim: its call graph reaches zero core sinks.
func (s *Server) serveReplatformingLocal(w http.ResponseWriter, r *http.Request) {
	s.serveReplatformingLocalAs(w, r, true)
}

// serveReplatformingLocalAs is the testable core of the local
// replatforming lane. Order mirrors serveW8aTerminatedAs and sibling
// local compute lanes: unconfigured core origin, W8a family authorizer,
// mandatory PG readiness gate (library != nil && dbReady, preventing the
// nil-DB panic in coreserve), then the library under the 30 s request
// budget.
func (s *Server) serveReplatformingLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeW8aSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			w8aFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	lane := s.replatforming
	if lane.library == nil || !lane.dbReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: replatforming compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.replatformingRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", replatformingBudgetRetryAfter)
		writeBackendUnavailable(sw, r, replatformingBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
