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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Service intelligence report flag-gated local compute (epic #69, issue #280,
// census docs/decisions/services-census.md, binding ruling
// Arbiter-280-Service-Intel-Design): GET
// /api/v0/services/{service_name}/intelligence-report keeps its frozen entry in
// api/leafb_wave.go behind the untouched leafbWaveGate (api/leafb_terminate.go),
// and leafbWaveTerminal (api/wave_compute_terminal.go) dispatches it through
// serveServiceIntelligenceReportRouted.
//
// Flag OFF (default) leaves the route on serveLeafBTerminated (the core
// forward, byte for byte) and opens no store. Flag ON never falls back to core
// for shared-key callers: an unconfigured core origin, a missing library, or
// any unready store among the three required sources (services DB, supply-chain
// DB, graph) answers permanent local 503 (no Retry-After). Foreign credential
// classes (non-key Bearer, session cookie) keep relaying explicitly through
// leafbWaveGate; credential-less and junk-cookie callers keep taking dest 401
// with zero core contact.
//
// This lane uses its own dedicated flag
// ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE and never reuses
// ESHU_API_SERVICES_COMPUTE.

// ServiceIntelligenceReportComputeEnvVar is the dedicated dark compute flag for
// GET /api/v0/services/{service_name}/intelligence-report (#280). Read once at
// boot by cmd/eshu-api; unset or any other value keeps the route on its core
// forward. "1" or "true" (trimmed, case-insensitive) switches shared-key calls
// to local computation.
const ServiceIntelligenceReportComputeEnvVar = "ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE"

// ServiceIntelligenceReportRequestBudget bounds one local service intelligence
// report library call end to end. It equals the relay dispatch timeout and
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
// The zero value is OFF: the core forward, byte for byte.
type serviceIntelligenceReportLane struct {
	compute            bool
	library            http.Handler
	servicesDBReady    bool
	supplyChainDBReady bool
	graphReady         bool
	budget             time.Duration
}

// ServiceIntelligenceReportComputeEnabled reports whether
// ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE is switched on for this process.
// Default off.
func ServiceIntelligenceReportComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(ServiceIntelligenceReportComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func (s *Server) serviceIntelligenceReportRequestBudget() time.Duration {
	if s.serviceIntelligenceReport.budget > 0 {
		return s.serviceIntelligenceReport.budget
	}
	return ServiceIntelligenceReportRequestBudget
}

// WithServiceIntelligenceReportCompute switches the #280 compute flag on this
// server and returns the server for chaining. Default is off.
func (s *Server) WithServiceIntelligenceReportCompute(on bool) *Server {
	s.serviceIntelligenceReport.compute = on
	return s
}

// WithServiceIntelligenceReportLibrary attaches h as the flag-ON library
// handler for GET /api/v0/services/{service_name}/intelligence-report and
// returns the server for chaining. A nil h is unconfigured: flag-ON calls
// answer local 503 and never forward.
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

// serveServiceIntelligenceReportRouted is the flag switch behind leafbWaveGate:
// OFF delegates directly to serveLeafBTerminated (byte for byte); ON enters
// the local compute lane with zero core-origin path.
func (s *Server) serveServiceIntelligenceReportRouted(w http.ResponseWriter, r *http.Request) {
	if s.serviceIntelligenceReport.compute {
		s.serveServiceIntelligenceReportLocal(w, r)
		return
	}
	s.serveLeafBTerminated(w, r)
}

// serveServiceIntelligenceReportLocal serves a shared-key call locally. Claimed
// by TestZeroCore_ServiceIntelligenceReportClaim: its call graph reaches zero
// core sinks.
func (s *Server) serveServiceIntelligenceReportLocal(w http.ResponseWriter, r *http.Request) {
	s.serveServiceIntelligenceReportLocalAs(w, r, true)
}

// serveServiceIntelligenceReportLocalAs is the testable core of the #280 local
// lane. It verifies a configured core origin, applies authorizeLeafBSharedKey,
// confines exact GET/HEAD path matching (returning 404 on trailing slash or
// subtree probes), enforces all three store readiness gates (library != nil &&
// servicesDBReady && supplyChainDBReady && graphReady), injects core's shared
// auth context, and executes the mounted coreserve handler under the 30 s
// request budget.
func (s *Server) serveServiceIntelligenceReportLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeLeafBSharedKey(allScopes) {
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
	localReq := r.WithContext(coreserve.ContextWithSharedAuthContext(ctx))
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
