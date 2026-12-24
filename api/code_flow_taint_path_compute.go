// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Code-flow taint-path flag-gated local compute (satellite
// eshu-hq/eshu-api#386, epic #69): the third lane of the
// code-flow census (docs/decisions/code-flow-census.md), on the
// pattern the cfg-summary pilot (#383) proved and pdg-summary
// (#384) extended. The route keeps its W6a wave entry
// (api/code_flow_wave.go) and the registerCodeFlowWave loop; only
// the terminal behind the untouched wave gate changes, through
// codeFlowWaveTerminal (api/code_flow_wave_terminal.go), and only
// for taint-path.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeFlowTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared code-flow local core
// (api/code_flow_local.go): the pinned coreserve taint-path mount
// (MountCodeFlowTaintPath over NewCodeFlowReader, built by
// cmd/eshu-api/code_flow_reader_boot.go over the same
// least-privilege pool and grant manifest as cfg-summary — the
// read is kind-parameterized, so no new credential class) answers
// in-process with zero core-origin HTTP calls. Byte parity comes
// from running core code: this lane owns no SQL and no handler
// bytes.
//
// Unlike the cfg/pdg lanes, taint-path reads taint evidence fact
// kinds (code_taint_evidence/code_interproc_evidence), not the
// code_dataflow_function dataflow rows: against a store holding
// only dataflow facts the lane answers the exact empty paths page
// core's own handler writes, pinned by byte parity in the lane
// tests.
//
// Named divergences are the pilot's, pinned by tests and recorded
// in the census: only canonical repository ids resolve
// (Neo4j/Content are nil in the lane deps, so a name/slug selector
// answers core's 400 where prod answers 200); the slash twin gets
// the library mux's 404, as core's own mux answers it; the 30 s
// budget answers the retryable 503 when the library returns
// without writing after expiry.

// codeFlowTaintPathPath is the route path the W6a wave carries
// for this lane. The api tests spell the same path; the wave
// table is the frozen source.
const codeFlowTaintPathPath = "/api/v0/code/flow/taint-path"

// CodeFlowTaintPathRequestBudget bounds one local taint-path
// library call end to end; it is the shared code-flow local
// budget (api/code_flow_local.go).
const CodeFlowTaintPathRequestBudget = codeFlowLocalBudget

// codeFlowTaintPathBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeFlowTaintPathBudgetMessage = "eshu-api: the code-flow taint-path compute library did not answer within the request budget; retry"

// WithCodeFlowTaintPathHandler attaches h as the flag-ON local
// handler (the coreserve mount the boot built over the code-flow
// reader pool) and returns the server for chaining. A nil h is
// the unconfigured lane: flag-ON calls answer the dest local 503
// and never forward. Pass a nil interface, never a typed-nil
// handler.
func (s *Server) WithCodeFlowTaintPathHandler(h http.Handler) *Server {
	s.codeFlowTaintPathHandler = h
	return s
}

// serveCodeFlowTaintPathLocal terminates one shared-key
// taint-path POST locally with zero core contact.
func (s *Server) serveCodeFlowTaintPathLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeFlowTaintPathLocalAs(w, r, true)
}

// serveCodeFlowTaintPathLocalAs is the taint-path spelling of the
// shared code-flow local core (api/code_flow_local.go), kept as
// the test seam the deny branch drives.
func (s *Server) serveCodeFlowTaintPathLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeFlowLocalAs(w, r, allScopes, s.codeFlowTaintPathHandler,
		codeFlowTaintPathBudgetMessage,
		"eshu-api: code-flow taint-path compute is not configured")
}
