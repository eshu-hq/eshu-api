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

// Dead-code-investigate flag-gated local compute (satellite
// eshu-hq/eshu-api#379, epic #69): the investigate lane of the
// dead-code census. The investigate route keeps its wave entry
// (api/dead_code_wave.go) and the registerDeadCodeWave loop; only
// the terminal behind the untouched wave gate changes, through
// deadCodeWaveTerminal (api/dead_code_wave_terminal.go): each of
// scan (#377), cross-repo (#378), and investigate (#379) takes its
// own flag switch behind the untouched gate, and only the
// investigate terminal lives in this file.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveDeadCodeTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through this file's local core: the pinned coreserve
// investigate mount (MountCodeDeadCodeInvestigate over
// NewCodeContentReader, built by the boot over the opened content
// pool) answers in-process with zero core-origin HTTP calls. Byte
// parity comes from running core code: this lane owns no SQL and
// no handler bytes.
//
// Named divergences, pinned by tests and recorded in the census:
// only the corpus-wide investigate shape resolves without a
// catalog (Neo4j is nil in the lane deps and the scripted coverage
// reads need the opened pools, so a repo-scoped or name/slug
// selector answers core's own 500 where prod answers 200 — parity
// still holds because the reference runs the same handler); the
// slash twin gets the library mux's 404, as core's own mux answers
// it; the 30 s budget answers the retryable 503 when the library
// returns without writing after expiry.

// DeadCodeInvestigateComputeEnvVar is the dead-code investigate
// compute flag. Read once at boot by cmd/eshu-api; unset or any
// other value keeps the route on its core forward. "1" or "true"
// (trimmed, case-insensitive) switches the shared-key class to
// local computation. Rollback is this one boolean.
const DeadCodeInvestigateComputeEnvVar = CodeDeadCodeInvestigateComputeEnvVar

// deadCodeInvestigateComputePath is the route path the wave
// carries for this lane. The api tests spell the same path through
// deadCodeInvestigatePath; the wave table is the frozen source.
const deadCodeInvestigateComputePath = "/api/v0/code/dead-code/investigate"

// deadCodeInvestigateLocalBudget bounds one local dead-code
// library call end to end. It equals the relay dispatch timeout
// and stays under the server write timeout (45 s).
const deadCodeInvestigateLocalBudget = 30 * time.Second

// deadCodeInvestigateLocalBudgetRetryAfter is the Retry-After the
// expiry 503 carries.
const deadCodeInvestigateLocalBudgetRetryAfter = "1"

// DeadCodeInvestigateRequestBudget bounds one flag-ON investigate
// library call; it is the investigate local budget above.
const DeadCodeInvestigateRequestBudget = deadCodeInvestigateLocalBudget

// deadCodeInvestigateBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const deadCodeInvestigateBudgetMessage = "eshu-api: the dead-code investigate compute library did not answer within the request budget; retry"

// DeadCodeInvestigateComputeEnabled reports whether the
// dead-code investigate compute flag is on for this process.
// Default off.
func DeadCodeInvestigateComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(DeadCodeInvestigateComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithDeadCodeInvestigateCompute switches the investigate compute
// flag on this server and returns the server for chaining. Default
// (zero value) is off: the core forward, byte for byte.
func (s *Server) WithDeadCodeInvestigateCompute(on bool) *Server {
	s.deadCodeInvestigateCompute = on
	return s
}

// WithDeadCodeInvestigateHandler attaches h as the flag-ON local
// handler (the coreserve investigate mount the boot built over the
// content pool) and returns the server for chaining. A nil h is the
// unconfigured lane: flag-ON calls answer the dest local 503 and
// never forward. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithDeadCodeInvestigateHandler(h http.Handler) *Server {
	s.deadCodeInvestigateHandler = h
	return s
}

// serveDeadCodeInvestigateRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the
// ON lane core-free while the OFF lane keeps its documented
// forward.
func (s *Server) serveDeadCodeInvestigateRouted(w http.ResponseWriter, r *http.Request) {
	if s.deadCodeInvestigateCompute {
		s.serveDeadCodeInvestigateLocal(w, r)
		return
	}
	s.serveDeadCodeTerminated(w, r)
}

// serveDeadCodeInvestigateLocal terminates one shared-key
// investigate POST locally with zero core contact.
func (s *Server) serveDeadCodeInvestigateLocal(w http.ResponseWriter, r *http.Request) {
	s.serveDeadCodeInvestigateLocalAs(w, r, true)
}

// serveDeadCodeInvestigateLocalAs is the testable core of the
// investigate local lane; allScopes is the resolved caller scope
// (always true behind the wave gate today), kept as the seam the
// deny branch drives. Order mirrors serveDeadCodeTerminatedAs:
// unconfigured origin, the family authorizer, then the library
// under the request budget on core's shared principal. The
// dispatch outcome is filed from the answer actually written. ON
// never falls back to core (ADR-0002 binary ownership): a missing
// handler answers the dest local 503 naming the unconfigured
// message, and a handler mounted over a failing store answers
// core's own fixed-message error.
func (s *Server) serveDeadCodeInvestigateLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeDeadCodeSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			deadCodeFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	if s.deadCodeInvestigateHandler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: dead-code investigate compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), deadCodeInvestigateLocalBudget)
	defer cancel()
	sw := &deadCodeInvestigateLocalStatusWriter{ResponseWriter: w}
	s.deadCodeInvestigateHandler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", deadCodeInvestigateLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, deadCodeInvestigateBudgetMessage, reasonTimeout)
	}
	s.fileDeadCodeInvestigateLocalOutcome(r, sw, time.Since(start))
}

// fileDeadCodeInvestigateLocalOutcome files the native-lane
// dispatch outcome from the answer the lane wrote, with the local
// latency: a 503 carrying Retry-After is local_retryable_503, any
// other 503 local_503, and every other answer local_ok. No core
// answered, so the core latency stays zero.
func (s *Server) fileDeadCodeInvestigateLocalOutcome(r *http.Request, sw *deadCodeInvestigateLocalStatusWriter, elapsed time.Duration) {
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

// deadCodeInvestigateLocalStatusWriter passes every call straight
// through to the client writer and remembers the first status and
// the Retry-After header the lane writes, without buffering the
// body, so the dispatch outcome files from the real answer.
type deadCodeInvestigateLocalStatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

// WriteHeader records the status and Retry-After, then forwards.
func (w *deadCodeInvestigateLocalStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *deadCodeInvestigateLocalStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *deadCodeInvestigateLocalStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
