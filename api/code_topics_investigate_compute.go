// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-topics investigation flag-gated local compute (satellite
// eshu-hq/eshu-api#397, epic #69): the second of the two
// code-investigation dark lanes (docs/decisions/code-flow-census.md
// records the flow family; the investigation census records this
// lane's union manifest), on the pattern the code-flow pilot (#383)
// proved and the structure-inventory lane (#395) extended. The route
// keeps its W6c wave entry (api/code_investigation_wave.go) and the
// wave gate; only the terminal behind the untouched gate changes,
// through the flag switch below selected per entry by
// codeInvestigationWaveTerminal
// (api/code_investigation_wave_terminal.go, the #379 dead-code
// pattern), and only for topics/investigate. The
// structure/inventory route (#395) shares the Deps shape but is a
// different leaf and keeps its core forward here.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeInvestigationTerminated, the core forward,
// and the handler is never touched. Flag ON serves the shared-key
// class locally through the shared code-flow local core
// (api/code_flow_local.go), the same core every flow lane serves
// through: the pinned coreserve topic-investigation mount
// (MountCodeTopicInvestigation over NewCodeContentReader, built by
// the shared code-stores base over the same least-privilege
// content pool and union grant manifest as the secrets lane — the
// read is kind-parameterized, so no new credential class) answers
// in-process with zero core-origin HTTP calls. Byte parity comes
// from running core code: this lane owns no SQL and no handler
// bytes. The shared core's authorizer and deny text are identical
// to this family's (both pass allScopes through; both deny with
// the same fixed message), and the family and outcome filing stay
// path-derived, so the D8 scoped/session hookup point still
// resolves per family from the request path.
//
// Named divergences are the pilot's, pinned by tests: only
// canonical repository ids resolve (no graph in the scripted lane
// deps, so a name/slug selector answers core's 400 where prod
// resolves it); the slash twin gets the library mux's 404, as
// core's own mux answers it; the 30 s budget answers the retryable
// 503 when the library returns without writing after expiry.
//
// The lane opens no drivers and no pools: the boot (shared
// code-stores base, landing separately) builds the handler with
// buildCodeTopicsInvestigateHandler over its already-opened stores
// (content, graph, profile) and attaches it with
// WithCodeTopicsInvestigateHandler. A nil handler is the
// unconfigured lane: flag-ON calls answer the dest local 503
// naming the unconfigured message and never forward. A handler
// mounted over a literal-nil reader answers core's own
// store-unavailable 503.

// CodeTopicsInvestigateComputeEnvVar lives with the other 23 code
// dark-lane flag literals in api/code_stores_compute.go (epic #69
// canonical list); this lane references that literal and owns only
// its setters, handler builder, and terminals below. Read once at
// boot by the shared code-stores base; unset or any other value
// keeps the route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation. Rollback is this one boolean.

// codeTopicsInvestigatePath is the route path the W6c wave carries
// for this lane. The api tests spell the same path; the wave table
// is the frozen source.
const codeTopicsInvestigatePath = "/api/v0/code/topics/investigate"

// CodeTopicsInvestigateRequestBudget bounds one local
// topics-investigate library call end to end; it is the shared
// code-flow local budget (api/code_flow_local.go), which equals the
// relay dispatch timeout and stays under the server write timeout.
const CodeTopicsInvestigateRequestBudget = codeFlowLocalBudget

// codeTopicsInvestigateBudgetMessage is the fixed expiry message.
// It names no store, driver, or role.
const codeTopicsInvestigateBudgetMessage = "eshu-api: the code-topics investigate compute library did not answer within the request budget; retry"

// CodeTopicsInvestigateComputeEnabled reports whether the
// topics-investigate compute flag is on for this process.
// Default off.
func CodeTopicsInvestigateComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeTopicsInvestigateComputeEnvVar)
}

// WithCodeTopicsInvestigateCompute switches the
// topics-investigate compute flag on this server and returns the
// server for chaining. Default (zero value) is off: the core
// forward, byte for byte.
func (s *Server) WithCodeTopicsInvestigateCompute(on bool) *Server {
	s.codeTopicsInvestigateCompute = on
	return s
}

// WithCodeTopicsInvestigateHandler attaches h as the flag-ON local
// handler (the coreserve mount the boot built over the content
// reader pool) and returns the server for chaining. A nil h is the
// unconfigured lane: flag-ON calls answer the dest local 503 and
// never forward. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithCodeTopicsInvestigateHandler(h http.Handler) *Server {
	s.codeTopicsInvestigateHandler = h
	return s
}

// serveCodeTopicsInvestigateRouted is the flag switch: OFF serves
// the core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the ON
// lane core-free while the OFF lane keeps its documented forward.
// The shared code-stores base wires this switch as the
// topics/investigate terminal behind the untouched W6c wave gate.
func (s *Server) serveCodeTopicsInvestigateRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeTopicsInvestigateCompute {
		s.serveCodeTopicsInvestigateLocal(w, r)
		return
	}
	s.serveCodeInvestigationTerminated(w, r)
}

// serveCodeTopicsInvestigateLocal terminates one shared-key
// topics-investigate POST locally with zero core contact.
func (s *Server) serveCodeTopicsInvestigateLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeTopicsInvestigateLocalAs(w, r, true)
}

// buildCodeTopicsInvestigateHandler mounts the pinned coreserve
// topic-investigation route over deps: the exact handler the boot
// attaches with WithCodeTopicsInvestigateHandler. deps carries the
// boot's already-opened stores (content, graph, profile); an empty
// Profile defaults to production inside the mount, and a nil graph
// keeps only canonical repository ids resolving. A mount over a
// literal-nil reader still registers and answers core's own
// store-unavailable 503.
func buildCodeTopicsInvestigateHandler(deps coreserve.CodeInvestigationDeps) (http.Handler, error) {
	mux := http.NewServeMux()
	if err := coreserve.MountCodeTopicInvestigation(mux, deps); err != nil {
		return nil, fmt.Errorf("mount code-topics investigate: %w", err)
	}
	return mux, nil
}

// serveCodeTopicsInvestigateLocalAs is the topics-investigate
// spelling of the shared code-flow local core
// (api/code_flow_local.go), kept as the test seam the deny branch
// drives — the taint-path shape (serveCodeFlowTaintPathLocalAs).
func (s *Server) serveCodeTopicsInvestigateLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeFlowLocalAs(w, r, allScopes, s.codeTopicsInvestigateHandler,
		codeTopicsInvestigateBudgetMessage,
		"eshu-api: code-topics investigate compute is not configured")
}
