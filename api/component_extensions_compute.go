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

// Component extensions flag-gated local compute (epic #69, issues #210
// GET /api/v0/component-extensions and #211
// GET /api/v0/component-extensions/{component_id}/diagnostics): both
// routes keep their frozen Wave-1b entries in api/compext_wave.go behind
// the untouched compextReadGate, and compextWaveTerminal dispatches
// through serveComponentExtensionsRouted.
//
// Flag OFF (default) is byte-for-byte today's behavior: the terminal
// runs serveCompextTerminated (the core forward), and the library is
// never touched. Flag ON serves the shared-key class locally through
// the pinned coreserve library mux (NewCoreServeMux with DB: nil,
// Graph: nil, ComponentHome from ESHU_COMPONENT_HOME, zero
// ComponentPolicy, Profile: production, built by
// cmd/eshu-api/component_extensions_boot.go) with zero core-origin HTTP
// calls, zero PostgreSQL pools, zero Neo4j handles, and zero poolbudget
// cost. ON never falls back to core: an unconfigured origin or missing
// library answers the local 503 (no Retry-After). Foreign credential
// classes (non-key Bearer, session cookie) keep relaying explicitly
// through compextReadGate; credential-less, junk-cookie, and empty-key
// callers keep taking dest 401 with zero core contact.

// ComponentExtensionsComputeEnvVar is the component-extensions local
// compute flag. Read once at boot by cmd/eshu-api; unset or any other
// value keeps both routes on their core forward. "1" or "true"
// (trimmed, case-insensitive) switches the shared-key class to local
// computation. Rollback is unsetting this flag.
const ComponentExtensionsComputeEnvVar = "ESHU_API_COMPONENT_EXTENSIONS_COMPUTE"

// ComponentExtensionsRequestBudget bounds one local component-extensions
// library call end to end. It equals the relay dispatch timeout and
// stays under the server write timeout (45 s).
const ComponentExtensionsRequestBudget = 30 * time.Second

// componentExtensionsBudgetRetryAfter is the Retry-After the expiry 503
// carries.
const componentExtensionsBudgetRetryAfter = "1"

// componentExtensionsBudgetMessage is the fixed expiry message. It names
// no store, filesystem path, driver, or role.
const componentExtensionsBudgetMessage = "eshu-api: the component extensions compute library did not answer within the request budget; retry"

// Closed-table route labels for component-extensions library spans and
// eshu_api_library_panics_total.
const (
	componentExtensionsListPath        = "/api/v0/component-extensions"
	componentExtensionsDiagnosticsPath = "/api/v0/component-extensions/{component_id}/diagnostics"
)

func componentExtensionsPanicRoute(path string) string {
	trimmed := strings.TrimSuffix(path, "/")
	if trimmed == componentExtensionsListPath || trimmed == "/api/v1/component-extensions" {
		return componentExtensionsListPath
	}
	return componentExtensionsDiagnosticsPath
}

// componentExtensionsLane holds the component-extensions compute lane
// state on Server. The zero value is OFF: the core forward, byte for
// byte.
type componentExtensionsLane struct {
	compute bool
	library http.Handler
	budget  time.Duration
}

// ComponentExtensionsComputeEnabled reports whether
// ESHU_API_COMPONENT_EXTENSIONS_COMPUTE is switched on for this process.
// Default off.
func ComponentExtensionsComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(ComponentExtensionsComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func (s *Server) componentExtensionsRequestBudget() time.Duration {
	if s.componentExtensions.budget > 0 {
		return s.componentExtensions.budget
	}
	return ComponentExtensionsRequestBudget
}

// WithComponentExtensionsCompute switches the component-extensions
// compute flag on this server and returns the server for chaining.
// Default is off.
func (s *Server) WithComponentExtensionsCompute(on bool) *Server {
	s.componentExtensions.compute = on
	return s
}

// WithComponentExtensionsLibrary attaches h as the flag-ON library
// handler for the two component-extensions routes and returns the server
// for chaining. A nil h is the unconfigured lane: flag-ON calls answer
// the local 503 and never forward.
func (s *Server) WithComponentExtensionsLibrary(h http.Handler) *Server {
	s.componentExtensions.library = h
	return s
}

// WithComponentExtensionsRequestBudget sets the per-call library budget
// and returns the server for chaining. Zero or negative restores
// ComponentExtensionsRequestBudget; tests shorten it.
func (s *Server) WithComponentExtensionsRequestBudget(d time.Duration) *Server {
	s.componentExtensions.budget = d
	return s
}

// serveComponentExtensionsRouted is the flag switch behind
// compextWaveTerminal: OFF delegates directly to
// serveCompextTerminated; ON enters the local compute lane with zero
// core-origin path. The two branches stay textually separate so the
// zero-core census certifies Server.serveComponentExtensionsLocal
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveComponentExtensionsRouted(w http.ResponseWriter, r *http.Request) {
	if s.componentExtensions.compute {
		s.serveComponentExtensionsLocal(w, r)
		return
	}
	s.serveCompextTerminated(w, r)
}

// serveComponentExtensionsLocal terminates one shared-key
// component-extensions read locally with zero core contact. Claimed by
// TestZeroCore_ComponentExtensionsClaim.
func (s *Server) serveComponentExtensionsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveComponentExtensionsLocalAs(w, r, true)
}

// serveComponentExtensionsLocalAs is the testable core of the local
// component-extensions lane; allScopes is the resolved caller scope
// (always true behind compextReadGate today). Order mirrors
// serveCompextTerminatedAs and sibling local compute lanes: unconfigured
// core origin, family authorizer, nil-library fail-closed 503, then the
// library under the 30 s request budget.
func (s *Server) serveComponentExtensionsLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeCompextSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			compextFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	library := s.componentExtensions.library
	if library == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: component extensions compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.componentExtensionsRequestBudget())
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	route := componentExtensionsPanicRoute(r.URL.Path)
	s.callLibraryWithPanicContainment(ctx, sw, r, route, library)
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", componentExtensionsBudgetRetryAfter)
		writeBackendUnavailable(sw, r, componentExtensionsBudgetMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}
