// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-complexity flag-gated local compute (satellite
// eshu-hq/eshu-api#375, epic #69): the first dark lane of the
// code-scan census, on the pattern the code-flow lanes proved
// (cfg-summary #383, taint-path #386). The route keeps its W6b wave
// entry (api/code_scan_wave.go) and the registerCodeScanWave loop;
// only the terminal behind the untouched wave gate changes,
// through codeScanWaveTerminal (api/code_scan_wave_terminal.go),
// and only for complexity.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeScanTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the scan local core below: the pinned coreserve
// complexity mount (MountCodeComplexity over CodeGraphScanDeps,
// built by cmd/eshu-api over the graph reader plus the guarded
// Postgres content reader) answers in-process with zero core-origin
// HTTP calls. Byte parity comes from running core code: this lane
// owns no SQL and no handler bytes.
//
// Upstream has no nil-Neo4j guard: MountCodeComplexity dispatches on
// the graph reader without a nil check, so the lane builder (and
// the boot) must refuse a nil graph and leave the leaf handler nil
// instead of mounting — flag-ON then answers the dest local 503 via
// the handler-nil branch, never a forward and never a nil-reader
// mount. Content nil mounts degraded (selector-only): the canonical
// "repo-1" list path short-circuits the selector and performs no
// enrichment, so it answers the full 200 page; a name/slug selector
// answers core's 400 where prod (with Content) resolves it.
//
// Named divergences are the flow pilot's, pinned by tests: only
// canonical repository ids resolve; the slash twin gets the library
// mux's 404, as core's own mux answers it; the 30 s budget answers
// the retryable 503 when the library returns without writing after
// expiry.
//
// The lane serves through the shared code-stores local core
// (api/code_local.go): it supplies its handler, the scan family
// authorizer, the scan deny message, and its two fixed messages,
// and the shared core owns origin, budget, principal, and outcome
// filing. The writer, status writer, and outcome filing are already
// shared (codeFlowLocalStatusWriter, fileCodeFlowLocalOutcome —
// both family-neutral).
//
// CodeScanComplexityComputeEnvVar is the complexity compute flag.
// Read once at boot by cmd/eshu-api; unset or any other value keeps
// the route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation. Rollback is this one boolean.
const CodeScanComplexityComputeEnvVar = CodeComplexityComputeEnvVar

// codeComplexityPath is the route path the W6b wave carries for
// this lane. The api tests spell the same path; the wave table is
// the frozen source.
const codeComplexityPath = "/api/v0/code/complexity"

// CodeComplexityRequestBudget bounds one local complexity library
// call end to end; it is the shared code-flow local budget
// (api/code_flow_local.go).
const CodeComplexityRequestBudget = codeFlowLocalBudget

// codeComplexityBudgetMessage is the fixed expiry message. It names
// no store, driver, or role.
const codeComplexityBudgetMessage = "eshu-api: the code complexity compute library did not answer within the request budget; retry"

// codeComplexityUnconfiguredMessage is the fixed dest local 503
// body for the unconfigured lane: flag ON with no handler mounted
// answers it and never forwards.
const codeComplexityUnconfiguredMessage = "eshu-api: code complexity compute is not configured"

// CodeScanComplexityComputeEnabled reports whether the complexity
// compute flag is on for this process. Default off.
func CodeScanComplexityComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeScanComplexityComputeEnvVar)
}

// WithCodeComplexityCompute switches the complexity compute flag on
// this server and returns the server for chaining. Default (zero
// value) is off: the core forward, byte for byte.
func (s *Server) WithCodeComplexityCompute(on bool) *Server {
	s.codeComplexityCompute = on
	return s
}

// WithCodeComplexityHandler attaches h as the flag-ON local handler
// (the coreserve mount buildCodeComplexityHandler builds over the
// already-opened graph reader) and returns the server for chaining.
// A nil h is the unconfigured lane: flag-ON calls answer the dest
// local 503 and never forward. Pass a nil interface, never a
// typed-nil handler.
func (s *Server) WithCodeComplexityHandler(h http.Handler) *Server {
	s.codeComplexityHandler = h
	return s
}

// buildCodeComplexityHandler builds the flag-ON complexity library
// mux over deps: the pinned coreserve complexity mount over the
// already-opened graph reader plus the guarded content reader the
// boot wires. The profile stays zero-valued so the mount defaults
// it to production, as the scan pins. A nil Neo4j reader refuses
// the build and returns nil — upstream MountCodeComplexity carries
// no nil-Neo4j guard, so a nil reader must never be dispatched
// into a mount. The mount itself cannot fail: it reports an error
// only for a nil mux (pinned coreserve v0.8.0, core
// internal/query/codequery/code_graph_scan_mount.go), and the mux
// below is freshly made (TestMountCodeComplexityNilMuxContract pins
// that contract hermetically). The boot attaches a non-nil result
// through WithCodeComplexityHandler and leaves the lane unconfigured
// otherwise, so flag-ON answers the dest local 503, never a forward
// and never a panic. Lane code never opens drivers: the graph
// arrives opened (see the shared code-stores base that boots it).
func buildCodeComplexityHandler(deps coreserve.CodeGraphScanDeps) http.Handler {
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	_ = coreserve.MountCodeComplexity(mux, deps)
	return mux
}

// serveCodeComplexityRouted is the flag switch: OFF serves the core
// forward untouched; ON serves the local lane. The two branches stay
// textually separate so the census can certify the ON lane core-free
// while the OFF lane keeps its documented forward.
func (s *Server) serveCodeComplexityRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeComplexityCompute {
		s.serveCodeComplexityLocal(w, r)
		return
	}
	s.serveCodeScanTerminated(w, r)
}

// serveCodeComplexityLocal terminates one shared-key complexity POST
// locally with zero core contact.
func (s *Server) serveCodeComplexityLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeComplexityLocalAs(w, r, true)
}

// serveCodeComplexityLocalAs is the complexity spelling of the
// shared code-stores local core (api/code_local.go), kept as the
// test seam the deny branch drives. The lane supplies its handler,
// its family authorizer, its deny message, and its two fixed
// messages; the shared core owns origin, budget, principal, and
// outcome filing. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// the unconfigured message, and a handler is never mounted over a
// nil reader (see the package doc: nil graph refuses at build).
func (s *Server) serveCodeComplexityLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeComplexityHandler,
		authorizeCodeScanSharedKey, codeScanFamilyDenyMessage,
		codeComplexityBudgetMessage, codeComplexityUnconfiguredMessage)
}
