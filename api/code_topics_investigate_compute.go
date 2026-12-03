// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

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
// through the flag switch below, and only for topics/investigate.
// The structure/inventory route (#395) shares the Deps shape but is
// a different leaf and keeps its core forward here.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeInvestigationTerminated, the core forward,
// and the handler is never touched. Flag ON serves the shared-key
// class locally through the investigation spelling of the shared
// local core (serveCodeTopicsInvestigateLocalAs): the pinned
// coreserve topic-investigation mount (MountCodeTopicInvestigation
// over NewCodeContentReader, built by the shared code-stores base
// over the same least-privilege content pool and union grant
// manifest as the secrets lane — the read is kind-parameterized,
// so no new credential class) answers in-process with zero
// core-origin HTTP calls. Byte parity comes from running core code:
// this lane owns no SQL and no handler bytes.
//
// Named divergences are the pilot's, pinned by tests: only
// canonical repository ids resolve (Neo4j is nil in the lane deps,
// so a name/slug selector answers core's 400 where prod resolves
// it); the slash twin gets the library mux's 404, as core's own
// mux answers it; the 30 s budget answers the retryable 503 when
// the library returns without writing after expiry.
//
// The lane opens no drivers and no pools: the boot (shared
// code-stores base, landing separately) builds the handler over its
// already-opened content store and attaches it with
// WithCodeTopicsInvestigateHandler. A nil handler is the
// unconfigured lane: flag-ON calls answer the dest local 503
// naming unconfiguredMessage and never forward. A handler mounted
// over a literal-nil reader answers core's own store-unavailable
// 503.

// CodeTopicsInvestigateComputeEnvVar is the topics-investigate
// compute flag. Read once at boot by the shared code-stores base;
// unset or any other value keeps the route on its core forward.
// "1" or "true" (trimmed, case-insensitive) switches the shared-key
// class to local computation. Rollback is this one boolean.
const CodeTopicsInvestigateComputeEnvVar = "ESHU_API_CODE_TOPICS_INVESTIGATE_COMPUTE"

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

// serveCodeTopicsInvestigateLocalAs is the topics-investigate
// spelling of the shared local-serve shape every dark lane uses
// (origin check → family authorizer → handler under the request
// budget on core's shared principal → outcome filed from the answer
// written): unconfigured origin, the investigation authorizer, then
// the library under the request budget. It is the test seam the
// deny branch drives. The family authorizer and deny message stay
// investigation-spelled (not the flow family's) so the D8
// scoped/session hookup point resolves per family.
func (s *Server) serveCodeTopicsInvestigateLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeCodeInvestigationSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			codeInvestigationFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	if s.codeTopicsInvestigateHandler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: code-topics investigate compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), CodeTopicsInvestigateRequestBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	s.codeTopicsInvestigateHandler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeTopicsInvestigateBudgetMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}
