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

// Code relationship-story flag-gated local compute (satellite
// eshu-hq/eshu-api#391, epic #69): the dark lane for POST
// /api/v0/code/relationships/story. The route keeps its G-b wave
// entry (api/relationship_wave.go) and the registerRelationshipWave
// loop; only the terminal behind the untouched wave gate changes,
// through relationshipWaveTerminal
// (api/relationship_wave_terminal.go), and only for
// /code/relationships/story — /code/relationships (#390) keeps its
// own leaf on the same gate.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveRelationshipTerminated, the core forward, and
// the handler is never touched. Flag ON serves the shared-key class
// locally through the lane core below (serveCodeRelationshipStoryLocalAs,
// the LocalAs seam the deny branch drives): the pinned coreserve
// story mount answers in-process with zero core-origin HTTP calls.
// Byte parity comes from running core code: this lane owns no SQL
// and no handler bytes; the boot supplies the already-opened stores
// (never opened here) and the GraphBackend from the CodeGraph
// handle's Backend().
//
// ON never falls back to core (ADR-0002 binary ownership): a
// missing handler answers the dest local 503, and a handler built
// over literal-nil stores answers core's own store-unavailable 503.
// ContentRelationships is always the non-nil production builder:
// a nil builder would keep core's fail-closed 503 on the
// content-fallback path, so the builder assigns it unconditionally.
//
// The request reaches the library with core's shared principal
// injected (ContextWithSharedAuthContext, the admin-mutation seam):
// the wave gate already judged the shared key, which core maps to
// AllScopes, so the handler's grant check sees exactly the
// principal a forwarded call carries today. Foreign credential
// classes still relay explicitly through relationshipReadGate,
// exactly as on the terminated path.

// CodeRelationshipStoryComputeEnvVar is the relationship-story
// compute flag. The literal lives canonically as
// CodeRelationshipsStoryComputeEnvVar in api/code_stores_compute.go
// (shared satellite base); this alias keeps the lane's route-named
// vocabulary. Read once at boot by cmd/eshu-api; unset or any other
// value keeps the route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation. Rollback is this one boolean.
const CodeRelationshipStoryComputeEnvVar = CodeRelationshipsStoryComputeEnvVar

// codeRelationshipStoryPath is the route path the G-b wave carries
// for this lane. The api tests spell the same path; the wave table
// is the frozen source.
const codeRelationshipStoryPath = "/api/v0/code/relationships/story"

// CodeRelationshipStoryRequestBudget bounds one local story
// library call end to end. It is the shared lane budget
// (api/code_flow_local.go): it equals the relay dispatch timeout
// and stays under the server write timeout (45 s).
const CodeRelationshipStoryRequestBudget = codeFlowLocalBudget

// codeRelationshipStoryBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeRelationshipStoryBudgetMessage = "eshu-api: the code relationship story compute library did not answer within the request budget; retry"

// CodeRelationshipStoryComputeEnabled reports whether the story
// compute flag is on for this process. Default off.
func CodeRelationshipStoryComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeRelationshipStoryComputeEnvVar)
}

// WithCodeRelationshipStoryCompute switches the story compute flag
// on this server and returns the server for chaining.
// Default (zero value) is off: the core forward, byte for byte.
func (s *Server) WithCodeRelationshipStoryCompute(on bool) *Server {
	s.codeRelationshipStoryCompute = on
	return s
}

// WithCodeRelationshipStoryHandler attaches h as the flag-ON local
// handler (the coreserve story mount
// BuildCodeRelationshipStoryHandler builds over the
// already-opened stores) and returns the server for chaining. A nil
// h is the unconfigured lane: flag-ON calls answer the dest local
// 503 and never forward. Pass a nil interface, never a typed-nil
// handler.
func (s *Server) WithCodeRelationshipStoryHandler(h http.Handler) *Server {
	s.codeRelationshipStoryHandler = h
	return s
}

// BuildCodeRelationshipStoryHandler mounts ONLY the POST
// /api/v0/code/relationships/story route over already-opened stores
// and returns the handler for the flag-ON lane. backend is the graph
// backend from the CodeGraph handle's Backend() at boot; deps
// carries the already-opened Neo4j and Content stores plus the
// profile (empty defaults to production, as the mount does). The
// builder assigns ContentRelationships unconditionally to the
// non-nil production builder, so a caller can never mount the
// upstream fail-closed 503. It opens no drivers and no pools.
func BuildCodeRelationshipStoryHandler(backend coreserve.GraphBackend, deps coreserve.CodeRelationshipsDeps) (http.Handler, error) {
	deps.GraphBackend = backend
	deps.ContentRelationships = coreserve.NewCodeContentRelationshipBuilder()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeRelationshipStory(mux, deps); err != nil {
		return nil, err
	}
	return mux, nil
}

// serveCodeRelationshipStoryRouted is the flag switch: OFF serves
// the core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the
// ON lane core-free while the OFF lane keeps its documented
// forward.
func (s *Server) serveCodeRelationshipStoryRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeRelationshipStoryCompute {
		s.serveCodeRelationshipStoryLocal(w, r)
		return
	}
	s.serveRelationshipTerminated(w, r)
}

// serveCodeRelationshipStoryLocal terminates one shared-key story
// POST locally with zero core contact.
func (s *Server) serveCodeRelationshipStoryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeRelationshipStoryLocalAs(w, r, true)
}

// serveCodeRelationshipStoryLocalAs is the story spelling of the
// shared lane core (api/code_flow_local.go), kept as the test seam
// the deny branch drives: unconfigured origin, the family
// authorizer, then the library under the request budget on core's
// shared principal. The dispatch outcome is filed from the answer
// actually written. ON never falls back to core.
func (s *Server) serveCodeRelationshipStoryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeRelationshipSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			relationshipFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	if s.codeRelationshipStoryHandler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: code relationship story compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), codeFlowLocalBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	s.codeRelationshipStoryHandler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeRelationshipStoryBudgetMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}
