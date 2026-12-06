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

// Graph-entities flag-gated local compute (epic #69, issue #229; census
// docs/decisions/graph-entities-census.md): GET /api/v0/graph/entities
// keeps its W8b-narrow wave entry (api/w8bnarrow_wave.go) and the
// untouched w8bNarrowReadGate, and w8bNarrowWaveTerminal hands it to
// serveGraphEntitiesRouted.
//
// Flag OFF (default) is byte-for-byte today's behavior:
// serveGraphEntitiesRouted delegates to serveW8bNarrowTerminated, the
// core forward, and the library is never touched. Flag ON serves the
// shared-key class locally through the pinned coreserve library mux
// over the shared graphread QueryRunner (DB: nil, zero PG, zero
// poolbudget delta; built by cmd/eshu-api/graph_entities_boot.go) with
// zero core-origin HTTP calls (ADR-0002). ON never falls back to core:
// a missing library or an unready graph answers the local 503 before
// the library is touched — critical because pinned
// GraphEntityInventoryHandler.listEntities calls h.Neo4j.Run without a
// nil guard and would panic on a nil graph. Because the pinned handler
// creates no per-handler context timeout, this seam also enforces a
// 30 s end-to-end request budget on top of graphread's 10 s per-statement
// ReadTimeout. Foreign credential classes (scoped tokens, OIDC bearers,
// browser session cookies) still relay explicitly to core through
// w8bNarrowReadGate; credential-less and junk-cookie callers keep the
// standing dest 401 with zero core contact.

// GraphEntitiesComputeEnvVar is the graph-entities compute flag. Read
// once at boot by cmd/eshu-api; unset or any other value keeps the
// route on its core forward. "1" or "true" (trimmed, case-insensitive)
// switches the shared-key class to local computation. Rollback is
// unsetting this flag, with no data migration.
const GraphEntitiesComputeEnvVar = "ESHU_API_GRAPH_ENTITIES_COMPUTE"

// graphEntitiesPath is the flipped W8b-narrow route path (#229).
const graphEntitiesPath = "/api/v0/graph/entities"

// GraphEntitiesRequestBudget bounds one local graph-entities library
// call end to end. It equals the relay dispatch timeout and stays under
// the server write timeout (45 s), matching sibling compute seams; each
// graph statement inside it carries graphread's 10 s ReadTimeout.
const GraphEntitiesRequestBudget = 30 * time.Second

// graphEntitiesBudgetRetryAfter is the Retry-After the expiry 503 carries.
const graphEntitiesBudgetRetryAfter = "1"

// graphEntitiesBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const graphEntitiesBudgetMessage = "eshu-api: the graph entities compute library did not answer within the request budget; retry"

// graphEntitiesLane is the graph-entities compute lane state held on
// Server. The zero value is off: the core forward, byte for byte.
type graphEntitiesLane struct {
	// compute is the flag. Default off.
	compute bool
	// library is the coreserve library mux behind the flag-ON lane.
	// Nil is the unconfigured lane: flag-ON calls answer the local 503
	// and never forward.
	library http.Handler
	// graphReady reports whether the attached library mux was built
	// over an opened graph source. False fails closed with local 503
	// before touching library so a nil-Neo4j mux can never panic.
	graphReady bool
	// budget bounds one library call. Zero is
	// GraphEntitiesRequestBudget; tests shorten it.
	budget time.Duration
}

// GraphEntitiesComputeEnabled reports whether the graph-entities
// compute flag is switched on for this process. Default off: today's
// behavior.
func GraphEntitiesComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(GraphEntitiesComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// graphEntitiesRequestBudget is the budget this server applies: the
// configured value, or GraphEntitiesRequestBudget when unset.
func (s *Server) graphEntitiesRequestBudget() time.Duration {
	if s.graphEntities.budget > 0 {
		return s.graphEntities.budget
	}
	return GraphEntitiesRequestBudget
}

// WithGraphEntitiesCompute switches the graph-entities compute flag on
// this server and returns the server for chaining. Default (zero value)
// is off: the core forward, byte for byte.
func (s *Server) WithGraphEntitiesCompute(on bool) *Server {
	s.graphEntities.compute = on
	return s
}

// WithGraphEntitiesLibrary attaches h as the flag-ON library handler
// for GET /api/v0/graph/entities and returns the server for chaining.
// A nil h is the unconfigured lane: flag-ON calls answer the local 503
// and never forward. Tests attach fakes.
func (s *Server) WithGraphEntitiesLibrary(h http.Handler) *Server {
	s.graphEntities.library = h
	return s
}

// WithGraphEntitiesGraphReady reports whether the attached library was
// built over an opened graph source, so GET /api/v0/graph/entities may
// be handed to it, and returns the server for chaining. Default (zero
// value) is not ready: flag-ON calls answer the local 503 before the
// library is touched, preventing a nil-Neo4j panic in the pinned
// handler.
func (s *Server) WithGraphEntitiesGraphReady(ready bool) *Server {
	s.graphEntities.graphReady = ready
	return s
}

// WithGraphEntitiesBudget sets the per-call library budget and returns
// the server for chaining. Zero or negative restores the
// GraphEntitiesRequestBudget default; tests shorten it.
func (s *Server) WithGraphEntitiesBudget(d time.Duration) *Server {
	s.graphEntities.budget = d
	return s
}

// serveGraphEntitiesRouted is the flag switch: OFF serves the
// W8b-narrow core forward untouched; ON serves the local lane. The two
// branches stay textually separate so AssertNoCorePath can certify
// serveGraphEntitiesLocal core-free while OFF keeps its forward.
func (s *Server) serveGraphEntitiesRouted(w http.ResponseWriter, r *http.Request) {
	if s.graphEntities.compute {
		s.serveGraphEntitiesLocal(w, r)
		return
	}
	s.serveW8bNarrowTerminated(w, r)
}

// serveGraphEntitiesLocal terminates one shared-key
// GET /api/v0/graph/entities locally with zero core contact.
func (s *Server) serveGraphEntitiesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveGraphEntitiesLocalAs(w, r, true)
}

// serveGraphEntitiesLocalAs is the testable core of the local lane;
// allScopes is the resolved caller scope (always true behind
// w8bNarrowReadGate today). Order mirrors serveW8bNarrowTerminatedAs
// and sibling local seams: unconfigured origin, W8b-narrow family
// authorizer, library + graph-ready guard (failing closed before
// library execution so a nil graph never panics), then library under
// the 30 s request budget. The dispatch outcome is filed from the
// answer actually written.
func (s *Server) serveGraphEntitiesLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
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
	lane := s.graphEntities
	if lane.library == nil || !lane.graphReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: graph entities compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.graphEntitiesRequestBudget())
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
		sw.Header().Set("Retry-After", graphEntitiesBudgetRetryAfter)
		writeBackendUnavailable(sw, r, graphEntitiesBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
