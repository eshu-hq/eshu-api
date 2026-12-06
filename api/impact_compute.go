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

// ImpactComputeEnvVar is the impact compute flag. Read once at
// boot by cmd/eshu-api; unset or any other value keeps the family
// on its core forwards. "1" or "true" (trimmed, case-insensitive)
// switches the flipped routes' shared-key class to local
// computation. It is deliberately not the supply-chain flag nor
// the delta-union flag: rollback for the whole family is this one
// boolean, with no data migration.
const ImpactComputeEnvVar = "ESHU_API_IMPACT_COMPUTE"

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

// ImpactComputeEnabled reports whether the impact compute flag is
// switched on for this process. Default off: today's behavior.
func ImpactComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(ImpactComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithImpactCompute switches the impact compute flag on this
// server and returns the server for chaining. Default (zero
// value) is off: the core forward, byte for byte.
func (s *Server) WithImpactCompute(on bool) *Server {
	s.impactCompute = on
	return s
}

// WithImpactLibrary attaches h as the flag-ON library handler for
// the flipped impact routes and returns the server for chaining.
// A nil h is the unconfigured lane: flag-ON calls answer the
// local 503 and never forward. Tests attach fakes.
func (s *Server) WithImpactLibrary(h http.Handler) *Server {
	s.impactLibrary = h
	return s
}

// WithImpactGraphReady reports whether the attached library mux
// was built over an opened graph source (CoreServeDeps.Graph),
// so the graph-only pilot route may be handed to it, and returns
// the server for chaining. Default (zero value) is not ready:
// flag-ON pilot calls answer the local 503 before the library is
// touched — handing the request to a mux whose Graph is nil
// would leak the library's fail-closed shape where every sibling
// lane answers the not-configured 503, and flag ON without graph
// config is the standing missing-piece path (local 503, never
// the relay).
func (s *Server) WithImpactGraphReady(ready bool) *Server {
	s.impactGraphReady = ready
	return s
}

// WithImpactDBReady reports whether the attached library mux
// was built over a probed impact reader pool
// (CoreServeDeps.DB), so the PG-legged flipped routes may be
// handed to it, and returns the server for chaining. Default
// (zero value) is not ready: flag-ON PG-legged calls answer the
// local 503 before the library is touched — handing them to a
// DB-nil mux would leak the library's fail-closed shape where
// every sibling lane answers the not-configured 503 — while
// graph-only routes keep serving from the same mux.
func (s *Server) WithImpactDBReady(ready bool) *Server {
	s.impactDBReady = ready
	return s
}

// impactWaveTerminal picks the terminal behind the impact wave
// gate for one wave entry: blast-radius (#415, the pilot), the
// flipped L4 graph-only leaves (#421, #418, #422, #427, and
// #424 in the bounded-wait followup; see
// api/impact_compute_l4.go), the flipped L5 quartet routes
// (see api/impact_compute_l5.go), the flipped L6
// trace-exposure-path route (see api/impact_compute_l6.go),
// and the flipped L7 dual-pin pair (see
// api/impact_compute_l7.go) take the impact flag switch; every
// other entry keeps the core forward until its leaf flips it
// here (the arbiter rejected a single all-13 switch). The
// selector is the only place a route can reach the local lane,
// so a test over the wave table pins that the mux is handed no
// other route.
func (s *Server) impactWaveTerminal(entry impactRoute) http.HandlerFunc {
	switch entry.Path {
	case impactBlastRadiusPath:
		return s.serveImpactBlastRadiusRouted
	case impactEntityMapPath:
		return s.serveImpactEntityMapRouted
	case impactContractsPath:
		return s.serveImpactContractsRouted
	case impactExplainDependencyPath:
		return s.serveImpactExplainDependencyPathRouted
	case impactTraceResourceToCodePath:
		return s.serveImpactTraceResourceToCodeRouted
	case impactResourceInvestigationPath:
		return s.serveImpactResourceInvestigationRouted
	case impactChangeSurfacePath:
		return s.serveImpactChangeSurfaceRouted
	case impactChangeSurfaceInvestigatePath:
		return s.serveImpactChangeSurfaceInvestigateRouted
	case impactPreChangePath:
		return s.serveImpactPreChangeRouted
	case impactDeveloperChangePlanPath:
		return s.serveImpactDeveloperChangePlanRouted
	case impactTraceExposurePathPath:
		return s.serveImpactTraceExposurePathRouted
	case impactTraceDeploymentChainPath:
		return s.serveImpactTraceDeploymentChainRouted
	case impactDeploymentConfigInfluencePath:
		return s.serveImpactDeploymentConfigInfluenceRouted
	default:
		return s.serveImpactTerminated
	}
}

// serveImpactBlastRadiusRouted is the pilot flag switch: OFF
// serves the core forward untouched; ON serves the local lane.
// The two branches stay textually separate so the census can
// certify the ON lane core-free while the OFF lane keeps its
// documented forward.
func (s *Server) serveImpactBlastRadiusRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactBlastRadiusLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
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
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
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
