// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Service intelligence report local compute (epic #69, issue #280,
// census docs/decisions/services-census.md, binding ruling
// Arbiter-280-Service-Intel-Design): GET
// /api/v0/services/{service_name}/intelligence-report keeps its frozen
// entry in api/leafb_wave.go behind leafbWaveGate and answers locally.
// A missing library or any unready store among the three required
// sources (services DB, supply-chain DB, graph) answers permanent local
// 503 (no Retry-After).

// ServiceIntelligenceReportRequestBudget bounds one local service intelligence
// report library call end to end. It equals dispatchTimeout and
// stays under the server write timeout (45 s).
const ServiceIntelligenceReportRequestBudget = 30 * time.Second

// serviceIntelligenceReportPath is the frozen Leaf B wave path for #280.
const serviceIntelligenceReportPath = "/api/v0/services/{service_name}/intelligence-report"

// serviceIntelligenceReportBudgetRetryAfter is the Retry-After header value
// emitted on request-budget expiry.
const serviceIntelligenceReportBudgetRetryAfter = "1"

// serviceIntelligenceReportBudgetMessage is the fixed expiry message. It names
// no store, driver, or role.
const serviceIntelligenceReportBudgetMessage = "eshu-api: the service intelligence report compute library did not answer within the request budget; retry"

// serviceIntelligenceReportLane holds the #280 compute lane state on Server.
type serviceIntelligenceReportLane struct {
	library            http.Handler
	servicesDBReady    bool
	supplyChainDBReady bool
	graphReady         bool
	budget             time.Duration
}

func (s *Server) serviceIntelligenceReportRequestBudget() time.Duration {
	if s.serviceIntelligenceReport.budget > 0 {
		return s.serviceIntelligenceReport.budget
	}
	return ServiceIntelligenceReportRequestBudget
}

// WithServiceIntelligenceReportLibrary attaches h as the library handler
// for GET /api/v0/services/{service_name}/intelligence-report and
// returns the server for chaining. A nil h is unconfigured: calls answer
// local 503.
func (s *Server) WithServiceIntelligenceReportLibrary(h http.Handler) *Server {
	s.serviceIntelligenceReport.library = h
	return s
}

// WithServiceIntelligenceReportServicesDBReady records whether the attached
// library was built over a probed services reader pool and returns the server
// for chaining. Default is not ready (local 503).
func (s *Server) WithServiceIntelligenceReportServicesDBReady(ready bool) *Server {
	s.serviceIntelligenceReport.servicesDBReady = ready
	return s
}

// WithServiceIntelligenceReportSupplyChainDBReady records whether the attached
// library was built over a probed supply-chain reader pool and returns the
// server for chaining. Default is not ready (local 503).
func (s *Server) WithServiceIntelligenceReportSupplyChainDBReady(ready bool) *Server {
	s.serviceIntelligenceReport.supplyChainDBReady = ready
	return s
}

// WithServiceIntelligenceReportGraphReady records whether the attached library
// was built over an opened graph source and returns the server for chaining.
// Default is not ready (local 503).
func (s *Server) WithServiceIntelligenceReportGraphReady(ready bool) *Server {
	s.serviceIntelligenceReport.graphReady = ready
	return s
}

// WithServiceIntelligenceReportRequestBudget sets the per-call library budget
// and returns the server for chaining. Zero or negative restores
// ServiceIntelligenceReportRequestBudget; tests shorten it.
func (s *Server) WithServiceIntelligenceReportRequestBudget(d time.Duration) *Server {
	s.serviceIntelligenceReport.budget = d
	return s
}

// serveServiceIntelligenceReportRouted routes #280 directly to the local
// compute lane.
func (s *Server) serveServiceIntelligenceReportRouted(w http.ResponseWriter, r *http.Request) {
	s.serveServiceIntelligenceReportLocal(w, r)
}

// serveServiceIntelligenceReportLocal serves a shared-key call locally. Claimed
// by TestZeroCore_ServiceIntelligenceReportClaim: its call graph reaches zero
// core sinks.
func (s *Server) serveServiceIntelligenceReportLocal(w http.ResponseWriter, r *http.Request) {
	s.serveServiceIntelligenceReportLocalAs(w, r, true)
}

// serveServiceIntelligenceReportLocalAs is the testable core of the #280 local
// lane. It applies authorizeLeafBSharedKey (skipped under unifiedAuth, which
// judges locally), confines exact GET/HEAD path matching (returning 404 on
// trailing slash or subtree probes), enforces all three store readiness
// gates (library != nil && servicesDBReady && supplyChainDBReady &&
// graphReady), injects the legacy shared auth context, and executes the
// mounted library handler under the 30 s request budget.
func (s *Server) serveServiceIntelligenceReportLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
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
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	if !serviceIntelligenceReportRequestMatches(r) {
		http.NotFound(sw, r)
		s.fileSupplyChainOutcome(r, sw, time.Since(start))
		return
	}
	lane := s.serviceIntelligenceReport
	if lane.library == nil || !lane.servicesDBReady || !lane.supplyChainDBReady || !lane.graphReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: service intelligence report compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.serviceIntelligenceReportRequestBudget())
	defer cancel()
	localReq := r.WithContext(s.withLegacySharedAuthContext(ctx))
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, localReq)
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", serviceIntelligenceReportBudgetRetryAfter)
		writeBackendUnavailable(sw, r, serviceIntelligenceReportBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}

func serviceIntelligenceReportRequestMatches(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	escaped := r.URL.EscapedPath()
	const prefix = "/api/v0/services/"
	const suffix = "/intelligence-report"
	if !strings.HasPrefix(escaped, prefix) || !strings.HasSuffix(escaped, suffix) {
		return false
	}
	if len(escaped) <= len(prefix)+len(suffix) {
		return false
	}
	seg := escaped[len(prefix) : len(escaped)-len(suffix)]
	return seg != "" && !strings.Contains(seg, "/")
}
