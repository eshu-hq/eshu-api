// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"os"
	"strings"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// Delta-union completeness flag-gated local compute (satellite
// eshu-hq/eshu-api#169, phase R2b, epic #69). The route keeps its D3
// trio wave entry (api/d3trio_wave.go) and the trio registration loop
// (api/router.go); only the terminal behind the untouched D3 wave gate
// changes, through d3TrioTerminal.
//
// Flag OFF (default) is byte-for-byte today's behavior: the terminal
// is serveD3Terminated, the core forward. Flag ON serves the
// shared-key class locally: the pinned apilib ServeDeltaUnionCompleteness
// over the deltaUnionGuard decorator (admission, 30 s budget,
// observation) around the apilib checker that cmd/eshu-api composes
// from the internal/adminread PG reader and the internal/graphread
// Neo4j runner. ON never falls back to core (ADR-0002 binary
// ownership): a missing store answers the core-shaped unconfigured
// 503, a failure answers its verdict locally.
//
// Foreign credential classes and the dark N3 session-allow branch
// still reach core through d3ReadGate, exactly as on every sibling
// lane; the census claims cover the shared-key class only.
//
// Response shapes: the apilib handler answers success and the graph
// verdicts with core parity; its non-verdict bodies use
// {error,detail} where core uses {status,detail} (eshu-hq/eshu#11733).
// The lane closes that gap dest-side: the nil-store 503 and the scope
// validation run here with core bytes before the apilib handler, and
// the always-claiming deltaUnionStoreError hook answers every store
// failure (api/delta_union_verdict.go). Named divergences that remain
// are recorded in docs/decisions/admin-p0-census.md (#169).

// DeltaUnionComputeEnvVar is the delta-union compute flag. Read once at
// boot by cmd/eshu-api; unset or any other value keeps the route on its
// core forward. "1" or "true" (trimmed, case-insensitive) switches the
// shared-key class to local computation. It is deliberately not the
// G1-G7 auth compute flag, and a mounted graph credential is not
// consent: rollback is this one boolean.
const DeltaUnionComputeEnvVar = "ESHU_API_DELTA_UNION_COMPUTE"

// adminDeltaUnionPath is the route path the trio wave carries.
const adminDeltaUnionPath = "/api/v0/admin/delta-union/completeness"

// deltaUnionMaxScopes mirrors the core and apilib 500-scope cap.
const deltaUnionMaxScopes = 500

// DeltaUnionComputeEnabled reports whether the delta-union compute flag
// is switched on for this process. Default off: today's behavior.
func DeltaUnionComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(DeltaUnionComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithDeltaUnionCompute switches the delta-union compute flag on this
// server and returns the server for chaining. Default (zero value) is
// off: the core forward, byte for byte.
func (s *Server) WithDeltaUnionCompute(on bool) *Server {
	s.deltaUnionCompute = on
	return s
}

// WithDeltaUnionStore attaches store behind the flag-ON lane, wrapped in
// the admission, budget, and observation decorator, and returns the
// server for chaining. admission is the per-replica in-flight check cap;
// zero or less selects DefaultDeltaUnionAdmission. A nil store leaves
// the lane unconfigured: flag-ON calls answer the core-shaped 503 and
// never forward.
func (s *Server) WithDeltaUnionStore(store apilibadmin.DeltaUnionStore, admission int) *Server {
	if store == nil {
		s.deltaUnion = nil
		return s
	}
	s.deltaUnion = newDeltaUnionGuard(store, admission)
	return s
}

// d3TrioTerminal picks the terminal behind the D3 wave gate for one
// trio entry: the delta-union route takes the flag switch, any other
// entry keeps the core forward.
func (s *Server) d3TrioTerminal(entry d3TrioRoute) http.HandlerFunc {
	if entry.Path == adminDeltaUnionPath {
		return s.serveAdminDeltaUnionRouted
	}
	return s.serveD3Terminated
}

// serveAdminDeltaUnionRouted is the flag switch: OFF serves the core
// forward untouched; ON serves the local lane. The two closures stay
// textually separate so the census can certify the ON lane core-free
// while the OFF lane keeps its documented forward.
func (s *Server) serveAdminDeltaUnionRouted(w http.ResponseWriter, r *http.Request) {
	if s.deltaUnionCompute {
		s.serveAdminDeltaUnionLocal(w, r)
		return
	}
	s.serveD3Terminated(w, r)
}

// serveAdminDeltaUnionLocal terminates one shared-key completeness GET
// locally with zero core contact.
func (s *Server) serveAdminDeltaUnionLocal(w http.ResponseWriter, r *http.Request) {
	s.serveAdminDeltaUnionLocalAs(w, r, true)
}

// serveAdminDeltaUnionLocalAs is the testable core of the local lane;
// allScopes is the resolved caller scope (always true behind the wave
// gate today). Order: unconfigured origin, family authorizer, nil
// store, dest-side scope validation with core bytes, then the apilib
// handler with the always-claiming hook. The dispatch outcome is filed
// from the answer actually written.
func (s *Server) serveAdminDeltaUnionLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeD3SharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			d3FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	sw := &deltaUnionStatusWriter{ResponseWriter: w}
	note := &deltaUnionNote{}
	scopeCount := deltaUnionScopeCount(r)
	switch {
	case s.deltaUnion == nil:
		note.fail(deltaUnionResultUnconfigured, deltaUnionStageValidate, "store_unset")
		writeDeltaUnionUnconfigured(sw)
	case scopeCount == 0:
		note.fail(deltaUnionResultBadRequest, deltaUnionStageValidate, "scope_required")
		writeDeltaUnionStatusDetail(sw, http.StatusBadRequest, deltaUnionScopeRequiredDetail)
	case scopeCount > deltaUnionMaxScopes:
		note.fail(deltaUnionResultCap, deltaUnionStageValidate, "scope_cap")
		writeDeltaUnionStatusDetail(sw, http.StatusInternalServerError, (&apilibadmin.DeltaUnionCapError{
			Count: scopeCount, Limit: deltaUnionMaxScopes, Unit: "scopes",
		}).Error())
	default:
		apilibadmin.ServeDeltaUnionCompleteness(sw, r.WithContext(withDeltaUnionNote(r.Context(), note)), s.deltaUnion, deltaUnionStoreError)
	}
	elapsed := time.Since(start)
	s.fileDeltaUnionOutcome(r, sw, elapsed)
	s.telemetry.observeDeltaUnionCheck(r, sw, note, scopeCount, elapsed)
}

// fileDeltaUnionOutcome files the native-lane dispatch outcome from the
// answer the lane wrote, with the local latency: a 503 carrying
// Retry-After is local_retryable_503, any other 503 local_503, and
// every other answer local_ok. No core answered, so the core latency
// stays zero.
func (s *Server) fileDeltaUnionOutcome(r *http.Request, sw *deltaUnionStatusWriter, elapsed time.Duration) {
	outcome, retryAfter := outcomeLocalOK, false
	if sw.status == http.StatusServiceUnavailable {
		outcome = outcomeLocal503
		if sw.retryAfter {
			outcome, retryAfter = outcomeLocalRetryable, true
		}
	}
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.localLatency = elapsed
		rec.retryAfter = retryAfter
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), viaNative, outcome, 0)
	}
}

// deltaUnionScopeCount counts the non-blank ?scope= values, the same
// count the core checker caps.
func deltaUnionScopeCount(r *http.Request) int {
	count := 0
	for _, scope := range r.URL.Query()["scope"] {
		if strings.TrimSpace(scope) != "" {
			count++
		}
	}
	return count
}
