// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code quality-inspect flag-gated local compute (satellite
// eshu-hq/eshu-api#389, epic #69): the third dark lane of the
// code-scan census, on the pattern the code-flow lanes proved
// (api/code_flow_taint_path_compute.go) and the complexity lane
// (#375) ported to the scan family. The route keeps its W6b wave
// entry (api/code_scan_wave.go) and the registerCodeScanWave loop;
// only the terminal behind the untouched wave gate changes,
// through codeScanWaveTerminal (api/code_scan_wave_terminal.go),
// and only for quality-inspect.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeScanTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally: the pinned coreserve quality-inspect mount
// (MountCodeQualityInspect over CodeGraphScanDeps, built by
// cmd/eshu-api over the graph reader plus the guarded Postgres
// content reader) answers in-process with zero core-origin HTTP
// calls. Byte parity comes from running core code: this lane owns
// no SQL and no handler bytes.
//
// Upstream has no nil-Neo4j guard: MountCodeQualityInspect
// dispatches on the graph reader without a nil check, so the lane
// builder (and the boot) must refuse a nil graph and leave the
// leaf handler nil instead of mounting — flag-ON then answers the
// dest local 503 via the handler-nil branch, never a forward and
// never a nil-reader mount. Content nil mounts degraded
// (selector-only): the canonical "repo-1" inspect path
// short-circuits the selector and performs no enrichment, so it
// answers the full 200 page; a name/slug selector answers core's
// 400 where prod (with Content) resolves it.
//
// Named divergences are the flow pilot's, pinned by tests: only
// canonical repository ids resolve; the slash twin gets the library
// mux's 404, as core's own mux answers it; the 30 s budget answers
// the retryable 503 when the library returns without writing after
// expiry.
//
// The lane serves through the shared code-stores local core
// (api/code_local.go): the lane supplies its handler, its family
// authorizer, its deny message, and its two fixed messages, and
// the shared core owns origin, budget, principal, and outcome
// filing. The status writer and outcome filing are the shared
// family-neutral pair (codeFlowLocalStatusWriter,
// fileCodeFlowLocalOutcome).

// The flag literal lives canonically as
// CodeQualityInspectComputeEnvVar in api/code_stores_compute.go
// (shared satellite base): unset or any other value keeps the
// route on its core forward, "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation, and rollback is this one boolean.

// codeQualityInspectPath is the route path the W6b wave carries for
// this lane. The api tests spell the same path; the wave table is
// the frozen source.
const codeQualityInspectPath = "/api/v0/code/quality/inspect"

// CodeQualityInspectRequestBudget bounds one local quality-inspect
// library call end to end; it is the shared code-flow local budget
// (api/code_flow_local.go).
const CodeQualityInspectRequestBudget = codeFlowLocalBudget

// codeQualityInspectBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeQualityInspectBudgetMessage = "eshu-api: the code quality-inspect compute library did not answer within the request budget; retry"

// codeQualityInspectUnconfiguredMessage is the fixed dest local
// 503 body for the unconfigured lane: flag ON with no handler
// mounted answers it and never forwards.
const codeQualityInspectUnconfiguredMessage = "eshu-api: code quality-inspect compute is not configured"

// CodeQualityInspectComputeEnabled reports whether the
// quality-inspect compute flag is on for this process. Default off.
func CodeQualityInspectComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeQualityInspectComputeEnvVar)
}

// WithCodeQualityInspectCompute switches the quality-inspect
// compute flag on this server and returns the server for chaining.
// Default (zero value) is off: the core forward, byte for byte.
func (s *Server) WithCodeQualityInspectCompute(on bool) *Server {
	s.codeQualityInspectCompute = on
	return s
}

// WithCodeQualityInspectHandler attaches h as the flag-ON local
// handler (the coreserve mount the boot built over the graph
// reader) and returns the server for chaining. A nil h is the
// unconfigured lane: flag-ON calls answer the dest local 503 and
// never forward. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithCodeQualityInspectHandler(h http.Handler) *Server {
	s.codeQualityInspectHandler = h
	return s
}

// buildCodeQualityInspectHandler mounts ONLY the POST
// /api/v0/code/quality/inspect route over the already-opened
// stores and returns it as the flag-ON lane handler. deps carries
// the boot's guarded graph reader, guarded content reader, and
// profile (coreserve v0.8.0 exports no standalone ContentStore
// type, so the Deps struct that carries all three is the
// parameter). It opens no drivers, pools, or transports: the
// readers stay owned by the boot's shared code-stores base, which
// also owns their close.
//
// A nil graph reader never reaches the mount — upstream
// MountCodeQualityInspect dispatches on it with no nil guard — so
// the builder returns nil and the lane serves the dest local 503.
// A nil mux-equivalent failure cannot happen: the mount only fails
// on a nil mux, which the builder never passes.
func buildCodeQualityInspectHandler(deps coreserve.CodeGraphScanDeps) http.Handler {
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeQualityInspect(mux, deps); err != nil {
		return nil
	}
	return mux
}

// serveCodeQualityInspectRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the
// ON lane core-free while the OFF lane keeps its documented
// forward.
func (s *Server) serveCodeQualityInspectRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeQualityInspectCompute {
		s.serveCodeQualityInspectLocal(w, r)
		return
	}
	s.serveCodeScanTerminated(w, r)
}

// serveCodeQualityInspectLocal terminates one shared-key
// quality-inspect POST locally with zero core contact.
func (s *Server) serveCodeQualityInspectLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeQualityInspectLocalAs(w, r, true)
}

// serveCodeQualityInspectLocalAs is the quality-inspect spelling
// of the shared local core (api/code_local.go), kept as the test
// seam the deny branch drives. The lane supplies its handler,
// its family authorizer, its deny message, and its two fixed
// messages; the shared core owns origin, budget, principal, and
// outcome filing. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// the unconfigured message, and a handler is never mounted over
// a nil reader (see the package doc: nil graph refuses at
// build).
func (s *Server) serveCodeQualityInspectLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeQualityInspectHandler,
		authorizeCodeScanSharedKey, codeScanFamilyDenyMessage,
		codeQualityInspectBudgetMessage, codeQualityInspectUnconfiguredMessage)
}
