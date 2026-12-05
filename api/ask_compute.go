// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"os"
	"strings"
	"time"
)

// Ask flag-gated local compute (epic #69, issue #338, census
// docs/decisions/ask-census.md): POST /api/v0/ask keeps its frozen
// Leaf B wave entry (api/leafb_wave.go) and the Leaf B loop picks its
// terminal through leafbWaveTerminal, behind the untouched
// leafbWaveGate and authG6Seam.
//
// Flag OFF (default) is byte-for-byte today's behavior: the terminal
// runs serveLeafBTerminated, the core forward, and the Ask handler is
// never built or touched. Flag ON serves the shared-key class locally
// through the attached coreserve.BuildAsk handler (built by
// cmd/eshu-api/ask_boot.go) with zero core-origin HTTP calls for the
// Ask route itself, zero direct PostgreSQL handles, zero direct Neo4j
// handles, and zero poolbudget impact. ON never falls back to core: a
// missing handler answers the local 503 (no Retry-After), never the
// relay (ADR-0002 binary ownership). Foreign credential classes
// (scoped tokens, OIDC bearers, browser session cookies) continue to
// relay explicitly through leafbWaveGate.

// AskComputeEnvVar is the Ask local compute flag. Read once at boot by
// cmd/eshu-api; unset or any other value keeps the route on its core
// forward. "1" or "true" (trimmed, case-insensitive) switches the
// shared-key class to local computation. Rollback is this one boolean,
// with no data migration or pool teardown.
const AskComputeEnvVar = "ESHU_API_ASK_COMPUTE"

// askPath is the frozen Leaf B wave path for #338.
const askPath = "/api/v0/ask"

// AskSocketWriteTimeout bounds each socket Write/Flush operation on the
// local Ask lane (matching serverWriteTimeout in cmd/eshu-api/main.go).
// While the Ask engine is executing multi-turn LLM and in-process MCP
// tool calls (which can exceed the global 45 s http.Server.WriteTimeout
// in both SSE and sync JSON modes), the per-request write deadline is
// cleared via http.ResponseController.SetWriteDeadline and re-applied
// around every socket Write/Flush and on handler return so a stalled
// client socket cannot hang a goroutine indefinitely.
const AskSocketWriteTimeout = 45 * time.Second

// askLane is the Ask compute lane state held on the Server. The zero
// value is off: the core forward, byte for byte.
type askLane struct {
	// compute is the flag. Default off.
	compute bool
	// handler is the coreserve.BuildAsk handler behind the flag-ON lane.
	// Attached even when ESHU_ASK_ENABLED is unset/false so the lane
	// serves core's exact default-off 503 JSON byte-identically. Nil is
	// the unconfigured lane: flag-ON calls answer the dest local 503
	// (no Retry-After) and never forward.
	handler http.Handler
	// writeTimeout bounds each socket Write/Flush and final flush. Zero
	// defaults to AskSocketWriteTimeout; tests shorten it.
	writeTimeout time.Duration
}

// AskComputeEnabled reports whether the Ask compute flag is switched on
// for this process. Default off: today's behavior.
func AskComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(AskComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// askWriteTimeout returns the per-write socket deadline applied on the
// Ask local lane: the configured duration, or AskSocketWriteTimeout
// when unset.
func (s *Server) askWriteTimeout() time.Duration {
	if s.ask.writeTimeout > 0 {
		return s.ask.writeTimeout
	}
	return AskSocketWriteTimeout
}

// WithAskCompute switches the Ask compute flag on this server and
// returns the server for chaining. Default (zero value) is off: the
// core forward, byte for byte.
func (s *Server) WithAskCompute(on bool) *Server {
	s.ask.compute = on
	return s
}

// WithAskHandler attaches h as the flag-ON Ask handler for
// POST /api/v0/ask and returns the server for chaining. A nil h is the
// unconfigured lane: flag-ON calls answer the local 503 and never
// forward.
func (s *Server) WithAskHandler(h http.Handler) *Server {
	s.ask.handler = h
	return s
}

// WithAskWriteTimeout sets the bounded socket Write/Flush deadline for
// the Ask local lane and returns the server for chaining. Zero or
// negative restores the AskSocketWriteTimeout default; tests shorten it.
func (s *Server) WithAskWriteTimeout(d time.Duration) *Server {
	s.ask.writeTimeout = d
	return s
}

// serveAskRouted is the flag switch: OFF serves the core forward
// untouched; ON serves the local lane. The two branches stay textually
// separate so the zero-core census certifies Server.serveAskLocal
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveAskRouted(w http.ResponseWriter, r *http.Request) {
	if s.ask.compute {
		s.serveAskLocal(w, r)
		return
	}
	s.serveLeafBTerminated(w, r)
}

// serveAskLocal terminates one shared-key Ask POST locally with zero
// core contact for the Ask route itself.
func (s *Server) serveAskLocal(w http.ResponseWriter, r *http.Request) {
	s.serveAskLocalAs(w, r, true)
}

// serveAskLocalAs is the testable core of the Ask local lane; allScopes
// is the resolved caller scope (always true behind the wave gate
// today). Order mirrors serveLeafBTerminatedAs and sibling local
// compute lanes: unconfigured origin, family authorizer, nil handler,
// then the Ask handler with per-request write deadline management.
func (s *Server) serveAskLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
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
	handler := s.ask.handler
	if handler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: ask compute is not configured")
		return
	}
	sw := newAskStatusWriter(w, s.askWriteTimeout())
	// Clear the global http.Server.WriteTimeout while the Ask engine
	// runs multi-turn LLM and in-process tool calls (for both SSE and
	// sync JSON modes). Defer restoring a bounded write deadline so
	// net/http's final response flush after handler return cannot hang
	// on a stalled client socket.
	sw.clearWriteDeadline()
	defer sw.setBoundedWriteDeadline()
	handler.ServeHTTP(sw, r)
	s.fileAskOutcome(r, sw, time.Since(start))
}

// fileAskOutcome files the native-lane dispatch outcome from the answer
// the Ask handler actually wrote, with local latency and zero core
// latency.
func (s *Server) fileAskOutcome(r *http.Request, sw *askStatusWriter, elapsed time.Duration) {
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

// askStatusWriter passes every write and flush straight through to the
// underlying client writer, records the first status and Retry-After
// header for dispatch telemetry, implements both http.Flusher (required
// by core's handleAskSSE) and Unwrap() http.ResponseWriter (required by
// http.ResponseController), and bounds each socket Write/Flush with
// writeTimeout while keeping the deadline cleared between chunks.
type askStatusWriter struct {
	http.ResponseWriter
	rc           *http.ResponseController
	writeTimeout time.Duration
	status       int
	retryAfter   bool
}

func newAskStatusWriter(w http.ResponseWriter, writeTimeout time.Duration) *askStatusWriter {
	return &askStatusWriter{
		ResponseWriter: w,
		rc:             http.NewResponseController(w),
		writeTimeout:   writeTimeout,
	}
}

func (w *askStatusWriter) clearWriteDeadline() {
	_ = w.rc.SetWriteDeadline(time.Time{})
}

func (w *askStatusWriter) setBoundedWriteDeadline() {
	_ = w.rc.SetWriteDeadline(time.Now().Add(w.writeTimeout))
}

// WriteHeader records the first status and Retry-After, then forwards.
func (w *askStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, applies a bounded
// write deadline for the socket write, and clears it afterward so
// subsequent multi-turn LLM work is not cut by the socket deadline.
func (w *askStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.setBoundedWriteDeadline()
	n, err := w.ResponseWriter.Write(b)
	w.clearWriteDeadline()
	return n, err
}

// Flush implements http.Flusher, required by core's handleAskSSE
// (which otherwise answers 500 errSSEFlushUnsupported). Bounds the
// socket flush with writeTimeout and clears the deadline afterward so
// subsequent SSE turns are not cut by the socket deadline.
func (w *askStatusWriter) Flush() {
	w.setBoundedWriteDeadline()
	_ = w.rc.Flush()
	w.clearWriteDeadline()
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (w *askStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
