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

// Compare environments flag-gated local compute (epic #69, issue #399,
// census docs/decisions/compare-census.md, binding arbiter ruling
// Option A): POST /api/v0/compare/environments keeps its frozen wave
// entry in api/compare_wave.go behind the untouched compareReadGate,
// and compareWaveTerminal selects serveCompareEnvironmentsRouted.
//
// Flag OFF (default) leaves the route on serveCompareTerminated (the
// core forward, byte for byte) and never touches the library. Flag ON
// never falls back to core for shared-key callers: an unconfigured
// origin, a missing library, or an unready graph or reader pool answers
// the dest local 503 (no Retry-After), closing BOTH the nil-Neo4j panic
// trap and the silent nil-DB inferred->unsupported downgrade trap in
// pinned CompareHandler. Foreign credential classes (non-key Bearer,
// session cookie) keep relaying explicitly through compareReadGate;
// credential-less and junk-cookie callers keep taking dest 401 with
// zero core contact.

// CompareComputeEnvVar is the compare local-compute flag. Read once at
// boot by cmd/eshu-api; unset or any other value keeps the route on its
// core forward. "1" or "true" (trimmed, case-insensitive) switches
// shared-key calls to local computation.
const CompareComputeEnvVar = "ESHU_API_COMPARE_COMPUTE"

// CompareRequestBudget bounds one local compare library call end to
// end. It equals the relay dispatch timeout and stays under the server
// write timeout (45 s).
const CompareRequestBudget = 30 * time.Second

// compareEnvironmentsPath is the frozen Compare wave route path handled
// by this lane.
const compareEnvironmentsPath = "/api/v0/compare/environments"

// compareBudgetRetryAfter is the Retry-After the expiry 503 carries.
const compareBudgetRetryAfter = "1"

// compareBudgetMessage is the fixed expiry message. It names no store,
// driver, or role.
const compareBudgetMessage = "eshu-api: the compare compute library did not answer within the request budget; retry"

// compareLane holds the compare compute lane state on Server. The zero
// value is OFF: the core forward, byte for byte.
type compareLane struct {
	compute    bool
	library    http.Handler
	graphReady bool
	dbReady    bool
	budget     time.Duration
}

// CompareComputeEnabled reports whether ESHU_API_COMPARE_COMPUTE is
// switched on for this process. Default off.
func CompareComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(CompareComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func (s *Server) compareRequestBudget() time.Duration {
	if s.compare.budget > 0 {
		return s.compare.budget
	}
	return CompareRequestBudget
}

// WithCompareCompute switches the compare compute flag on this server
// and returns the server for chaining. Default is off.
func (s *Server) WithCompareCompute(on bool) *Server {
	s.compare.compute = on
	return s
}

// WithCompareLibrary attaches h as the flag-ON library handler for
// POST /api/v0/compare/environments and returns the server for
// chaining. A nil h is the unconfigured lane: flag-ON calls answer the
// local 503 and never forward.
func (s *Server) WithCompareLibrary(h http.Handler) *Server {
	s.compare.library = h
	return s
}

// WithCompareGraphReady reports whether the attached library was built
// over an opened graph source and returns the server for chaining.
// Default is not ready (local 503, preventing the nil-Neo4j panic).
func (s *Server) WithCompareGraphReady(ready bool) *Server {
	s.compare.graphReady = ready
	return s
}

// WithCompareDBReady reports whether the attached library was built
// over a probed compare reader pool and returns the server for
// chaining. Default is not ready (local 503, preventing the silent
// nil-DB inferred->unsupported downgrade).
func (s *Server) WithCompareDBReady(ready bool) *Server {
	s.compare.dbReady = ready
	return s
}

// WithCompareRequestBudget sets the per-call library budget and returns
// the server for chaining. Zero or negative restores
// CompareRequestBudget; tests shorten it.
func (s *Server) WithCompareRequestBudget(d time.Duration) *Server {
	s.compare.budget = d
	return s
}

// serveCompareEnvironmentsRouted is the terminal selected by
// compareWaveTerminal for POST /api/v0/compare/environments. Flag OFF
// delegates directly to serveCompareTerminated; flag ON enters the
// local compute lane with zero core-origin path.
func (s *Server) serveCompareEnvironmentsRouted(w http.ResponseWriter, r *http.Request) {
	if !s.compare.compute {
		s.serveCompareTerminated(w, r)
		return
	}
	s.serveCompareEnvironmentsLocal(w, r)
}

// serveCompareEnvironmentsLocal serves a shared-key call locally.
// Claimed by TestZeroCore_CompareClaim: its call graph reaches zero
// core sinks.
func (s *Server) serveCompareEnvironmentsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCompareEnvironmentsLocalAs(w, r, true)
}

// serveCompareEnvironmentsLocalAs is the testable core of the local
// compare lane. Order mirrors serveCodeownersOwnershipLocalAs:
// unconfigured core origin, compare family authorizer, mandatory
// dual-store readiness gate (library != nil && graphReady && dbReady),
// then the library under the 30 s request budget.
func (s *Server) serveCompareEnvironmentsLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeCompareSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			compareFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	lane := s.compare
	if lane.library == nil || !lane.graphReady || !lane.dbReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: compare compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.compareRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", compareBudgetRetryAfter)
		writeBackendUnavailable(sw, r, compareBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
