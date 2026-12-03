// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-graph call-graph-metrics flag-gated local compute (satellite
// eshu-hq/eshu-api#374): the third lane of the code-graph census.
// The route keeps its G-a wave entry (api/code_graph_wave.go) and
// the untouched wave gate; only the terminal behind that gate
// changes, through a wave-terminal selector the shared graph family
// file will add, and only for call-graph/metrics.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeGraphTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared local-serve shape the code-flow lanes
// proved (api/code_flow_local.go): the pinned coreserve metrics
// mount (MountCodeCallGraphMetrics over the already-opened graph
// stores, built by cmd/eshu-api over the shared graph handle plus
// the guarded content pool) answers in-process with zero
// core-origin HTTP calls. Byte parity comes from running core code:
// this lane owns no SQL and no handler bytes.
//
// Nil posture differs from the flow lanes on purpose: the metrics
// seam has no upstream nil-graph guard, so a nil Neo4j must never
// be dispatched into a mount. codeCallGraphMetricsHandler returns
// nil for a nil reader, leaving the lane handler nil so flag-ON
// calls answer the dest local 503 — never a forward, never a mount
// over nil. Content nil mounts degraded (selector-only): canonical
// repository ids resolve without a store while aliases stay refused.
// The GraphBackend selector is inert on this seam (core documents it
// as forwarded unread); the builder still takes it so every graph
// lane shares one boot shape.
//
// Named divergences are the flow pilot's, pinned by tests: only
// canonical repository ids resolve (Content is nil, so a name/alias
// selector answers core's 400 where prod answers 200); the slash
// twin gets the library mux's 404, as core's own mux answers it;
// the 30 s budget answers the retryable 503 when the library returns
// without writing after expiry.

// The call-graph-metrics compute flag is the canonical
// CodeCallGraphMetricsComputeEnvVar in api/code_stores_compute.go
// (shared satellite base), read once at boot by cmd/eshu-api;
// unset or any other value keeps the route on its core forward.
// Rollback is this one boolean.

// codeCallGraphMetricsPath is the route path the G-a wave carries
// for this lane. The api tests spell the same path; the wave table
// is the frozen source.
const codeCallGraphMetricsPath = "/api/v0/code/call-graph/metrics"

// CodeCallGraphMetricsRequestBudget bounds one local metrics
// library call end to end; it is the shared code-flow local budget
// (api/code_flow_local.go).
const CodeCallGraphMetricsRequestBudget = codeFlowLocalBudget

// codeCallGraphMetricsBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeCallGraphMetricsBudgetMessage = "eshu-api: the code-graph call-graph-metrics compute library did not answer within the request budget; retry"

// codeCallGraphMetricsUnconfiguredMessage is the fixed message for
// the flag-ON unconfigured lane. It names no store, driver, or
// role.
const codeCallGraphMetricsUnconfiguredMessage = "eshu-api: code-graph call-graph-metrics compute is not configured"

// CodeCallGraphMetricsComputeEnabled reports whether the
// call-graph-metrics compute flag is on for this process. Default
// off.
func CodeCallGraphMetricsComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeCallGraphMetricsComputeEnvVar)
}

// WithCodeCallGraphMetricsCompute switches the call-graph-metrics
// compute flag on this server and returns the server for chaining.
// Default (zero value) is off: the core forward, byte for byte.
func (s *Server) WithCodeCallGraphMetricsCompute(on bool) *Server {
	s.codeCallGraphMetricsCompute = on
	return s
}

// WithCodeCallGraphMetricsHandler attaches h as the flag-ON local
// handler (the coreserve mount the boot built over the
// already-opened graph stores) and returns the server for chaining.
// A nil h is the unconfigured lane: flag-ON calls answer the dest
// local 503 and never forward. Pass a nil interface, never a
// typed-nil handler.
func (s *Server) WithCodeCallGraphMetricsHandler(h http.Handler) *Server {
	s.codeCallGraphMetricsHandler = h
	return s
}

// codeCallGraphMetricsHandler builds the flag-ON local handler over
// the already-opened stores: backend selects the graph adapter
// while deps carries the opened Neo4j and content readers plus the
// profile. The backend selector is inert on this seam (core forwards
// it unread); it stays in the signature so every graph lane shares
// one boot shape. A nil Neo4j reader refuses the build and returns
// nil — the metrics seam has no upstream nil-graph guard, so the
// reader must never be dispatched into a mount. A nil mux error
// likewise returns nil. The boot attaches a non-nil result through
// WithCodeCallGraphMetricsHandler and leaves the lane unconfigured
// otherwise.
func codeCallGraphMetricsHandler(backend coreserve.GraphBackend, deps coreserve.CodeGraphDeps) http.Handler {
	deps.GraphBackend = backend
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeCallGraphMetrics(mux, deps); err != nil {
		return nil
	}
	return mux
}

// serveCodeCallGraphMetricsRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the ON
// lane core-free while the OFF lane keeps its documented forward.
func (s *Server) serveCodeCallGraphMetricsRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeCallGraphMetricsCompute {
		s.serveCodeCallGraphMetricsLocal(w, r)
		return
	}
	s.serveCodeGraphTerminated(w, r)
}

// serveCodeCallGraphMetricsLocal terminates one shared-key
// call-graph-metrics POST locally with zero core contact.
func (s *Server) serveCodeCallGraphMetricsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeCallGraphMetricsLocalAs(w, r, true)
}

// serveCodeCallGraphMetricsLocalAs is the call-graph-metrics
// spelling of the shared local-serve core (api/code_local.go): the
// lane supplies its handler, the code-graph family authorizer, its
// deny message, and its two fixed messages, and the shared core
// owns origin, budget, principal, and outcome filing. Kept as the
// test seam the deny branch drives.
func (s *Server) serveCodeCallGraphMetricsLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeCallGraphMetricsHandler,
		authorizeCodeGraphSharedKey, codeGraphFamilyDenyMessage,
		codeCallGraphMetricsBudgetMessage, codeCallGraphMetricsUnconfiguredMessage)
}
