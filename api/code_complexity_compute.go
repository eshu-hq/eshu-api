// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"

	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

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
func buildCodeComplexityHandler(deps codequery.CodeGraphScanDeps) http.Handler {
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	_ = codequery.MountCodeComplexity(mux, deps)
	return mux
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
