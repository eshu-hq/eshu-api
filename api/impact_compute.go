// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Impact flag-gated local compute (epic #69, census
// docs/decisions/impact-census.md; L3 vehicle, #415 pilot): the 13
// W5 impact POSTs keep their wave entries (api/impact_wave.go) and
// the registerImpactWave loop picks their terminals through
// impactWaveTerminal, behind the untouched impactReadGate — the
// supply-chain shape (api/supplychain_compute.go).
//
// Flag OFF (default) is byte-for-byte today's behavior: every
// terminal is serveImpactTerminated, the core forward, and the
// library is never touched. Flag ON serves the shared-key class
// locally for the routes the selector has flipped: the pinned
// coreserve library mux (NewCoreServeMux over CoreServeDeps with
// the graphread QueryRunner as Graph, built by
// cmd/eshu-api/impact_boot.go) answers in-process with zero
// core-origin HTTP calls — one extracted implementation, no fork
// of the handlers or their payloads (ADR-0002 section 2). ON
// never falls back to core: a missing library or an unready graph
// answers the local 503, never the relay (ADR-0002 binary
// ownership). Each leaf flips only its named routes in the
// selector; the routes still forwarding behind the same flag are
// untouched.
//
// Readiness splits by store class from the first vehicle (arbiter
// ruling Q2.2): a graph-only route is handed to the mux iff the
// mux built and the graph source opened (WithImpactGraphReady,
// mirroring serveSupplyChainLocalAs with needsStore=false).
// PG-legged routes additionally require the db-ready gate
// (WithImpactDBReady): from L5-head the mux's DB is the probed
// impact reader pool (internal/impactread) when one is
// configured, nil otherwise, and a PG-legged route stops on the
// local 503 while the reader is unready. GovernanceAudit
// stays nil in the impact boot: the local lane appends no
// read-authz audit rows. Foreign credential classes still reach
// core through impactReadGate, exactly as on every sibling lane;
// the census claim covers the shared-key class only. The
// trailing-slash spellings ride the same terminals and the
// library 404s them exactly as core does today (pinned by the
// differential parity suites).

// impactBlastRadiusPath is the pilot route (#415): the first
// selector entry to flip local. Later leaves add their paths.
const impactBlastRadiusPath = "/api/v0/impact/blast-radius"

// ImpactRequestBudget bounds one local impact library call end
// to end. It equals the relay dispatch timeout and stays under
// the server write timeout (45 s), the delta-union and
// supply-chain choice; each graph statement inside it carries
// its own 10 s bound (graphread ReadTimeout).
const ImpactRequestBudget = 30 * time.Second

// impactBudgetRetryAfter is the Retry-After the expiry 503 carries.
const impactBudgetRetryAfter = "1"

// impactBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const impactBudgetMessage = "eshu-api: the impact compute library did not answer within the request budget; retry"

// impactRequestBudget is the budget this server applies: the
// configured field, or ImpactRequestBudget when it is unset.
func (s *Server) impactRequestBudget() time.Duration {
	if s.impactBudget > 0 {
		return s.impactBudget
	}
	return ImpactRequestBudget
}

// WithImpactLibrary attaches h as the library handler for the
// impact routes and returns the server for chaining. A nil h is
// the unconfigured lane: calls answer the local 503. Tests attach
// fakes.
func (s *Server) WithImpactLibrary(h http.Handler) *Server {
	s.impactLibrary = h
	return s
}

// WithImpactGraphReady reports whether the attached library mux
// was built over an opened graph source (CoreServeDeps.Graph),
// so graph-only routes may be handed to it, and returns the
// server for chaining. Default (zero value) is not ready: calls
// answer the local 503 before the library is touched.
func (s *Server) WithImpactGraphReady(ready bool) *Server {
	s.impactGraphReady = ready
	return s
}

// WithImpactDBReady reports whether the attached library mux
// was built over a probed impact reader pool (CoreServeDeps.DB),
// so PG-legged routes may be handed to it, and returns the
// server for chaining. Default (zero value) is not ready:
// PG-legged calls answer the local 503 before the library is
// touched while graph-only routes keep serving from the same mux.
func (s *Server) WithImpactDBReady(ready bool) *Server {
	s.impactDBReady = ready
	return s
}

// impactWaveTerminal picks the terminal behind the impact wave
// gate for one wave entry.
func (s *Server) impactWaveTerminal(entry impactRoute) http.HandlerFunc {
	switch entry.Path {
	case impactBlastRadiusPath:
		return s.serveImpactBlastRadiusLocal
	case impactEntityMapPath:
		return s.serveImpactEntityMapLocal
	case impactContractsPath:
		return s.serveImpactContractsLocal
	case impactExplainDependencyPath:
		return s.serveImpactExplainDependencyPathLocal
	case impactTraceResourceToCodePath:
		return s.serveImpactTraceResourceToCodeLocal
	case impactResourceInvestigationPath:
		return s.serveImpactResourceInvestigationLocal
	case impactChangeSurfacePath:
		return s.serveImpactChangeSurfaceLocal
	case impactChangeSurfaceInvestigatePath:
		return s.serveImpactChangeSurfaceInvestigateLocal
	case impactPreChangePath:
		return s.serveImpactPreChangeLocal
	case impactDeveloperChangePlanPath:
		return s.serveImpactDeveloperChangePlanLocal
	case impactTraceExposurePathPath:
		return s.serveImpactTraceExposurePathLocal
	case impactTraceDeploymentChainPath:
		return s.serveImpactTraceDeploymentChainLocal
	case impactDeploymentConfigInfluencePath:
		return s.serveImpactDeploymentConfigInfluenceLocal
	default:
		return s.serveImpactTerminated
	}
}

// serveImpactBlastRadiusLocal terminates one shared-key
// blast-radius POST locally with zero core contact.
func (s *Server) serveImpactBlastRadiusLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

// serveImpactLocalAs is the testable core of the local lane;
// allScopes is the resolved caller scope (always true behind the
// wave gate today) and needsDB splits the PG-legged routes from
// the graph-only ones. Order mirrors serveImpactTerminatedAs and
// serveSupplyChainLocalAs: unconfigured origin, family
// authorizer, then the library under the request budget —
// reached only when the boot reported the graph ready, and on a
// PG-legged route only when it also reported the impact reader
// ready. The dispatch outcome is filed from the answer
// actually written.
func (s *Server) serveImpactLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, needsDB bool) {
	start := time.Now()
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeImpactSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			impactFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	library := s.impactLibrary
	if library == nil || !s.impactGraphReady || (needsDB && !s.impactDBReady) {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: impact compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.impactRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 instead
		// of filing local_ok on an implicit empty 200 — the
		// supply-chain lane's expiry shape, through the status
		// writer so the dispatch outcome files from the real
		// answer.
		sw.Header().Set("Retry-After", impactBudgetRetryAfter)
		writeBackendUnavailable(sw, r, impactBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
