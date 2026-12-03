// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
)

// Code-structure inventory flag-gated local compute (satellite
// eshu-hq/eshu-api#395, epic #69): the first of the two
// code-investigation dark lanes (docs/decisions/code-flow-census.md
// records the flow family; the investigation census records this
// lane's union manifest), on the pattern the code-flow pilot (#383)
// proved and the taint-path lane (#386) extended. The route keeps
// its W6c wave entry (api/code_investigation_wave.go) and the wave
// gate; only the terminal behind the untouched gate changes, through
// the flag switch below, and only for structure/inventory. The
// topics/investigate route (#397) shares the Deps shape but is a
// different leaf and keeps its core forward here.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeInvestigationTerminated, the core forward,
// and the handler is never touched. Flag ON serves the shared-key
// class locally through the shared code-stores core
// (api/code_local.go), in the investigation spelling
// (serveCodeStructureInventoryLocalAs): the pinned
// coreserve structure-inventory mount
// (MountCodeStructureInventory over NewCodeContentReader, built by
// the shared code-stores base over the same least-privilege content
// pool and union grant manifest as the other shared-stores lanes —
// the read is
// kind-parameterized, so no new credential class) answers in-process
// with zero core-origin HTTP calls. Byte parity comes from running
// core code: this lane owns no SQL and no handler bytes.
//
// Named divergences are the pilot's, pinned by tests: only
// canonical repository ids resolve (Neo4j is nil in the lane deps,
// so a name/slug selector answers core's 400 where prod answers
// 200); the slash twin gets the library mux's 404, as core's own
// mux answers it; the 30 s budget answers the retryable 503 when
// the library returns without writing after expiry.
//
// The lane opens no drivers and no pools: the boot (shared
// code-stores base, landing separately) builds the handler over its
// already-opened content store and attaches it with
// WithCodeStructureInventoryHandler. A nil handler is the
// unconfigured lane: flag-ON calls answer the dest local 503
// naming unconfiguredMessage and never forward. A handler mounted
// over a literal-nil reader answers core's own store-unavailable
// 503.

// codeStructureInventoryPath is the route path the W6c wave carries
// for this lane. The api tests spell the same path; the wave table
// is the frozen source.
const codeStructureInventoryPath = "/api/v0/code/structure/inventory"

// CodeStructureInventoryRequestBudget bounds one local
// structure-inventory library call end to end; it is the shared
// code-flow local budget (api/code_flow_local.go), which equals the
// relay dispatch timeout and stays under the server write timeout.
const CodeStructureInventoryRequestBudget = codeFlowLocalBudget

// codeStructureInventoryBudgetMessage is the fixed expiry message.
// It names no store, driver, or role.
const codeStructureInventoryBudgetMessage = "eshu-api: the code-structure inventory compute library did not answer within the request budget; retry"

// codeStructureInventoryUnconfiguredMessage is the fixed dest
// local 503 body for the unconfigured lane: flag ON with no
// handler mounted answers it and never forwards.
const codeStructureInventoryUnconfiguredMessage = "eshu-api: code-structure inventory compute is not configured"

// CodeStructureInventoryComputeEnabled reports whether the
// structure-inventory compute flag is on for this process.
// Default off.
func CodeStructureInventoryComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeStructureInventoryComputeEnvVar)
}

// WithCodeStructureInventoryCompute switches the
// structure-inventory compute flag on this server and returns the
// server for chaining. Default (zero value) is off: the core
// forward, byte for byte.
func (s *Server) WithCodeStructureInventoryCompute(on bool) *Server {
	s.codeStructureInventoryCompute = on
	return s
}

// WithCodeStructureInventoryHandler attaches h as the flag-ON local
// handler (the coreserve mount the boot built over the content
// reader pool) and returns the server for chaining. A nil h is the
// unconfigured lane: flag-ON calls answer the dest local 503 and
// never forward. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithCodeStructureInventoryHandler(h http.Handler) *Server {
	s.codeStructureInventoryHandler = h
	return s
}

// serveCodeStructureInventoryRouted is the flag switch: OFF serves
// the core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the ON
// lane core-free while the OFF lane keeps its documented forward.
// The shared code-stores base wires this switch as the
// structure/inventory terminal behind the untouched W6c wave gate.
func (s *Server) serveCodeStructureInventoryRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeStructureInventoryCompute {
		s.serveCodeStructureInventoryLocal(w, r)
		return
	}
	s.serveCodeInvestigationTerminated(w, r)
}

// serveCodeStructureInventoryLocal terminates one shared-key
// structure-inventory POST locally with zero core contact.
func (s *Server) serveCodeStructureInventoryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeStructureInventoryLocalAs(w, r, true)
}

// serveCodeStructureInventoryLocalAs is the structure-inventory
// spelling of the shared local-serve core (api/code_local.go):
// the lane supplies its handler, the investigation family
// authorizer, its deny message, and its two fixed messages, and
// the shared core owns origin, budget, principal, and outcome
// filing. It is the test seam the deny branch drives. The family
// authorizer and deny message stay investigation-spelled (not the
// flow family's) so the D8 scoped/session hookup point resolves
// per family. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// the unconfigured message, and a handler mounted over a
// literal-nil content store answers core's own store-unavailable
// 503.
func (s *Server) serveCodeStructureInventoryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeStructureInventoryHandler,
		authorizeCodeInvestigationSharedKey, codeInvestigationFamilyDenyMessage,
		codeStructureInventoryBudgetMessage, codeStructureInventoryUnconfiguredMessage)
}
