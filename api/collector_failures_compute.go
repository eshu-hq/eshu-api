// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// Collector-failures query flag-gated local compute (satellite
// eshu-hq/eshu-api#322, epic #69). The route keeps its D3 wave entry
// (api/d3_wave.go) and the wave registration loop (api/router.go); only
// the terminal behind the untouched D3 wave gate changes, through
// d3WaveTerminal (api/d3_wave_terminal.go).
//
// Flag OFF (default) is byte-for-byte today's behavior: the terminal is
// serveD3Terminated, the core forward, and the store is never touched.
// Flag ON serves the shared-key class locally: the pinned apilib
// ServeCollectorFailuresQueryGated over internal/failureread, which wraps
// coreserve's reader. apilib gives core's answer order (nil store 503,
// bad JSON 400, 403 with core's text, field 400, then the store). ON
// never falls back to core (ADR-0002 binary ownership). apilib's {error,
// detail} bodies are core's shape for this route, so the lane writes no
// bytes of its own except the standing unconfigured-origin 503.
//
// Foreign credential classes and the dark N3 session-allow branch still
// reach core through d3ReadGate, exactly as on every sibling lane; the
// census claim covers the shared-key class only.
//
// Named divergences, each pinned by a test and recorded in
// docs/decisions/admin-p0-census.md (#322 block): a standby answers the
// not-configured 503; an enabled instance whose projection is not
// current answers the fixed 500 where core answers 200; the 30 s budget
// answers the fixed 500 on expiry; core's reader sizes the window from
// this pod's clock; relay-path headers are classified in the live proof.

// CollectorFailuresQueryComputeEnvVar is the collector-failures compute
// flag. Read once at boot by cmd/eshu-api; unset or any other value
// keeps the route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local computation.
// Rollback is this one boolean.
const CollectorFailuresQueryComputeEnvVar = "ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE"

// adminCollectorFailuresQueryPath is the route path the D3 wave carries.
const adminCollectorFailuresQueryPath = "/api/v0/admin/collector-failures/query"

// CollectorFailuresRequestBudget bounds one local query end to end. It
// equals the relay dispatch timeout and stays under the server write
// timeout (45 s); an expiry answers the fixed 500.
const CollectorFailuresRequestBudget = 30 * time.Second

// CollectorFailuresQueryComputeEnabled reports whether the
// collector-failures compute flag is on for this process. Default off.
func CollectorFailuresQueryComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(CollectorFailuresQueryComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithCollectorFailuresCompute switches the collector-failures compute
// flag on this server and returns the server for chaining. Default
// (zero value) is off: the core forward, byte for byte.
func (s *Server) WithCollectorFailuresCompute(on bool) *Server {
	s.collectorFailuresCompute = on
	return s
}

// WithCollectorFailureStore attaches store behind the flag-ON lane,
// wrapped in the per-request observer, and returns the server for
// chaining. A nil store leaves the lane unconfigured: flag-ON calls
// answer the apilib not-configured 503 and never forward. Pass a nil
// interface, never a typed-nil store.
func (s *Server) WithCollectorFailureStore(store apilibadmin.CollectorFailureStore) *Server {
	if store == nil {
		s.collectorFailures = nil
		return s
	}
	s.collectorFailures = observedCollectorFailureStore{inner: store}
	return s
}

// serveAdminCollectorFailuresRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two closures
// stay textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveAdminCollectorFailuresRouted(w http.ResponseWriter, r *http.Request) {
	if s.collectorFailuresCompute {
		s.serveAdminCollectorFailuresLocal(w, r)
		return
	}
	s.serveD3Terminated(w, r)
}

// serveAdminCollectorFailuresLocal terminates one shared-key
// collector-failures query locally with zero core contact.
func (s *Server) serveAdminCollectorFailuresLocal(w http.ResponseWriter, r *http.Request) {
	s.serveAdminCollectorFailuresLocalAs(w, r, true)
}

// serveAdminCollectorFailuresLocalAs is the testable core of the local
// lane; allScopes is the resolved caller scope (always true behind the
// wave gate today). Order: unconfigured origin, the family authorizer
// judgment (observed, then handed to apilib as the gate so the 403
// lands where core answers it), the request budget, then the apilib
// handler with the store-error hook. The dispatch outcome is filed from
// the answer actually written.
func (s *Server) serveAdminCollectorFailuresLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	allowed := s.unifiedAuth || authorizeD3SharedKey(allScopes)
	if tel := s.telemetry; tel != nil {
		decision := decisionAllow
		if !allowed {
			decision = decisionDeny
		}
		tel.observeAuthorizer(classifyFamily(r.URL.Path), decision)
	}
	ctx, cancel := context.WithTimeout(r.Context(), CollectorFailuresRequestBudget)
	defer cancel()
	note := &terminalFailureReadNote{}
	sw := &terminalFailureStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		apilibadmin.ServeCollectorFailuresQueryGated(sw, r.WithContext(withTerminalFailureNote(ctx, note)),
			s.collectorFailures, collectorFailuresStoreError,
			func(*http.Request) bool { return allowed })
	})
	elapsed := time.Since(start)
	note.finish(sw.status)
	s.fileTerminalFailureReadOutcome(r, sw.status, elapsed)
	s.telemetry.observeTerminalFailureRead(r, sw, note, terminalFailureOpCollectorFailuresQuery, elapsed)
}

// collectorFailuresStoreError is the lane's store-error hook. A standby
// refusal answers the not-configured 503 through the same apilib handler
// with a nil store (no hand-copied bytes) and claims the answer; every
// other failure is classified on the note and left to apilib's fixed
// 500 or 499.
var collectorFailuresStoreError = terminalFailureStoreErrorHook(func(w http.ResponseWriter, r *http.Request) {
	apilibadmin.ServeCollectorFailuresQueryGated(w, r, nil, nil, nil)
})
