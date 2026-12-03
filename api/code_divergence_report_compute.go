// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"net/http"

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
// builder's deps, mounted by NewCodeDivergenceReportHandler)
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

// The flag literal lives canonically as
// CodeDivergenceReportComputeEnvVar in api/code_stores_compute.go
// (shared satellite base): unset or any other value keeps the
// route on its core forward, "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation, and rollback is this one boolean.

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

// codeDivergenceReportUnconfiguredMessage is the fixed dest local
// 503 body for the unconfigured lane: flag ON with no handler
// mounted answers it and never forwards.
const codeDivergenceReportUnconfiguredMessage = "eshu-api: code-divergence report compute is not configured"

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

// NewCodeDivergenceReportHandler builds the flag-ON report
// handler over the opened stores: the pinned coreserve report
// mount over exactly CodeDivergenceDeps{GraphBackend, Content,
// Neo4j, Profile}. The boot calls this so production mounts the
// same builder the parity tests prove, with no second mount site
// to drift. db is the opened Postgres content pool the
// handler type-asserts to its divergence port through core's own
// content reader — a nil db keeps the reader nil and the mount
// answers core's own staying fail-closed 503 (pass a wrapped *sql.DB
// to add host span emission; the coreserve alias for the store type
// does not exist, so the constructor's return fills the field
// unnamed). graphBackend is the configured graph backend the
// wrapper Cypher builders branch on (zero resolves to
// GraphBackendNeo4j, as on the direct mount). neo4j is the graph
// reader the wrapper/outlier tracks read through — nil degrades
// those tracks to counted suppressions. instruments carries the
// lane telemetry chain (nil keeps core's staying
// span-attributes-only behavior). The mount cannot fail: it
// reports an error only for a nil mux (pinned coreserve v0.8.0,
// core internal/query/codequery/code_divergence_mount.go), and
// the mux below is freshly made, so the error is discarded
// (same posture as the language-query lane build).
// Profile is the lane's
// local_lightweight tier (production has no divergence ceiling,
// so a zero Profile would mount the staying 501).
func NewCodeDivergenceReportHandler(db *sql.DB, graphBackend coreserve.GraphBackend, neo4j coreserve.GraphQuery, instruments *coreserve.Instruments) http.Handler {
	mux := http.NewServeMux()
	_ = coreserve.MountCodeDivergenceReport(mux, coreserve.CodeDivergenceDeps{
		GraphBackend: graphBackend,
		Content:      coreserve.NewCodeContentReader(db, instruments),
		Neo4j:        neo4j,
		Profile:      codeDivergenceReportProfile,
	})
	return mux
}

// newCodeDivergenceReportHandler is the package-internal
// spelling of NewCodeDivergenceReportHandler, kept so the
// lane tests exercise the same mount through the short name.
func newCodeDivergenceReportHandler(db *sql.DB, graphBackend coreserve.GraphBackend, neo4j coreserve.GraphQuery) http.Handler {
	return NewCodeDivergenceReportHandler(db, graphBackend, neo4j, nil)
}

// serveCodeDivergenceReportRouted is the flag switch: OFF serves
// the core forward untouched (findings and investigate keep the
// terminated forward via the default branch until their own lanes
// land); ON serves the local lane. The two branches stay textually
// separate so the census can certify the ON lane core-free while
// the OFF lane keeps its documented forward.
func (s *Server) serveCodeDivergenceReportRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeDivergenceReportCompute {
		s.serveCodeDivergenceReportLocal(w, r)
		return
	}
	s.serveCodeDivergenceTerminated(w, r)
}

// serveCodeDivergenceReportLocal terminates one shared-key
// report POST locally with zero core contact. The wave gate
// always passes true today, so this is the only production
// entry; ON never falls back to core (ADR-0002 binary ownership):
// a missing handler answers the dest local 503 naming the
// unconfigured message, and a handler mounted over a
// literal-nil content store answers core's own store-unavailable
// 503.
func (s *Server) serveCodeDivergenceReportLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeDivergenceReportLocalAs(w, r, true)
}

// serveCodeDivergenceReportLocalAs is the report spelling of the
// shared code-stores local core (api/code_local.go), kept as the
// test seam the deny/budget legs drive, as on the flow lanes: the
// lane supplies its handler, its family authorizer, its deny
// message, and its two fixed messages, the shared core owns
// origin, budget, principal, and outcome filing, and the caller
// supplies only the scope bit.
func (s *Server) serveCodeDivergenceReportLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeDivergenceReportHandler,
		authorizeCodeDivergenceSharedKey, codeDivergenceFamilyDenyMessage,
		codeDivergenceReportBudgetMessage, codeDivergenceReportUnconfiguredMessage)
}
