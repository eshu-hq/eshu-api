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

// Supply-chain suppression flag-gated local compute (epic #69,
// L-SUPPRESS eshu-hq/eshu-api#443, the P6 mutation leaf): the
// operator suppression upsert — the supply-chain family's one true
// mutation (P0 ruling on #443) — served locally behind its own
// flag, per the binding arbiter vehicle ruling recorded on #443.
// The route keeps its native-single registration
// (api/native_singles.go, both spellings, inside RequireAuth ahead
// of the generic proxy); this seam is the terminal switch behind
// that registration.
//
// Flag OFF (default) is byte-for-byte today's behavior:
// suppressionWriteThrough — the AllScopes family authorizer and the
// core write-through — and no writer environment is read, no pool
// opens, no mux builds. Flag ON serves the shared-key class
// locally: a second, suppression-only pinned coreserve library
// mux (NewCoreServeMux over CoreServeDeps with the writer pool as
// DB, built by cmd/eshu-api/supplychain_suppression_boot.go)
// answers in-process with zero core-origin HTTP calls — core's own
// handler and its single-transaction Upsert, no dest-side SQL,
// transaction, dedup, or lock. The read lane's mux, reader pool,
// probe, and flag are untouched; the two muxes share one auth
// chain. ON never falls back to core: a missing or not-write-ready
// library answers the local 503, never the relay and never the
// library's nil-store 500 (the boot builds the writer mux only
// over a probed writer pool).
//
// Auth judgment moves whole into the library on this lane: the
// local branch does NOT pre-forge an allScopes verdict the way the
// read lane's testable cores do. The request reaches the library
// with its credential intact — the native route's RequireAuth gate
// already judged the shared key, and the library's own auth chain
// re-judges it identically — and core's handler itself 403s a
// non-AllScopes or browser-session caller, 400s validation, and
// answers its fixed-body 500 on a store failure after a ready
// boot, all verbatim. Dest files only the dispatch outcome, from
// the status actually written, with the read lane's retryable and
// budget-expiry conventions. The trailing-slash spelling rides
// the same terminal and the library 404s it exactly as core does
// today (pinned by the differential parity suite).

// SupplyChainSuppressionComputeEnvVar is the suppression compute
// flag. Read once at boot by cmd/eshu-api; unset or any other
// value keeps the upsert on its core write-through. "1" or "true"
// (trimmed, case-insensitive) switches the route's shared-key
// class to local computation. It is deliberately not the
// supply-chain read flag: arming a mutation must be a separate,
// conscious switch, and rollback is this one boolean.
const SupplyChainSuppressionComputeEnvVar = "ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE"

// SupplyChainSuppressionComputeEnabled reports whether the
// suppression compute flag is switched on for this process.
// Default off: today's behavior.
func SupplyChainSuppressionComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(SupplyChainSuppressionComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithSupplyChainSuppressionCompute switches the suppression
// compute flag on this server and returns the server for chaining.
// Default (zero value) is off: the core write-through, byte for
// byte.
func (s *Server) WithSupplyChainSuppressionCompute(on bool) *Server {
	s.supplyChainSuppressionCompute = on
	return s
}

// WithSupplyChainSuppressionLibrary attaches h as the flag-ON
// writer library handler for the suppression route and returns the
// server for chaining. A nil h is the unconfigured lane: flag-ON
// calls answer the local 503 and never forward. Tests attach
// fakes.
func (s *Server) WithSupplyChainSuppressionLibrary(h http.Handler) *Server {
	s.supplyChainSuppressionLibrary = h
	return s
}

// WithSupplyChainSuppressionWriteReady reports whether the
// attached writer mux was built over a probed writer pool
// (CoreServeDeps.DB), so the upsert may be handed to it, and
// returns the server for chaining. Default (zero value) is not
// ready: flag-ON calls answer the local 503 before the library is
// touched — handing the request to a mux built without the probed
// writer would leak the library's nil-store 500 where every
// sibling lane answers the not-configured 503.
func (s *Server) WithSupplyChainSuppressionWriteReady(ready bool) *Server {
	s.supplyChainSuppressionWriteReady = ready
	return s
}

// serveSuppressionRouted is the suppression flag switch, the
// terminal both spellings of the native route register: OFF
// serves suppressionWriteThrough untouched; ON serves the local
// lane. The two branches stay textually separate so the census can
// certify the ON lane core-free while the OFF lane keeps its
// documented write-through.
func (s *Server) serveSuppressionRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainSuppressionCompute {
		s.serveSupplyChainSuppressionLocal(w, r)
		return
	}
	s.suppressionWriteThrough(w, r)
}

// serveSupplyChainSuppressionLocal terminates one shared-key
// suppression POST locally with zero core contact. There is no
// allScopes parameter and no dest authorizer call: the credential
// crosses intact and the library's chain plus core's handler make
// the AllScopes/browser-session judgment whole. Order mirrors the
// read lane's local serve: unconfigured origin, write-ready gate,
// then the library under the request budget. The dispatch outcome
// is filed from the answer actually written.
func (s *Server) serveSupplyChainSuppressionLocal(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	library := s.supplyChainSuppressionLibrary
	if library == nil || !s.supplyChainSuppressionWriteReady {
		// The upsert stops here when the boot built no writer mux
		// over a probed writer pool: the local not-configured 503,
		// never the library's nil-store 500 and never a forward.
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: supply-chain compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.supplyChainRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 instead
		// of filing local_ok on an implicit empty 200 — the read
		// lane's expiry shape, through the status writer so the
		// dispatch outcome files from the real answer.
		sw.Header().Set("Retry-After", supplyChainBudgetRetryAfter)
		writeBackendUnavailable(sw, r, supplyChainBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
