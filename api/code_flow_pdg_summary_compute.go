// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Code-flow pdg-summary flag-gated local compute (satellite
// eshu-hq/eshu-api#384, epic #69): the second lane of the
// code-flow census (docs/decisions/code-flow-census.md), on the
// pattern the cfg-summary pilot (#383) proved. The route keeps
// its W6a wave entry (api/code_flow_wave.go) and the
// registerCodeFlowWave loop; only the terminal behind the
// untouched wave gate changes, through codeFlowWaveTerminal
// (api/code_flow_wave_terminal.go), and only for pdg-summary.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeFlowTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared code-flow local core
// (api/code_flow_local.go): the pinned coreserve pdg-summary
// mount (MountCodeFlowPdgSummary over NewCodeFlowReader, built by
// cmd/eshu-api/code_flow_reader_boot.go over the same
// least-privilege pool and grant manifest as cfg-summary — the
// read is kind-parameterized, so no new credential class) answers
// in-process with zero core-origin HTTP calls. Byte parity comes
// from running core code: this lane owns no SQL and no handler
// bytes.
//
// Named divergences are the pilot's, pinned by tests and recorded
// in the census: only canonical repository ids resolve
// (Neo4j/Content are nil in the lane deps, so a name/slug selector
// answers core's 400 where prod answers 200); the slash twin gets
// the library mux's 404, as core's own mux answers it; the 30 s
// budget answers the retryable 503 when the library returns
// without writing after expiry.

// codeFlowPdgSummaryPath is the route path the W6a wave carries
// for this lane. The api tests spell the same path; the wave
// table is the frozen source.
const codeFlowPdgSummaryPath = "/api/v0/code/flow/pdg-summary"

// CodeFlowPdgSummaryRequestBudget bounds one local pdg-summary
// library call end to end; it is the shared code-flow local
// budget (api/code_flow_local.go).
const CodeFlowPdgSummaryRequestBudget = codeFlowLocalBudget

// codeFlowPdgSummaryBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeFlowPdgSummaryBudgetMessage = "eshu-api: the code-flow pdg-summary compute library did not answer within the request budget; retry"

// WithCodeFlowPdgSummaryHandler attaches h as the flag-ON local
// handler (the coreserve mount the boot built over the code-flow
// reader pool) and returns the server for chaining. A nil h is
// the unconfigured lane: flag-ON calls answer the dest local 503
// and never forward. Pass a nil interface, never a typed-nil
// handler.
func (s *Server) WithCodeFlowPdgSummaryHandler(h http.Handler) *Server {
	s.codeFlowPdgSummaryHandler = h
	return s
}

// serveCodeFlowPdgSummaryLocal terminates one shared-key
// pdg-summary POST locally with zero core contact.
func (s *Server) serveCodeFlowPdgSummaryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeFlowPdgSummaryLocalAs(w, r, true)
}

// serveCodeFlowPdgSummaryLocalAs is the pdg-summary spelling of
// the shared code-flow local core (api/code_flow_local.go),
// kept as the test seam the deny branch drives.
func (s *Server) serveCodeFlowPdgSummaryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeFlowLocalAs(w, r, allScopes, s.codeFlowPdgSummaryHandler,
		codeFlowPdgSummaryBudgetMessage,
		"eshu-api: code-flow pdg-summary compute is not configured")
}
