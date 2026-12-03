// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"errors"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-visualize flag-gated local compute (satellite
// eshu-hq/eshu-api#398, epic #69): the dark lane for POST
// /api/v0/code/visualize on the code-cypher lane precedent
// (api/code_cypher_compute.go, #376). The route keeps its W6d wave
// entry (api/code_cypher_wave.go) and the
// registerCodeCypherWave loop; only the terminal behind the
// untouched wave gate changes, through codeCypherWaveTerminal
// (api/code_cypher_wave.go), and only for visualize — cypher keeps
// the lane #376 lands.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeCypherTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared code-cypher local core
// (api/code_cypher_local.go): the pinned coreserve visualize mount
// (MountCodeVisualize over an already-opened GraphQuery, built by
// buildCodeVisualizeHandler below — lane code never opens drivers)
// answers in-process with zero core-origin HTTP calls. Byte parity
// comes from running core code: this lane owns no Cypher gate and
// no handler bytes. The read-only gate (mutation-keyword
// rejection, terminal LIMIT injection, statement timeout, row cap
// and window truncation) lives in the upstream handler the mount
// registers, so a CREATE body gets exactly the refusal the direct
// mount writes, pinned by TestCodeVisualizeWriteRejectedParity,
// and an over-window read gets exactly the truncated packet the
// direct mount writes, pinned by TestCodeVisualizeTruncationParity.
//
// Named divergences are the cypher lane's, pinned by tests: the
// slash twin gets the library mux's 404, as core's own mux answers
// it; the 30 s budget answers the retryable 503 when the library
// returns without writing after expiry.

// CodeVisualizeComputeEnvVar is the visualize compute flag,
// canonically declared with the other 23 code dark-lane flags in
// api/code_stores_compute.go: "ESHU_API_CODE_VISUALIZE_COMPUTE".
// Read once at boot by cmd/eshu-api; unset or any other value keeps
// the route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation. Rollback is this one boolean.

// codeVisualizeComputePath is the route path the W6d wave carries
// for the visualize lane. The api tests spell the same path; the
// wave table is the frozen source.
const codeVisualizeComputePath = "/api/v0/code/visualize"

// codeVisualizeBudgetMessage is the fixed expiry message. It names
// no store, driver, or role.
const codeVisualizeBudgetMessage = "eshu-api: the code-visualize compute library did not answer within the request budget; retry"

// CodeVisualizeRequestBudget bounds one local visualize library
// call end to end; it is the shared code-cypher local budget
// (api/code_cypher_local.go).
const CodeVisualizeRequestBudget = codeCypherLocalBudget

// CodeVisualizeComputeEnabled reports whether the visualize
// compute flag is on for this process. Default off.
func CodeVisualizeComputeEnabled(getenv func(string) string) bool {
	return codeCypherComputeEnabled(getenv, CodeVisualizeComputeEnvVar)
}

// WithCodeVisualizeCompute switches the visualize compute flag on
// this server and returns the server for chaining. Default (zero
// value) is off: the core forward, byte for byte.
func (s *Server) WithCodeVisualizeCompute(on bool) *Server {
	s.codeVisualizeCompute = on
	return s
}

// WithCodeVisualizeHandler attaches h as the flag-ON local handler
// (the coreserve visualize mount buildCodeVisualizeHandler built
// over the already-opened graph) and returns the server for
// chaining. A nil h is the unconfigured lane: flag-ON calls answer
// the dest local 503 and never forward. Pass a nil interface,
// never a typed-nil handler.
func (s *Server) WithCodeVisualizeHandler(h http.Handler) *Server {
	s.codeVisualizeHandler = h
	return s
}

// buildCodeVisualizeHandler builds the flag-ON visualize library
// mux over the already-opened graph reader: exactly the mount the
// boot attaches (coreserve MountCodeVisualize over
// CodeCypherDeps). The profile stays zero-valued so the mount
// defaults it to production, as the scan pins. A nil graph is
// refused — the upstream handler dereferences the reader, so
// mounting nil would move the failure into request time. Lane code
// never opens drivers: the graph arrives opened (see the shared
// code-stores base that boots it).
func buildCodeVisualizeHandler(graph coreserve.GraphQuery) (http.Handler, error) {
	if graph == nil {
		return nil, errors.New("eshu-api: code-visualize compute needs an opened graph reader")
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeVisualize(mux, coreserve.CodeCypherDeps{Neo4j: graph}); err != nil {
		return nil, err
	}
	return mux, nil
}

// serveCodeVisualizeRouted is the flag switch: OFF serves the core
// forward untouched; ON serves the local lane. The two branches
// stay textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveCodeVisualizeRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeVisualizeCompute {
		s.serveCodeVisualizeLocal(w, r)
		return
	}
	s.serveCodeCypherTerminated(w, r)
}

// serveCodeVisualizeLocal terminates one shared-key visualize POST
// locally with zero core contact.
func (s *Server) serveCodeVisualizeLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeVisualizeLocalAs(w, r, true)
}

// serveCodeVisualizeLocalAs is the visualize spelling of the
// shared code-cypher local core (api/code_cypher_local.go), kept
// as the test seam the deny branch drives.
func (s *Server) serveCodeVisualizeLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeCypherLocalCore(w, r, allScopes, s.codeVisualizeHandler,
		codeVisualizeBudgetMessage,
		"eshu-api: code-visualize compute is not configured")
}
