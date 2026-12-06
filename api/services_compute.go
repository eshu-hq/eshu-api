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

// Services flag-gated local compute (epic #69, issues #277
// api-surface/endpoints, #278 context, #279 downstream-consumers, #281
// story; census docs/decisions/services-census.md): the four Wave 1
// entity-wave services routes keep their frozen entries in
// api/entity_wave.go behind the untouched entityReadGate, and
// entityWaveTerminal selects serveServicesRouted for those four paths
// while leaving the other five entityWave rows on serveEntityTerminated.
//
// Flag OFF (default) leaves all four routes on serveEntityTerminated
// (the core forward, byte for byte) and never touches the library. Flag
// ON never falls back to core for shared-key callers: an unconfigured
// origin, a missing library, or an unready graph or reader pool answers
// the dest local 503 (no Retry-After), closing both the nil-Neo4j and
// nil-DB degradation traps. Foreign credential classes (non-key Bearer,
// session cookie) keep relaying explicitly through entityReadGate;
// credential-less and junk-cookie callers keep taking dest 401 with zero
// core contact.
//
// Issue #280 (GET /api/v0/services/{service_name}/intelligence-report)
// routes independently behind ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE
// in api/service_intelligence_compute.go using MountServiceIntelligenceReport
// from coreserve v0.9.3.

// ServicesComputeEnvVar is the services local-compute flag. Read once at
// boot by cmd/eshu-api; unset or any other value keeps all four routes
// on their core forward. "1" or "true" (trimmed, case-insensitive)
// switches shared-key calls to local computation.
const ServicesComputeEnvVar = "ESHU_API_SERVICES_COMPUTE"

// ServicesRequestBudget bounds one local services library call end to
// end. It equals the relay dispatch timeout and stays under the server
// write timeout (45 s).
const ServicesRequestBudget = 30 * time.Second

// The four frozen Entity wave services route paths handled by this lane
// on coreserve v0.9.0.
const (
	serviceContextPath             = "/api/v0/services/{service_name}/context"
	serviceStoryPath               = "/api/v0/services/{service_name}/story"
	serviceAPISurfaceEndpointsPath = "/api/v0/services/{service_name}/api-surface/endpoints"
	serviceDownstreamConsumersPath = "/api/v0/services/{service_name}/downstream-consumers"
)

// servicesBudgetRetryAfter is the Retry-After the expiry 503 carries.
const servicesBudgetRetryAfter = "1"

// servicesBudgetMessage is the fixed expiry message. It names no store,
// driver, or role.
const servicesBudgetMessage = "eshu-api: the services compute library did not answer within the request budget; retry"

// servicesLane holds the services compute lane state on Server. The zero
// value is OFF: the core forward, byte for byte.
type servicesLane struct {
	compute    bool
	library    http.Handler
	graphReady bool
	dbReady    bool
	budget     time.Duration
}

// ServicesComputeEnabled reports whether ESHU_API_SERVICES_COMPUTE is
// switched on for this process. Default off.
func ServicesComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(ServicesComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func (s *Server) servicesRequestBudget() time.Duration {
	if s.services.budget > 0 {
		return s.services.budget
	}
	return ServicesRequestBudget
}

// WithServicesCompute switches the services compute flag on this server
// and returns the server for chaining. Default is off.
func (s *Server) WithServicesCompute(on bool) *Server {
	s.services.compute = on
	return s
}

// WithServicesLibrary attaches h as the flag-ON library handler for the
// four Wave 1 services routes and returns the server for chaining. A nil
// h is the unconfigured lane: flag-ON calls answer the local 503 and
// never forward.
func (s *Server) WithServicesLibrary(h http.Handler) *Server {
	s.services.library = h
	return s
}

// WithServicesGraphReady reports whether the attached library was built
// over an opened graph source and returns the server for chaining.
// Default is not ready (local 503).
func (s *Server) WithServicesGraphReady(ready bool) *Server {
	s.services.graphReady = ready
	return s
}

// WithServicesDBReady reports whether the attached library was built
// over a probed services reader pool and returns the server for
// chaining. Default is not ready (local 503).
func (s *Server) WithServicesDBReady(ready bool) *Server {
	s.services.dbReady = ready
	return s
}

// WithServicesRequestBudget sets the per-call library budget and returns
// the server for chaining. Zero or negative restores
// ServicesRequestBudget; tests shorten it.
func (s *Server) WithServicesRequestBudget(d time.Duration) *Server {
	s.services.budget = d
	return s
}

// serveServicesRouted is the terminal selected by entityWaveTerminal for
// the four Wave 1 services paths. Flag OFF delegates directly to
// serveEntityTerminated; flag ON enters the local compute lane with zero
// core-origin path.
func (s *Server) serveServicesRouted(w http.ResponseWriter, r *http.Request) {
	if !s.services.compute {
		s.serveEntityTerminated(w, r)
		return
	}
	s.serveServicesLocal(w, r)
}

// serveServicesLocal serves a shared-key call locally. Claimed by
// TestZeroCore_ServicesClaim: its call graph reaches zero core sinks.
func (s *Server) serveServicesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveServicesLocalAs(w, r, true)
}

// serveServicesLocalAs is the testable core of the local services lane.
// Order mirrors serveCompareEnvironmentsLocalAs: unconfigured core
// origin, entity family authorizer, mandatory dual-store readiness gate
// (library != nil && graphReady && dbReady), then the library under the
// 30 s request budget.
func (s *Server) serveServicesLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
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
	lane := s.services
	if lane.library == nil || !lane.graphReady || !lane.dbReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: services compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.servicesRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", servicesBudgetRetryAfter)
		writeBackendUnavailable(sw, r, servicesBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
