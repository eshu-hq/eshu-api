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

// Entities flag-gated local compute (epic #69, issues #220
// GET /api/v0/entities/{entity_id}/context and #408
// POST /api/v0/entities/resolve; census docs/decisions/entities-census.md):
// the two entity-wave routes keep their frozen entries in
// api/entity_wave.go behind the untouched entityReadGate, and
// entityWaveTerminal selects serveEntitiesRouted for those two paths while
// leaving the remaining entityWave rows untouched.
//
// Flag OFF (default) leaves both routes on serveEntityTerminated (the
// core forward, byte for byte) and never touches the library. Flag ON
// never falls back to core for shared-key callers: an unconfigured
// origin, a missing library, or an unready graph or reader pool answers
// the dest local 503 (no Retry-After), closing both the nil-Neo4j and
// nil-DB degradation traps. Foreign credential classes (non-key Bearer,
// session cookie) keep relaying explicitly through entityReadGate;
// credential-less and junk-cookie callers keep taking dest 401 with zero
// core contact.

// EntitiesComputeEnvVar is the entities local-compute flag. Read once at
// boot by cmd/eshu-api; unset or any other value keeps both routes on
// their core forward. "1" or "true" (trimmed, case-insensitive) switches
// shared-key calls to local computation.
const EntitiesComputeEnvVar = "ESHU_API_ENTITIES_COMPUTE"

// EntitiesRequestBudget bounds one local entities library call end to
// end. It equals the relay dispatch timeout and stays under the server
// write timeout (45 s).
const EntitiesRequestBudget = 30 * time.Second

// The two frozen Entity wave paths handled by this lane.
const (
	entityResolvePath = "/api/v0/entities/resolve"
	entityContextPath = "/api/v0/entities/{entity_id}/context"
)

// entitiesBudgetRetryAfter is the Retry-After the expiry 503 carries.
const entitiesBudgetRetryAfter = "1"

// entitiesBudgetMessage is the fixed expiry message. It names no store,
// driver, or role.
const entitiesBudgetMessage = "eshu-api: the entities compute library did not answer within the request budget; retry"

// entitiesLane holds the entities compute lane state on Server. The zero
// value is OFF: the core forward, byte for byte.
type entitiesLane struct {
	compute    bool
	library    http.Handler
	graphReady bool
	dbReady    bool
	budget     time.Duration
}

// EntitiesComputeEnabled reports whether ESHU_API_ENTITIES_COMPUTE is
// switched on for this process. Default off.
func EntitiesComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(EntitiesComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func (s *Server) entitiesRequestBudget() time.Duration {
	if s.entities.budget > 0 {
		return s.entities.budget
	}
	return EntitiesRequestBudget
}

// WithEntitiesCompute switches the entities compute flag on this server
// and returns the server for chaining. Default is off.
func (s *Server) WithEntitiesCompute(on bool) *Server {
	s.entities.compute = on
	return s
}

// WithEntitiesLibrary attaches h as the flag-ON library handler for the
// two entities routes and returns the server for chaining. A nil h is
// the unconfigured lane: flag-ON calls answer the local 503 and never
// forward.
func (s *Server) WithEntitiesLibrary(h http.Handler) *Server {
	s.entities.library = h
	return s
}

// WithEntitiesGraphReady reports whether the attached library was built
// over an opened graph source and returns the server for chaining.
// Default is not ready (local 503).
func (s *Server) WithEntitiesGraphReady(ready bool) *Server {
	s.entities.graphReady = ready
	return s
}

// WithEntitiesDBReady reports whether the attached library was built
// over a probed entity reader pool and returns the server for chaining.
// Default is not ready (local 503).
func (s *Server) WithEntitiesDBReady(ready bool) *Server {
	s.entities.dbReady = ready
	return s
}

// WithEntitiesRequestBudget sets the per-call library budget and returns
// the server for chaining. Zero or negative restores
// EntitiesRequestBudget; tests shorten it.
func (s *Server) WithEntitiesRequestBudget(d time.Duration) *Server {
	s.entities.budget = d
	return s
}

// serveEntitiesRouted is the terminal selected by entityWaveTerminal
// for the two entities paths. Flag OFF delegates directly to
// serveEntityTerminated; flag ON enters the local compute lane with zero
// core-origin path.
func (s *Server) serveEntitiesRouted(w http.ResponseWriter, r *http.Request) {
	if !s.entities.compute {
		s.serveEntityTerminated(w, r)
		return
	}
	s.serveEntitiesLocal(w, r)
}

// serveEntitiesLocal serves a shared-key call locally. Claimed by
// TestZeroCore_EntitiesClaim: its call graph reaches zero core sinks.
func (s *Server) serveEntitiesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveEntitiesLocalAs(w, r, true)
}

func (s *Server) serveEntitiesLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeEntitySharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			entityFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	lane := s.entities
	if lane.library == nil || !lane.graphReady || !lane.dbReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: entities compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.entitiesRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", entitiesBudgetRetryAfter)
		writeBackendUnavailable(sw, r, entitiesBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
