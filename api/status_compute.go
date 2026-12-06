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

// Status flag-gated local compute (epic #69): the #289 pilot wires
// the ingesters list (GET /api/v0/status/ingesters and its
// /api/v0/ingesters alias) on the shared seam the later status
// leaves extend; the census is docs/decisions/status-read-census.md.
// The routes keep their D6 wave entries (api/d6_wave.go) and the
// registerD6Wave loop picks their terminals through d6WaveTerminal,
// behind the untouched D6 wave gate — the supply-chain shape
// (api/supplychain_compute.go). The W8a status routes pick theirs
// through w8aWaveTerminal below: #286 governance flips there
// (api/status_governance_compute.go), #287 hosted-readiness flips
// there in PR5 (api/status_graph_compute.go), and #282
// answer-narration flips there (api/status_answer_narration_compute.go),
// all judged by the W8a authorizer through the generalized core below.
//
// Flag OFF (default) is byte-for-byte today's behavior: the terminal
// is serveD6Terminated, the core forward, and the library is never
// touched. Flag ON serves the shared-key class locally: the pinned
// coreserve library mux (NewCoreServeMux over CoreServeDeps, built
// by cmd/eshu-api/status_boot.go) answers in-process with zero
// core-origin HTTP calls — one extracted implementation, no fork of
// the handlers or their payloads (ADR-0002 section 2). ON never
// falls back to core: a missing library answers the local 503, never
// the relay (ADR-0002 binary ownership).
//
// The ingesters list handler is static plus optional enrichment
// (internal/query/status.go listIngesters at the pinned parent): a
// mux built with DB nil answers the static list correctly, and a
// store-backed mux enriches it from the filtered snapshot read. So
// the seam splits the wired routes by store need: the boot builds
// ONE mux (DB = the probed statusread reader pool when one is
// configured, nil otherwise) and reports it through
// WithStatusStoreReady; flag-ON store-backed calls reach the
// library only when the store is ready, and otherwise answer the
// lane's local 503 before the library is touched — settled
// empirically against coreserve v0.6.2, a DB-nil mux answers the
// store-backed status routes with the library's own read-failed
// 500, not the dest lanes' not-configured 503 (see the census and
// api/status_ingesters_parity_test.go). In this PR needsStore is
// false ONLY for the ingesters list; every later leaf wires true.
// Empty deps would answer anonymously (the library's dev mode), so
// the boot attaches a mux only with an enforcement source. The
// request reaches the library with its credential intact — the D6
// gate already judged the shared key, and the library's own auth
// chain re-judges it identically, as on the supply-chain lane.
//
// Foreign credential classes still reach core through d6ReadGate,
// exactly as on every sibling lane; the census claim covers the
// shared-key class only. The trailing-slash spellings ride the same
// terminals and the library 404s them exactly as core does today
// (pinned by the differential parity suites).

// StatusComputeEnvVar is the status compute flag. Read once at boot
// by cmd/eshu-api; unset or any other value keeps the family on its
// core forwards. "1" or "true" (trimmed, case-insensitive) switches
// the wired routes' shared-key class to local computation. It is
// deliberately not the supply-chain compute flag: rollback is this
// one boolean.
const StatusComputeEnvVar = "ESHU_API_STATUS_COMPUTE"

// Ingesters list route paths the D6 wave carries for the #289 pilot.
const (
	statusIngestersPath      = "/api/v0/status/ingesters"
	statusIngestersAliasPath = "/api/v0/ingesters"
)

// StatusRequestBudget bounds one local status library call end to
// end. It equals the relay dispatch timeout and stays under the
// server write timeout (45 s), the supply-chain choice.
const StatusRequestBudget = 30 * time.Second

// statusBudgetRetryAfter is the Retry-After the expiry 503 carries.
const statusBudgetRetryAfter = "1"

// statusBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const statusBudgetMessage = "eshu-api: the status compute library did not answer within the request budget; retry"

// statusRequestBudget is the budget this server applies: the
// configured field, or StatusRequestBudget when it is unset.
func (s *Server) statusRequestBudget() time.Duration {
	if s.statusBudget > 0 {
		return s.statusBudget
	}
	return StatusRequestBudget
}

// StatusComputeEnabled reports whether the status compute flag is
// switched on for this process. Default off: today's behavior.
func StatusComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(StatusComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithStatusCompute switches the status compute flag on this server
// and returns the server for chaining. Default (zero value) is off:
// the core forward, byte for byte.
func (s *Server) WithStatusCompute(on bool) *Server {
	s.statusCompute = on
	return s
}

// WithStatusLibrary attaches h as the flag-ON library handler for
// the wired status routes and returns the server for chaining. A
// nil h is the unconfigured lane: flag-ON calls answer the local
// 503 and never forward. Tests attach fakes.
func (s *Server) WithStatusLibrary(h http.Handler) *Server {
	s.statusLibrary = h
	return s
}

// WithStatusStoreReady reports whether the attached library mux was
// built over a probed reader pool (CoreServeDeps.DB), so
// store-backed routes may be handed to it, and returns the server
// for chaining. Default (zero value) is not ready: flag-ON
// store-backed calls answer the local 503 before the library is
// touched — a DB-nil mux would answer them with the library's own
// read-failed 500 — while the static ingesters list keeps serving
// from the same mux.
func (s *Server) WithStatusStoreReady(ready bool) *Server {
	s.statusStoreReady = ready
	return s
}

// WithStatusGraphReady reports whether the attached library mux was
// built over a probed graph adapter (CoreServeDeps.Graph, PR5), so
// graph-backed routes may be handed to it, and returns the server
// for chaining. Default (zero value) is not ready: flag-ON
// graph-backed calls answer the local 503 before the library is
// touched — a graph-less mux would answer them with degraded 200s
// (index repository_count 0, hosted-readiness not_ready; see
// api/status_graph_compute.go) — while the graph-free leaves keep
// serving from the same mux.
func (s *Server) WithStatusGraphReady(ready bool) *Server {
	s.statusGraphReady = ready
	return s
}

// w8aWaveTerminal picks the terminal behind the W8a wave gate for
// one wave entry, the d6WaveTerminal shape: the #286 governance
// spelling takes its status flag switch
// (api/status_governance_compute.go), the #287 hosted-readiness
// spelling takes the PR5 graph switch (api/status_graph_compute.go),
// and the #282 answer-narration spelling takes its store-free status
// flag switch (api/status_answer_narration_compute.go); an entry a
// findings family selector claims takes that family's flag switch
// (api/findings_lanes.go: the five secrets/IAM GETs, four PG-only
// and posture-summary PG plus graph); the four replatforming routes
// take replatformingTerminal (api/replatforming_compute.go: PG-only,
// 0 Neo4j); every other entry keeps the W8a core forward.
func (s *Server) w8aWaveTerminal(entry w8aRoute) http.HandlerFunc {
	switch entry.Path {
	case statusGovernancePath:
		return s.serveStatusGovernanceRouted
	case statusHostedReadinessPath:
		return s.serveStatusHostedReadinessRouted
	case statusAnswerNarrationPath:
		return s.serveStatusAnswerNarrationRouted
	case semanticSearchPath:
		return s.semanticSearchTerminal()
	default:
		if routed := s.findingsTerminal(entry.Path); routed != nil {
			return routed
		}
		if routed := s.replatformingTerminal(entry.Path); routed != nil {
			return routed
		}
		if routed := s.w8aWaveComputeTerminal(entry); routed != nil {
			return routed
		}
		return s.serveW8aTerminated
	}
}

// serveStatusIngestersRouted is the flag switch for the ingesters
// list: OFF serves the core forward untouched; ON serves the local
// lane. The two branches stay textually separate so the census can
// certify the ON lane core-free while the OFF lane keeps its
// documented forward.
func (s *Server) serveStatusIngestersRouted(w http.ResponseWriter, r *http.Request) {
	if s.statusCompute {
		s.serveStatusIngestersLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveStatusIngestersLocal terminates one shared-key ingesters
// list GET locally with zero core contact.
func (s *Server) serveStatusIngestersLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusIngestersLocalAs(w, r, true)
}

// serveStatusIngestersLocalAs is the ingesters lane's testable
// core: the shared local serve with no store need.
func (s *Server) serveStatusIngestersLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAs(w, r, allScopes, false)
}

// serveStatusLocalAs is the D6 lane's entry to the shared local
// core: the D6 family authorizer and deny message.
func (s *Server) serveStatusLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, needsStore bool) {
	s.serveStatusLocalAsAuth(w, r, allScopes, needsStore, authorizeD6SharedKey, d6FamilyDenyMessage)
}

// serveStatusLocalAsGraph is the graph-backed leaves' entry to the
// shared local core (PR5): needsStore and needsGraph both reported
// per leaf, behind the calling lane's authorizer pair. The
// graph-free leaves never route here, so their terminals are
// untouched by the graph-ready report.
func (s *Server) serveStatusLocalAsGraph(w http.ResponseWriter, r *http.Request, allScopes bool, needsStore bool, needsGraph bool, authorize func(bool) bool, denyMessage string) {
	s.serveStatusLocalAsAuthNeeds(w, r, allScopes, needsStore, needsGraph, authorize, denyMessage)
}

// serveStatusLocalAsAuth is the testable core of the local lane;
// allScopes is the resolved caller scope (always true behind the
// wave gates today), needsStore splits the store-backed routes
// from the static-plus-enrichment list, and authorize/denyMessage
// are the calling lane's own family authorizer pair — the D6
// entries pass authorizeD6SharedKey/d6FamilyDenyMessage, the W8a
// governance entry passes authorizeW8aSharedKey/
// w8aFamilyDenyMessage, so each lane names its own authorizer
// (the pairs are textually identical today; the per-class D8
// divergence hooks here). Order mirrors serveD6TerminatedAs:
// unconfigured origin, family authorizer, then the library under
// the request budget — reached on a store-backed route only when
// the boot reported the reader store ready. The dispatch outcome
// is filed from the answer actually written.
func (s *Server) serveStatusLocalAsAuth(w http.ResponseWriter, r *http.Request, allScopes bool, needsStore bool, authorize func(bool) bool, denyMessage string) {
	s.serveStatusLocalAsAuthNeeds(w, r, allScopes, needsStore, false, authorize, denyMessage)
}

// serveStatusLocalAsAuthNeeds is serveStatusLocalAsAuth with the
// PR5 graph need: a graph-backed route (needsGraph) is handed to
// the library only when the boot also reported the graph ready,
// and otherwise answers the same local 503 before the library is
// touched — a graph-less mux would answer it with a degraded 200.
func (s *Server) serveStatusLocalAsAuthNeeds(w http.ResponseWriter, r *http.Request, allScopes bool, needsStore bool, needsGraph bool, authorize func(bool) bool, denyMessage string) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorize(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			denyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	library := s.statusLibrary
	if library == nil || (needsStore && !s.statusStoreReady) || (needsGraph && !s.statusGraphReady) {
		// Store-backed routes stop here when the boot built the mux
		// without a probed reader pool: handing the request to a
		// DB-nil mux would leak the library's read-failed 500 where
		// every sibling lane answers this not-configured 503.
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: status compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.statusRequestBudget())
	defer cancel()
	sw := &statusStatusWriter{ResponseWriter: w}
	library.ServeHTTP(sw, r.WithContext(ctx))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 instead of
		// filing local_ok on an implicit empty 200. The answer goes
		// through the status writer so the dispatch outcome files
		// from the real answer, the supply-chain shape.
		sw.Header().Set("Retry-After", statusBudgetRetryAfter)
		writeBackendUnavailable(sw, r, statusBudgetMessage, reasonTimeout)
	}
	s.fileStatusOutcome(r, sw, time.Since(start))
}

// fileStatusOutcome files the native-lane dispatch outcome from the
// answer the lane wrote, with the local latency: a 503 carrying
// Retry-After is local_retryable_503, any other 503 local_503, and
// every other answer local_ok. No core answered, so the core
// latency stays zero.
func (s *Server) fileStatusOutcome(r *http.Request, sw *statusStatusWriter, elapsed time.Duration) {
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

// statusStatusWriter passes every call straight through to the
// client writer and remembers the first status and the Retry-After
// header the lane writes, without buffering the body, so the
// dispatch outcome files from the real answer.
type statusStatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

// WriteHeader records the status and Retry-After, then forwards.
func (w *statusStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *statusStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *statusStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
