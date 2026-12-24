// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// CI/CD local compute (epic #69, issues #199 run-correlations, #200
// run-correlations/count, #201 run-correlations/inventory; census
// docs/decisions/ci-cd-census.md): the three D4 cicd GETs keep their
// frozen entries in api/d4_wave.go behind d4ReadGate, and the
// eshu#12259 read-model GETs /api/v0/ci-cd/runs and
// /api/v0/ci-cd/deployments ride the same gate and library from
// api/coreserve_v0920_readmodel_routes.go. A missing library or an
// unready reader pool answers local 503 (no Retry-After).
//
// The lane is PG-only (zero Neo4j handles).

// CICDRequestBudget bounds one local CI/CD library call end to end. It
// equals dispatchTimeout and stays under the server write
// timeout (45 s).
const CICDRequestBudget = 30 * time.Second

// The three frozen D4 cicd route paths handled by this lane on
// coreserve v0.9.1.
const (
	cicdRunCorrelationsPath          = "/api/v0/ci-cd/run-correlations"
	cicdRunCorrelationsCountPath     = "/api/v0/ci-cd/run-correlations/count"
	cicdRunCorrelationsInventoryPath = "/api/v0/ci-cd/run-correlations/inventory"
)

// cicdBudgetRetryAfter is the Retry-After the expiry 503 carries.
const cicdBudgetRetryAfter = "1"

// cicdBudgetMessage is the fixed expiry message. It names no store,
// driver, or role.
const cicdBudgetMessage = "eshu-api: the cicd compute library did not answer within the request budget; retry"

// cicdLane holds the CI/CD compute lane state on Server.
type cicdLane struct {
	library http.Handler
	dbReady bool
	budget  time.Duration
}

func (s *Server) cicdRequestBudget() time.Duration {
	if s.cicd.budget > 0 {
		return s.cicd.budget
	}
	return CICDRequestBudget
}

// WithCICDLibrary attaches h as the library handler for the D4 cicd
// routes and returns the server for chaining. A nil h is the
// unconfigured lane: calls answer local 503.
func (s *Server) WithCICDLibrary(h http.Handler) *Server {
	s.cicd.library = h
	return s
}

// WithCICDDBReady reports whether the attached library was built over a
// probed CI/CD reader pool and returns the server for chaining. Default
// is not ready (local 503).
func (s *Server) WithCICDDBReady(ready bool) *Server {
	s.cicd.dbReady = ready
	return s
}

// WithCICDRequestBudget sets the per-call library budget and returns the
// server for chaining. Zero or negative restores CICDRequestBudget;
// tests shorten it.
func (s *Server) WithCICDRequestBudget(d time.Duration) *Server {
	s.cicd.budget = d
	return s
}

// cicdWaveTerminal picks the terminal for one cicd D4 wave entry. Only
// #199, #200, and #201 reach serveCICDRouted; any other entry stays on
// serveD4Terminated.
func (s *Server) cicdWaveTerminal(entry d4Route) http.HandlerFunc {
	switch entry.Path {
	case cicdRunCorrelationsPath, cicdRunCorrelationsCountPath, cicdRunCorrelationsInventoryPath:
		return s.serveCICDRouted
	default:
		return s.serveD4Terminated
	}
}

// serveCICDRouted routes the D4 cicd paths directly to local compute.
func (s *Server) serveCICDRouted(w http.ResponseWriter, r *http.Request) {
	s.serveCICDLocal(w, r)
}

// serveCICDLocal serves a shared-key call locally. Claimed by
// TestZeroCore_CICDClaim: its call graph reaches zero core sinks.
func (s *Server) serveCICDLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCICDLocalAs(w, r, true)
}

// serveCICDLocalAs is the testable core of the local CI/CD lane: D4
// family authorizer (skipped under unifiedAuth, which judges locally),
// mandatory PG readiness gate (library != nil && dbReady), then the
// library under the 30 s request budget.
func (s *Server) serveCICDLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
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
	lane := s.cicd
	if lane.library == nil || !lane.dbReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: cicd compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cicdRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", cicdBudgetRetryAfter)
		writeBackendUnavailable(sw, r, cicdBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
