// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-divergence report flag-gated local compute (satellite
// eshu-hq/eshu-api#382, epic #69): the third lane of the divergence
// census, on the pattern the findings lane (#380) proved and the
// code-flow lanes established (api/code_flow_local.go,
// api/code_flow_taint_path_compute.go). The route keeps its wave
// entry (api/code_divergence_wave.go) and the
// registerCodeDivergenceWave loop; only the terminal behind the
// untouched wave gate changes, through codeDivergenceWaveTerminal
// (api/code_divergence_wave_terminal.go), and only for report —
// findings (#380) and investigate (#381) keep the terminated
// forward until their own lanes land.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeDivergenceTerminated, the core forward, and
// the handler is never touched. Flag ON serves the shared-key class
// locally through the divergence local core below: the pinned
// coreserve report mount (MountCodeDivergenceReport over the
// builder's deps, mounted by newCodeDivergenceReportHandler)
// answers in-process with zero core-origin HTTP calls. Byte parity
// comes from running core code: this lane owns no SQL and no
// handler bytes.
//
// The lane degrades exactly as the direct mount does: a nil Neo4j
// degrades the wrapper/outlier graph tracks to counted
// suppressions, a nil Content answers core's own staying 503, and
// a zero GraphBackend resolves to GraphBackendNeo4j. Non-canonical
// selectors resolve through the content catalog on the boot's real
// pool; the scripted lane tests drive canonical ids plus one
// catalog-resolved name leg proving that path.
//
// Named divergences are the flow pilot's, pinned by tests: the
// slash twin gets the library mux's 404, as core's own mux answers
// it; the 30 s budget answers the retryable 503 when the library
// returns without writing after expiry.

// CodeDivergenceReportComputeEnvVar is the report compute flag.
// Read once at boot by cmd/eshu-api; unset or any other value
// keeps the route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation. Rollback is this one boolean.
const CodeDivergenceReportComputeEnvVar = "ESHU_API_CODE_DIVERGENCE_REPORT_COMPUTE"

// codeDivergenceReportLanePath is the route path the wave carries
// for this lane. The wave table is the frozen source.
const codeDivergenceReportLanePath = "/api/v0/code/divergence/report"

// CodeDivergenceReportRequestBudget bounds one local report
// library call end to end; it is the shared code-flow local
// budget, which equals the relay dispatch timeout and stays under
// the server write timeout.
const CodeDivergenceReportRequestBudget = codeFlowLocalBudget

// codeDivergenceReportProfile is the query profile the flag-ON
// lane serves under: local_lightweight, the bounded
// content-backed local tier. Production cannot serve divergence
// at all (the divergence capability ceiling is nil on production,
// so the mount would answer the staying 501), and this lane
// is content-backed with the graph tracks degraded by design —
// exactly the lightweight tier, never authoritative.
const codeDivergenceReportProfile = coreserve.QueryProfile("local_lightweight")

// codeDivergenceReportBudgetMessage is the fixed expiry message.
// It names no store, driver, or role.
const codeDivergenceReportBudgetMessage = "eshu-api: the code-divergence report compute library did not answer within the request budget; retry"

// codeDivergenceReportBudgetRetryAfter is the Retry-After the
// expiry 503 carries.
const codeDivergenceReportBudgetRetryAfter = codeFlowLocalBudgetRetryAfter

// CodeDivergenceReportComputeEnabled reports whether the report
// compute flag is on for this process. Default off.
func CodeDivergenceReportComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeDivergenceReportComputeEnvVar)
}

// WithCodeDivergenceReportCompute switches the report compute
// flag on this server and returns the server for chaining.
// Default (zero value) is off: the core forward, byte for byte.
func (s *Server) WithCodeDivergenceReportCompute(on bool) *Server {
	s.codeDivergenceReportCompute = on
	return s
}

// WithCodeDivergenceReportHandler attaches h as the flag-ON
// local report handler (the coreserve mount the boot builds over
// the graph and content pools) and returns the server for
// chaining. A nil h is the unconfigured lane: flag-ON calls
// answer the lane local 503 and never forward. Pass a nil
// interface, never a typed-nil handler.
func (s *Server) WithCodeDivergenceReportHandler(h http.Handler) *Server {
	s.codeDivergenceReportHandler = h
	return s
}

// newCodeDivergenceReportHandler builds the flag-ON report
// handler over the opened stores: the pinned coreserve report
// mount over exactly CodeDivergenceDeps{GraphBackend, Content,
// Neo4j, Profile}. db is the opened Postgres content pool the
// handler type-asserts to its divergence port through core's own
// content reader — a nil db keeps the reader nil and the mount
// answers core's own staying fail-closed 503 (pass a wrapped *sql.DB
// to add host span emission; the coreserve alias for the store type
// does not exist, so the constructor's return fills the field
// unnamed). graphBackend is the configured graph backend the
// wrapper Cypher builders branch on (zero resolves to
// GraphBackendNeo4j, as on the direct mount). neo4j is the graph
// reader the wrapper/outlier tracks read through — nil degrades
// those tracks to counted suppressions. Profile is the lane's
// local_lightweight tier (production has no divergence ceiling,
// so a zero Profile would mount the staying 501).
func newCodeDivergenceReportHandler(db *sql.DB, graphBackend coreserve.GraphBackend, neo4j coreserve.GraphQuery) (http.Handler, error) {
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDivergenceReport(mux, coreserve.CodeDivergenceDeps{
		GraphBackend: graphBackend,
		Content:      coreserve.NewCodeContentReader(db, nil),
		Neo4j:        neo4j,
		Profile:      codeDivergenceReportProfile,
	}); err != nil {
		return nil, err
	}
	return mux, nil
}

// serveCodeDivergenceReportRouted is the flag switch: OFF serves
// the core forward untouched (findings and investigate always take
// this branch until their own lanes land); ON serves the local
// lane. The two branches stay textually separate so the census can
// certify the ON lane core-free while the OFF lane keeps its
// documented forward.
func (s *Server) serveCodeDivergenceReportRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeDivergenceReportCompute {
		s.serveCodeDivergenceReportLocal(w, r)
		return
	}
	s.serveCodeDivergenceTerminated(w, r)
}

// serveCodeDivergenceReportLocal terminates one shared-key
// report POST locally with zero core contact.
func (s *Server) serveCodeDivergenceReportLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeDivergenceReportLocalAs(w, r, true)
}

// serveCodeDivergenceReportLocalAs is the report spelling of the
// shared local-compute core (api/code_flow_local.go), kept as
// the test seam the deny branch drives. Order mirrors
// serveCodeDivergenceTerminatedAs: unconfigured origin, the family
// authorizer, then the library under the request budget on core's
// shared principal. The dispatch outcome is filed from the answer
// actually written. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the lane local 503 naming
// the unconfigured message, and a handler mounted over a
// literal-nil content store answers core's own store-unavailable
// 503.
func (s *Server) serveCodeDivergenceReportLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeCodeDivergenceSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			codeDivergenceFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	if s.codeDivergenceReportHandler == nil {
		s.fileCodeDivergenceReportLocalOutcome(r, outcomeLocal503, time.Since(start), false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: code-divergence report compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), CodeDivergenceReportRequestBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	s.codeDivergenceReportHandler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeDivergenceReportBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeDivergenceReportBudgetMessage, reasonTimeout)
	}
	s.fileCodeDivergenceReportLocalOutcomeFromWriter(r, sw, time.Since(start))
}

// fileCodeDivergenceReportLocalOutcomeFromWriter files the
// native-lane dispatch outcome from the answer the lane wrote, with
// the local latency: a 503 carrying Retry-After is
// local_retryable_503, any other 503 local_503, and every other
// answer local_ok. No core answered, so the core latency stays
// zero. (The flow lanes share one filing helper in
// api/code_flow_local.go; report keeps its own spelling until the
// three divergence lanes collapse to one, so this lane owns no
// shared file.)
func (s *Server) fileCodeDivergenceReportLocalOutcomeFromWriter(r *http.Request, sw *codeFlowLocalStatusWriter, elapsed time.Duration) {
	outcome, retryAfter := outcomeLocalOK, false
	if sw.status == http.StatusServiceUnavailable {
		outcome = outcomeLocal503
		if sw.retryAfter {
			outcome, retryAfter = outcomeLocalRetryable, true
		}
	}
	s.fileCodeDivergenceReportLocalOutcome(r, outcome, elapsed, retryAfter)
}

// fileCodeDivergenceReportLocalOutcome files one native-lane
// dispatch outcome with the local latency and no core latency.
func (s *Server) fileCodeDivergenceReportLocalOutcome(r *http.Request, outcome string, elapsed time.Duration, retryAfter bool) {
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
