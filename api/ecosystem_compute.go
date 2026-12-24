// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Ecosystem local compute (epic #69, issues #219
// GET /api/v0/ecosystem/overview, #407 POST
// /api/v0/ecosystem/graph-summary, and eshu#12675 GET
// /api/v0/ecosystem/dependency-graph): overview and graph-summary keep
// their frozen D4 wave entries (api/d4_wave.go) behind d4ReadGate while
// d4FamilyTerminal's "infra" branch delegates to infraWaveTerminal, and
// dependency-graph mounts directly beside them in
// api/coreserve_v0920_ecosystem_dependency_graph_routes.go behind
// d4ReadGate. A missing library or unready graph answers the local 503
// (no Retry-After) before the library is touched — critical because
// pinned getEcosystemOverview calls neo4j.RunSingle without a nil guard
// and would panic on a nil graph.

const (
	ecosystemOverviewPath     = "/api/v0/ecosystem/overview"
	ecosystemGraphSummaryPath = "/api/v0/ecosystem/graph-summary"
)

// EcosystemRequestBudget bounds one local ecosystem library call end to
// end. It equals the dispatch timeout and stays under the server write
// timeout (45 s); each graph statement inside it carries graphread's
// 10 s ReadTimeout.
const EcosystemRequestBudget = 30 * time.Second

// ecosystemBudgetRetryAfter is the Retry-After the expiry 503 carries.
const ecosystemBudgetRetryAfter = "1"

// ecosystemBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const ecosystemBudgetMessage = "eshu-api: the ecosystem compute library did not answer within the request budget; retry"

// ecosystemLane holds the ecosystem compute lane state on Server.
type ecosystemLane struct {
	library    http.Handler
	graphReady bool
	budget     time.Duration
}

func (s *Server) ecosystemRequestBudget() time.Duration {
	if s.ecosystem.budget > 0 {
		return s.ecosystem.budget
	}
	return EcosystemRequestBudget
}

// WithEcosystemLibrary attaches h as the library handler for
// GET /api/v0/ecosystem/overview, POST /api/v0/ecosystem/graph-summary,
// and GET /api/v0/ecosystem/dependency-graph, and returns the server
// for chaining. A nil h is the unconfigured lane: calls answer local
// 503.
func (s *Server) WithEcosystemLibrary(h http.Handler) *Server {
	s.ecosystem.library = h
	return s
}

// WithEcosystemGraphReady reports whether the attached library was
// built over an opened graph source and returns the server for chaining.
// Default (zero value) is not ready: calls answer the local 503 before
// touching the library, preventing a nil-Neo4j panic in pinned
// getEcosystemOverview.
func (s *Server) WithEcosystemGraphReady(ready bool) *Server {
	s.ecosystem.graphReady = ready
	return s
}

// WithEcosystemRequestBudget sets the per-call library budget and
// returns the server for chaining. Zero or negative restores
// EcosystemRequestBudget; tests shorten it.
func (s *Server) WithEcosystemRequestBudget(d time.Duration) *Server {
	s.ecosystem.budget = d
	return s
}

// infraWaveTerminal selects the terminal for "infra"-family D4 wave
// entries. Among D4 wave entries, only GET /api/v0/ecosystem/overview
// (#219) and POST /api/v0/ecosystem/graph-summary (#407) enter
// serveEcosystemRouted (GET /api/v0/ecosystem/dependency-graph mounts
// directly onto serveEcosystemRouted in
// coreserve_v0920_ecosystem_dependency_graph_routes.go); all 7 other
// "infra" D4 routes delegate to waveComputeTerminal.
func (s *Server) infraWaveTerminal(entry d4Route) http.HandlerFunc {
	switch {
	case entry.Method == http.MethodGet && entry.Path == ecosystemOverviewPath:
		return s.serveEcosystemRouted
	case entry.Method == http.MethodPost && entry.Path == ecosystemGraphSummaryPath:
		return s.serveEcosystemRouted
	default:
		return s.waveComputeTerminal(entry.Method, entry.Path, s.serveD4Terminated,
			authorizeD4SharedKey, d4FamilyDenyMessage)
	}
}

// serveEcosystemRouted routes ecosystem requests directly to the local
// compute lane.
func (s *Server) serveEcosystemRouted(w http.ResponseWriter, r *http.Request) {
	s.serveEcosystemLocal(w, r)
}

// serveEcosystemLocal terminates one shared-key ecosystem call locally
// with zero core contact.
func (s *Server) serveEcosystemLocal(w http.ResponseWriter, r *http.Request) {
	s.serveEcosystemLocalAs(w, r, true)
}

// serveEcosystemLocalAs is the testable core of the local ecosystem
// lane; allScopes is the resolved caller scope (always true behind
// d4ReadGate today). Order mirrors serveD4TerminatedAs and sibling local
// seams: unconfigured origin, D4 family authorizer, library +
// graph-ready guard (failing closed before library execution so a nil
// graph never panics), then library under the 30 s request budget.
func (s *Server) serveEcosystemLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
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
	lane := s.ecosystem
	if lane.library == nil || !lane.graphReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: ecosystem compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.ecosystemRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", ecosystemBudgetRetryAfter)
		writeBackendUnavailable(sw, r, ecosystemBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
