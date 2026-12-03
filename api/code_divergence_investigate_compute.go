// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-divergence investigate flag-gated local compute (satellite
// eshu-hq/eshu-api#381, epic #69): the second lane of the
// divergence census, on the pattern the findings lane (#380)
// proved and the code-flow lanes established
// (api/code_flow_local.go, api/code_flow_taint_path_compute.go).
// The route keeps its wave entry (api/code_divergence_wave.go)
// and the registerCodeDivergenceWave loop; only the terminal
// behind the untouched wave gate changes, through
// codeDivergenceWaveTerminal
// (api/code_divergence_wave_terminal.go): each of findings (#380),
// investigate (#381), and report takes its own flag switch behind
// the untouched gate.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeDivergenceTerminated, the core forward,
// and the handler is never touched. Flag ON serves the
// shared-key class locally through the shared code-stores core
// (api/code_local.go): the pinned coreserve investigate mount
// (MountCodeDivergenceInvestigate over the builder's deps,
// mounted by newCodeDivergenceInvestigateHandler) answers
// in-process with zero core-origin HTTP calls. Byte parity comes
// from running core code: this lane owns no SQL and no handler
// bytes.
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

// codeDivergenceInvestigateLanePath is the route path the wave
// carries for this lane. The wave table is the frozen source.
const codeDivergenceInvestigateLanePath = "/api/v0/code/divergence/investigate"

// CodeDivergenceInvestigateRequestBudget bounds one local
// investigate library call end to end; it is the shared
// code-flow local budget, which equals the relay dispatch timeout
// and stays under the server write timeout.
const CodeDivergenceInvestigateRequestBudget = codeFlowLocalBudget

// codeDivergenceInvestigateProfile is the query profile the
// flag-ON lane serves under: local_lightweight, the bounded
// content-backed local tier. Production cannot serve divergence
// at all (the divergence capability ceiling is nil on production,
// so the mount would answer the staying 501), and this lane
// is content-backed with the graph tracks degraded by design —
// exactly the lightweight tier, never authoritative.
const codeDivergenceInvestigateProfile = coreserve.QueryProfile("local_lightweight")

// codeDivergenceInvestigateBudgetMessage is the fixed expiry
// message. It names no store, driver, or role.
const codeDivergenceInvestigateBudgetMessage = "eshu-api: the code-divergence investigate compute library did not answer within the request budget; retry"

// codeDivergenceInvestigateBudgetRetryAfter is the Retry-After
// the expiry 503 carries.
const codeDivergenceInvestigateBudgetRetryAfter = codeFlowLocalBudgetRetryAfter

// codeDivergenceInvestigateUnconfiguredMessage is the fixed dest
// local 503 body for the unconfigured lane: flag ON with no
// handler mounted answers it and never forwards.
const codeDivergenceInvestigateUnconfiguredMessage = "eshu-api: code-divergence investigate compute is not configured"

// CodeDivergenceInvestigateComputeEnabled reports whether the
// investigate compute flag is on for this process. Default off.
func CodeDivergenceInvestigateComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeDivergenceInvestigateComputeEnvVar)
}

// WithCodeDivergenceInvestigateCompute switches the investigate
// compute flag on this server and returns the server for
// chaining. Default (zero value) is off: the core forward, byte
// for byte.
func (s *Server) WithCodeDivergenceInvestigateCompute(on bool) *Server {
	s.codeDivergenceInvestigateCompute = on
	return s
}

// WithCodeDivergenceInvestigateHandler attaches h as the flag-ON
// local investigate handler (the coreserve mount the boot builds
// over the graph and content pools) and returns the server for
// chaining. A nil h is the unconfigured lane: flag-ON calls
// answer the lane local 503 and never forward. Pass a nil
// interface, never a typed-nil handler.
func (s *Server) WithCodeDivergenceInvestigateHandler(h http.Handler) *Server {
	s.codeDivergenceInvestigateHandler = h
	return s
}

// NewCodeDivergenceInvestigateHandler builds the flag-ON
// investigate handler over the opened stores: the pinned
// coreserve investigate mount over exactly
// CodeDivergenceDeps{GraphBackend, Content, Neo4j, Profile}. The
// boot calls this so production mounts the same builder the parity
// tests prove, with no second mount site to drift. db
// is the opened Postgres content pool the handler type-asserts
// to its divergence port through core's own content reader — a
// nil db keeps the reader nil and the mount answers core's own
// staying fail-closed 503 (pass a wrapped *sql.DB to add host
// span emission; the coreserve alias for the store type does not
// exist, so the constructor's return fills the field unnamed).
// graphBackend is the configured graph backend the wrapper Cypher
// builders branch on (zero resolves to GraphBackendNeo4j, as on
// the direct mount). neo4j is the graph reader the wrapper/outlier
// tracks read through — nil degrades those tracks to counted
// suppressions. Profile is the lane's local_lightweight tier
// (production has no divergence ceiling, so a zero Profile would
// mount the staying 501).
func NewCodeDivergenceInvestigateHandler(db *sql.DB, graphBackend coreserve.GraphBackend, neo4j coreserve.GraphQuery) (http.Handler, error) {
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDivergenceInvestigate(mux, coreserve.CodeDivergenceDeps{
		GraphBackend: graphBackend,
		Content:      coreserve.NewCodeContentReader(db, nil),
		Neo4j:        neo4j,
		Profile:      codeDivergenceInvestigateProfile,
	}); err != nil {
		return nil, err
	}
	return mux, nil
}

// newCodeDivergenceInvestigateHandler is the package-internal
// spelling of NewCodeDivergenceInvestigateHandler, kept so the
// lane tests exercise the same mount through the short name.
func newCodeDivergenceInvestigateHandler(db *sql.DB, graphBackend coreserve.GraphBackend, neo4j coreserve.GraphQuery) (http.Handler, error) {
	return NewCodeDivergenceInvestigateHandler(db, graphBackend, neo4j)
}

// serveCodeDivergenceInvestigateRouted is the flag switch: OFF
// serves the core forward untouched; ON serves the local lane.
// Each of findings, investigate, and report takes its own flag
// switch behind the untouched gate. The two branches stay
// textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveCodeDivergenceInvestigateRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeDivergenceInvestigateCompute {
		s.serveCodeDivergenceInvestigateLocal(w, r)
		return
	}
	s.serveCodeDivergenceTerminated(w, r)
}

// serveCodeDivergenceInvestigateLocal terminates one shared-key
// investigate POST locally with zero core contact.
func (s *Server) serveCodeDivergenceInvestigateLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeDivergenceInvestigateLocalAs(w, r, true)
}

// serveCodeDivergenceInvestigateLocalAs is the investigate
// spelling of the shared local-serve core (api/code_local.go):
// the lane supplies its handler, the code-divergence family
// authorizer, its deny message, and its two fixed messages, and
// the shared core owns origin, budget, principal, and outcome
// filing. Kept as the test seam the deny branch drives. ON never
// falls back to core (ADR-0002 binary ownership): a missing
// handler answers the dest local 503 naming the unconfigured
// message, and a handler mounted over a literal-nil content store
// answers the dest-synthesized local 503.
func (s *Server) serveCodeDivergenceInvestigateLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeDivergenceInvestigateHandler,
		authorizeCodeDivergenceSharedKey, codeDivergenceFamilyDenyMessage,
		codeDivergenceInvestigateBudgetMessage, codeDivergenceInvestigateUnconfiguredMessage)
}
