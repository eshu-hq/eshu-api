// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Repository story relay-leg termination engine (Refs
// eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#97). The wave table
// lives in story_wave.go; this file owns the serving contract: the
// wave gate and the terminated reader.
//
// Lane rule (arbiter supplemental ruling on eshu-hq/eshu-api#97, via
// the Wave-2, W6a, W4, W8a, drift, relationship, and W5 entity/impact
// lanes): shared-key callers terminate natively; credential classes
// dest cannot resolve (scoped tokens, OIDC bearers, browser sessions)
// relay explicitly — core judges, core bytes come back untouched, dest
// invents no 401, 403, 404, or 500 for them; credential-less callers
// get the standing dest 401. The only dest-synthesized errors on the
// flag-OFF terminated path are the gate 401, the future-resolver
// family 403, and the permanent local 503 when no core origin is
// configured (no Retry-After); when ESHU_API_REPOSITORIES_COMPUTE is
// on, the local compute lane (api/repositories_compute_l6.go) also
// answers permanent local 503s when graph/reader is unready (no
// Retry-After) and a retryable 503 with Retry-After on request-budget
// expiry (pinned by TestRepositoriesStoryLocalAsMatrix).
//
// Cookie rule: session cookies (eshu_session, __Host-eshu_session)
// and non-key Bearer tokens require unifiedAuth (ESHU_API_UNIFIED_AUTH=1)
// and otherwise fail closed locally with 401; junk cookies always
// return 401 with zero outbound calls.
//
// Rollback is revert-to-relay: remove the s.registerStoryWave(mux)
// call in routes() (or this lane's files) and the story GET returns
// to the explicit D4 relay leg behind RequireAuth. The served spec
// fragment stays served either way. No data migrates and no other
// family moves.

// authorizeStorySharedKey reports whether an identity carrying
// allScopes may terminate the story read natively. The only identity
// dest can construct today is the shared-key holder, which core maps
// to AllScopes, so the wave gate passes true and core re-judges every
// forwarded call as backstop. The false branch is the hookup point for
// the day dest gains a scoped/session resolver; until then it stays a
// plain deny (no invented reason codes, no audit widening). The
// contract record (contracts/repository-story-termination.md) carries
// the scope-honesty label.
func authorizeStorySharedKey(allScopes bool) bool {
	return allScopes
}

// storyFamilyDenyMessage is the documented family-403 text the dest
// authorizer adds on the unreachable-until-D8 deny branch.
const storyFamilyDenyMessage = "all-scopes operator authorization is required"

// serveStoryTerminatedAs is the testable core of the terminated
// reader: allScopes is the resolved caller scope. The wave gate always
// passes true today (the shared key maps to AllScopes in core); the
// false branch is the hookup point for the day dest gains a
// scoped/session resolver, and it stays a plain deny until then. Like
// dispatch, it fails closed with the permanent 503 when no core origin
// is configured, so a native route can never dereference an
// unconfigured origin.
func (s *Server) serveStoryTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A
	// deny never dispatches: it files the denied outcome on the native
	// lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeStorySharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			storyFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// serveStoryTerminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveStoryTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveStoryTerminatedAs(w, r, true)
}

// storyReadGate fronts the story GET. A valid shared key terminates
// (next); a request carrying any other credential — a non-key Bearer
// token naming a foreign credential class (scoped token, OIDC) or a
// session-cookie-shaped Cookie — relays explicitly to the same core
// route on the relay lane, so core judges the class dest cannot
// resolve and dest invents no failure for it; a credential-less
// request (or a junk-cookie carrier, per the D2 follow-up lesson) gets
// the standing 401 with zero core contact. An empty configured key
// fails closed like RequireAuth. The route stays authed in this gate:
// no public carve-out exists in this lane.
func (s *Server) storyReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
