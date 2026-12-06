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

// Freshness flag-gated local compute (Wave 2B Unit 2B-3: #226
// changed-since, #227 generations, #228 services/changed-since; census
// docs/decisions/freshness-census.md).
//
// Each entry keeps its frozen Wave-1 entry (api/freshness_wave.go) and
// untouched freshnessReadGate (api/freshness_terminate.go).
// freshnessWaveTerminal routes the three paths to serveFreshnessRouted.
//
// Flag OFF (default) is byte-for-byte today's behavior:
// serveFreshnessRouted delegates straight to serveFreshnessTerminated and
// the library is never touched. Flag ON serves the shared-key class locally
// through the pinned coreserve library mux over the dedicated primary-pinned
// freshnessread PostgreSQL pool (0 Neo4j handles, 0 core-origin HTTP calls).
// ON never falls back to core: a missing library or !dbReady answers a
// local 503 BEFORE reaching the coreserve mux (preventing upstream param
// validation from turning an unready lane into 400). Foreign credential
// classes keep their explicit relay; credential-less and junk-cookie
// callers keep their local 401 with zero core contact.

// FreshnessComputeEnvVar is the freshness compute flag read once at boot
// by cmd/eshu-api. Unset or anything other than "1" or "true" (trimmed,
// case-insensitive) keeps all three routes on the core forward. Rollback
// is unsetting this flag, with zero data migration.
const FreshnessComputeEnvVar = "ESHU_API_FRESHNESS_COMPUTE"

// FreshnessRequestBudget bounds one local freshness library call end to
// end. It matches the outbound relay dispatchTimeout and stays well below
// the 45s server write timeout.
const FreshnessRequestBudget = 30 * time.Second

const (
	freshnessBudgetRetryAfter = "1"
	freshnessBudgetMessage    = "eshu-api: the freshness compute library did not answer within the request budget; retry"
	freshnessUnconfiguredMsg  = "eshu-api: freshness compute is not configured"
)

type freshnessLane struct {
	compute bool
	library http.Handler
	dbReady bool
	budget  time.Duration
}

// FreshnessComputeEnabled reports whether FreshnessComputeEnvVar is
// enabled. Unset or any value other than "1" / "true" returns false.
func FreshnessComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(FreshnessComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func (s *Server) freshnessRequestBudget() time.Duration {
	if s.freshness.budget > 0 {
		return s.freshness.budget
	}
	return FreshnessRequestBudget
}

// WithFreshnessCompute toggles flag-ON local execution for the three
// freshness routes and returns s for chaining.
func (s *Server) WithFreshnessCompute(on bool) *Server {
	s.freshness.compute = on
	return s
}

// WithFreshnessComputeLibrary attaches the coreserve library mux for the
// freshness lane and returns s for chaining.
func (s *Server) WithFreshnessComputeLibrary(h http.Handler) *Server {
	s.freshness.library = h
	return s
}

// WithFreshnessDBReady marks whether the freshness PostgreSQL pool passed
// its schema/grant probe and backs the attached library mux. False keeps
// flag-ON requests on a fail-closed local 503.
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

// serveFreshnessRouted is the flag switch for the three freshness routes:
// OFF serves the Wave-1 forward untouched; ON serves the local lane. The
// two branches stay textually separate so the zero-core AST census can
// certify serveFreshnessLocal core-free while OFF keeps its forward.
func (s *Server) serveFreshnessRouted(w http.ResponseWriter, r *http.Request) {
	if s.freshness.compute {
		s.serveFreshnessLocal(w, r)
		return
	}
	s.serveFreshnessTerminated(w, r)
}

func (s *Server) serveFreshnessLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFreshnessLocalAs(w, r, true)
}

func (s *Server) serveFreshnessLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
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
