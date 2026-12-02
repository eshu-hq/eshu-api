// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Code-flow cfg-summary flag-gated local compute (satellite
// eshu-hq/eshu-api#383, epic #69): the dark pilot of the code-flow
// census (docs/decisions/code-flow-census.md). The route keeps its
// W6a wave entry (api/code_flow_wave.go) and the registerCodeFlowWave
// loop; only the terminal behind the untouched wave gate changes,
// through codeFlowWaveTerminal (api/code_flow_wave_terminal.go).
// The serving core is shared with the pdg-summary (#384) and
// taint-path (#386) lanes in api/code_flow_local.go; reaching-def
// keeps its core forward.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeFlowTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally: the pinned coreserve cfg-summary mount
// (MountCodeFlowCfgSummary over NewCodeFlowReader, built by
// cmd/eshu-api/code_flow_reader_boot.go) answers in-process with
// zero core-origin HTTP calls. Byte parity comes from running core
// code: this lane owns no SQL, no handler bytes, and no fixed
// messages; eshu-api supplies only the least-privilege pool
// (internal/codeflowread) to core's reader constructor. ON never
// falls back to core (ADR-0002 binary ownership): a missing
// handler answers the dest local 503, and a handler mounted over a
// literal-nil reader answers core's own store-unavailable 503.
//
// The request reaches the library with core's shared principal
// injected (ContextWithSharedAuthContext, the admin-mutation seam):
// the wave gate already judged the shared key, which core maps to
// AllScopes, so the handler's grant check sees exactly the
// principal a forwarded call carries today. Foreign credential
// classes still relay explicitly through codeFlowReadGate, exactly
// as on every sibling lane; the census claim covers the shared-key
// class only.
//
// Named divergences, each pinned by a test and recorded in the
// census: only canonical repository ids resolve (Neo4j/Content
// are nil in the pilot deps, so a name/slug selector answers
// core's 400 where prod answers 200); the slash twin gets the
// library mux's 404, as core's own mux answers it; the 30 s budget
// answers the retryable 503 when the library returns without
// writing after expiry.

// CodeFlowCfgSummaryComputeEnvVar is the cfg-summary compute flag.
// Read once at boot by cmd/eshu-api; unset or any other value keeps
// the route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation. Rollback is this one boolean.
const CodeFlowCfgSummaryComputeEnvVar = "ESHU_API_CODE_FLOW_CFG_SUMMARY_COMPUTE"

// codeFlowCfgSummaryPath is the route path the W6a wave carries
// for the pilot.
const codeFlowCfgSummaryPath = "/api/v0/code/flow/cfg-summary"

// CodeFlowCfgSummaryRequestBudget bounds one local cfg-summary
// library call end to end. It equals the relay dispatch timeout
// and stays under the server write timeout (45 s). The shared
// code-flow local core enforces it (api/code_flow_local.go).
const CodeFlowCfgSummaryRequestBudget = codeFlowLocalBudget

// codeFlowCfgSummaryBudgetRetryAfter is the Retry-After the expiry
// 503 carries.
const codeFlowCfgSummaryBudgetRetryAfter = codeFlowLocalBudgetRetryAfter

// codeFlowCfgSummaryBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeFlowCfgSummaryBudgetMessage = "eshu-api: the code-flow cfg-summary compute library did not answer within the request budget; retry"

// CodeFlowCfgSummaryComputeEnabled reports whether the cfg-summary
// compute flag is on for this process. Default off.
func CodeFlowCfgSummaryComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeFlowCfgSummaryComputeEnvVar)
}

// WithCodeFlowCfgSummaryCompute switches the cfg-summary compute
// flag on this server and returns the server for chaining. Default
// (zero value) is off: the core forward, byte for byte.
func (s *Server) WithCodeFlowCfgSummaryCompute(on bool) *Server {
	s.codeFlowCfgSummaryCompute = on
	return s
}

// WithCodeFlowCfgSummaryHandler attaches h as the flag-ON local
// handler (the coreserve cfg-summary mount the boot built) and
// returns the server for chaining. A nil h is the unconfigured
// lane: flag-ON calls answer the dest local 503 and never
// forward. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithCodeFlowCfgSummaryHandler(h http.Handler) *Server {
	s.codeFlowCfgSummaryHandler = h
	return s
}

// serveCodeFlowCfgSummaryRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the
// ON lane core-free while the OFF lane keeps its documented
// forward.
func (s *Server) serveCodeFlowCfgSummaryRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeFlowCfgSummaryCompute {
		s.serveCodeFlowCfgSummaryLocal(w, r)
		return
	}
	s.serveCodeFlowTerminated(w, r)
}

// serveCodeFlowCfgSummaryLocal terminates one shared-key
// cfg-summary POST locally with zero core contact.
func (s *Server) serveCodeFlowCfgSummaryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeFlowCfgSummaryLocalAs(w, r, true)
}

// serveCodeFlowCfgSummaryLocalAs is the cfg-summary spelling of
// the shared code-flow local core (api/code_flow_local.go),
// kept as the test seam the deny branch drives.
func (s *Server) serveCodeFlowCfgSummaryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeFlowLocalAs(w, r, allScopes, s.codeFlowCfgSummaryHandler,
		codeFlowCfgSummaryBudgetMessage,
		"eshu-api: code-flow cfg-summary compute is not configured")
}
