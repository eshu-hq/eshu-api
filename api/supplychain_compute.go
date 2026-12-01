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

// Supply-chain flag-gated local compute, L-SCAN pilot
// (eshu-hq/eshu-api#311, epic #69). This file is the family seam the
// later supply-chain leaves (#295-#310) extend; this leaf wires only
// the vulnerability-scanner contract route. The route keeps its D6
// wave entry (api/d6_wave.go) and the registerD6Wave loop picks its
// terminal through d6WaveTerminal, behind the untouched D6 wave
// gate — the delta-union shape (api/delta_union_compute.go).
//
// Flag OFF (default) is byte-for-byte today's behavior: the terminal
// is serveD6Terminated, the core forward, and the library is never
// touched. Flag ON serves the shared-key class locally: the pinned
// coreserve library mux (NewCoreServeMux over CoreServeDeps, built
// by cmd/eshu-api/supplychain_boot.go) answers in-process with zero
// core-origin HTTP calls — one extracted implementation, no fork of
// the handler or its static payload (ADR-0002 section 2). ON never
// falls back to core: a missing library answers the local 503, never
// the relay (ADR-0002 binary ownership).
//
// The scanner-contract handler is static (no store port;
// contracts/upstream/supply-chain-read-wire-shapes.txt), settled
// empirically against coreserve v0.4.1: CoreServeDeps{APIKey,
// AuthEnforcementConfigured} with DB nil answers the route
// correctly, so this leaf needs no reader pool. Empty deps would
// answer anonymously (the library's dev mode), so the boot attaches
// a mux only with an enforcement source. The request reaches the
// library with its credential intact — the D6 gate already judged
// the shared key, and the library's own auth chain re-judges it
// identically, the way the auth-G6 lanes hand requests to their
// muxes (serveAuthLibraryLocal).
//
// Foreign credential classes still reach core through d6ReadGate,
// exactly as on every sibling lane; the census claim covers the
// shared-key class only. The trailing-slash spelling rides the same
// terminal and the library 404s it exactly as core does today
// (pinned by the differential parity suite).

// SupplyChainComputeEnvVar is the supply-chain compute flag. Read
// once at boot by cmd/eshu-api; unset or any other value keeps the
// family on its core forwards. "1" or "true" (trimmed,
// case-insensitive) switches the wired routes' shared-key class to
// local computation. It is deliberately not the G1-G7 auth compute
// flag nor the delta-union flag: rollback is this one boolean.
const SupplyChainComputeEnvVar = "ESHU_API_SUPPLY_CHAIN_COMPUTE"

// supplyChainScannerContractPath is the route path the D6 wave
// carries for the L-SCAN pilot (#311).
const supplyChainScannerContractPath = "/api/v0/supply-chain/vulnerability-scanner/contract"

// SupplyChainRequestBudget bounds one local supply-chain library
// call end to end. It equals the relay dispatch timeout and stays
// under the server write timeout (45 s), the delta-union choice.
const SupplyChainRequestBudget = 30 * time.Second

// supplyChainBudgetRetryAfter is the Retry-After the expiry 503 carries.
const supplyChainBudgetRetryAfter = "1"

// supplyChainBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const supplyChainBudgetMessage = "eshu-api: the supply-chain compute library did not answer within the request budget; retry"

// supplyChainRequestBudget is the budget this server applies: the
// configured field, or SupplyChainRequestBudget when it is unset.
func (s *Server) supplyChainRequestBudget() time.Duration {
	if s.supplyChainBudget > 0 {
		return s.supplyChainBudget
	}
	return SupplyChainRequestBudget
}

// SupplyChainComputeEnabled reports whether the supply-chain compute
// flag is switched on for this process. Default off: today's
// behavior.
func SupplyChainComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(SupplyChainComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithSupplyChainCompute switches the supply-chain compute flag on
// this server and returns the server for chaining. Default (zero
// value) is off: the core forward, byte for byte.
func (s *Server) WithSupplyChainCompute(on bool) *Server {
	s.supplyChainCompute = on
	return s
}

// WithSupplyChainLibrary attaches h as the flag-ON library handler
// for the wired supply-chain routes and returns the server for
// chaining. A nil h is the unconfigured lane: flag-ON calls answer
// the local 503 and never forward. Tests attach fakes.
func (s *Server) WithSupplyChainLibrary(h http.Handler) *Server {
	s.supplyChainLibrary = h
	return s
}

// d6WaveTerminal picks the terminal behind the D6 wave gate for one
// wave entry: the scanner-contract route takes the supply-chain
// flag switch, any other entry keeps the core forward. The later
// supply-chain leaves add their entries here.
func (s *Server) d6WaveTerminal(entry d6Route) http.HandlerFunc {
	if entry.Path == supplyChainScannerContractPath {
		return s.serveSupplyChainScannerRouted
	}
	return s.serveD6Terminated
}

// serveSupplyChainScannerRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the ON
// lane core-free while the OFF lane keeps its documented forward.
func (s *Server) serveSupplyChainScannerRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainCompute {
		s.serveSupplyChainScannerLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveSupplyChainScannerLocal terminates one shared-key
// scanner-contract GET locally with zero core contact.
func (s *Server) serveSupplyChainScannerLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainScannerLocalAs(w, r, true)
}

// serveSupplyChainScannerLocalAs is the testable core of the local
// lane; allScopes is the resolved caller scope (always true behind
// the wave gate today). Order mirrors serveD6TerminatedAs:
// unconfigured origin, family authorizer, then the library under
// the request budget. The dispatch outcome is filed from the answer
// actually written.
func (s *Server) serveSupplyChainScannerLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeD6SharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			d6FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	library := s.supplyChainLibrary
	if library == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: supply-chain compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.supplyChainRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	library.ServeHTTP(sw, r.WithContext(ctx))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the auth
		// read lane's answerIfExpired shape) instead of filing
		// local_ok on an implicit empty 200. A canceled caller is
		// not an expiry, so a no-write return under a live budget
		// keeps today's pass-through. The answer goes through the
		// status writer so the dispatch outcome files from the real
		// answer, the delta-union shape.
		sw.Header().Set("Retry-After", supplyChainBudgetRetryAfter)
		writeBackendUnavailable(sw, r, supplyChainBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}

// fileSupplyChainOutcome files the native-lane dispatch outcome
// from the answer the lane wrote, with the local latency: a 503
// carrying Retry-After is local_retryable_503, any other 503
// local_503, and every other answer local_ok. No core answered, so
// the core latency stays zero. No failure reason is filed: the
// delta-union read lane shape, not the auth lane's timeout line.
func (s *Server) fileSupplyChainOutcome(r *http.Request, sw *supplyChainStatusWriter, elapsed time.Duration) {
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

// supplyChainStatusWriter passes every call straight through to the
// client writer and remembers the first status and the Retry-After
// header the lane writes, without buffering the body, so the
// dispatch outcome files from the real answer.
type supplyChainStatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

// WriteHeader records the status and Retry-After, then forwards.
func (w *supplyChainStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *supplyChainStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *supplyChainStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
