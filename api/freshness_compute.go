// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Freshness local compute (Wave 2B Unit 2B-3: #226 changed-since,
// #227 generations, #228 services/changed-since; census
// docs/decisions/freshness-census.md). Each entry keeps its frozen
// Wave-1 entry (api/freshness_wave.go) behind freshnessReadGate and
// answers locally through the pinned coreserve library mux over the
// dedicated freshnessread PostgreSQL pool (0 Neo4j handles). A missing
// library or !dbReady answers a local 503 before reaching coreserve.

// FreshnessRequestBudget bounds one local freshness library call end to
// end. It matches the dispatchTimeout and stays well below the 45s
// server write timeout.
const FreshnessRequestBudget = 30 * time.Second

const (
	freshnessBudgetRetryAfter = "1"
	freshnessBudgetMessage    = "eshu-api: the freshness compute library did not answer within the request budget; retry"
	freshnessUnconfiguredMsg  = "eshu-api: freshness compute is not configured"
)

type freshnessLane struct {
	library http.Handler
	dbReady bool
	budget  time.Duration
}

func (s *Server) freshnessRequestBudget() time.Duration {
	if s.freshness.budget > 0 {
		return s.freshness.budget
	}
	return FreshnessRequestBudget
}

// WithFreshnessComputeLibrary attaches the coreserve library mux for the
// freshness lane and returns s for chaining.
func (s *Server) WithFreshnessComputeLibrary(h http.Handler) *Server {
	s.freshness.library = h
	return s
}

// WithFreshnessDBReady marks whether the freshness PostgreSQL pool passed
// its schema/grant probe and backs the attached library mux. False keeps
// requests on a fail-closed local 503.
func (s *Server) WithFreshnessDBReady(ready bool) *Server {
	s.freshness.dbReady = ready
	return s
}

// WithFreshnessBudget overrides FreshnessRequestBudget for tests and
// returns s for chaining. Zero or negative restores the default.
func (s *Server) WithFreshnessBudget(d time.Duration) *Server {
	s.freshness.budget = d
	return s
}

// serveFreshnessRouted routes the three freshness paths directly to
// local compute.
func (s *Server) serveFreshnessRouted(w http.ResponseWriter, r *http.Request) {
	s.serveFreshnessLocal(w, r)
}

func (s *Server) serveFreshnessLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFreshnessLocalAs(w, r, true)
}

func (s *Server) serveFreshnessLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeFreshnessSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			freshnessFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	lane := s.freshness
	if lane.library == nil || !lane.dbReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode, freshnessUnconfiguredMsg)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.freshnessRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", freshnessBudgetRetryAfter)
		writeBackendUnavailable(sw, r, freshnessBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
