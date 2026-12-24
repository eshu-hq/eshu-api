// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// W4 Content search termination engine (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#111). The wave table lives in
// content_search_wave.go; this file owns the serving contract: the
// wave gate and the terminated reader.
//
// Lane rule (arbiter W4 ruling, decision 3, via the Wave-2 and W6a
// lanes): shared-key callers terminate natively; credential classes
// dest cannot resolve (scoped tokens, OIDC bearers, browser sessions)
// relay explicitly — core judges, core bytes come back untouched, dest
// invents no 401, 403, 404, or 500 for them; credential-less callers
// get the standing dest 401. The only dest-synthesized errors on the
// terminated path are the gate 401, the future-resolver family 403, and
// the permanent local 503 when no core origin is configured (never
// Retry-After).
//
// Cookie rule: session cookies (eshu_session, __Host-eshu_session)
// and non-key Bearer tokens require unifiedAuth (ESHU_API_UNIFIED_AUTH=1)
// and otherwise fail closed locally with 401; junk cookies always
// return 401 with zero outbound calls.
//
// Rollback is revert-to-relay: remove the
// s.registerContentSearchWave(mux) call in routes() (or this lane's
// files) and the four search POSTs return to the generic relay behind
// RequireAuth. The served fragment stays mounted either way only while
// the lane owns it — a rollback removes the fragment with the lane.
// No data migrates and no other family moves.

// authorizeContentSearchSharedKey reports whether an identity carrying
// allScopes may terminate a W4 search natively. The only identity dest
// can construct today is the shared-key holder, which core maps to
// AllScopes, so the wave gate passes true and core re-judges every
// forwarded call as backstop (tenant scope, permission catalog,
// governance mode — which is also where the live 403s and
// mode-dependent denials come from). The false branch is the hookup
// point for the day dest gains a scoped/session resolver; until then
// it stays a plain deny (no invented reason codes, no audit widening).
// One shared authorizer covers all 4 wave routes: they share the
// shared-key trust root until D8 resolves per-class handling, and the
// contract record (contracts/content-search-termination.md) carries the
// scope-honesty label.
func authorizeContentSearchSharedKey(allScopes bool) bool {
	return allScopes
}

// contentSearchFamilyDenyMessage is the documented family-403 text the
// dest authorizer adds on the unreachable-until-D8 deny branch.
const contentSearchFamilyDenyMessage = "all-scopes operator authorization is required"

// serveContentSearchTerminatedAs is the testable core of the terminated
// reader: allScopes is the resolved caller scope. The wave gate always
// passes true today (the shared key maps to AllScopes in core); the
// false branch is the hookup point for the day dest gains a
// scoped/session resolver, and it stays a plain deny until then. Like
// dispatch, it fails closed with the permanent 503 when no core origin
// is configured, so a native route can never dereference an
// unconfigured origin.
func (s *Server) serveContentSearchTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A
	// deny never dispatches: it files the denied outcome on the native
	// lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeContentSearchSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			contentSearchFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// contentSearchTerminatedHandler selects the terminal behind the W4
// wave gate for one route: the files, entities, dockerfile-installs,
// and php-config search legs each take their own line, so each content
// compute leaf flips only its own route. Any other route fails closed
// with 404 instead of silently riding a leg: registerContentSearchWave
// only passes contentSearchWave entries, so a future table add without
// a line here breaks loudly. Lives here (not in routes()) so the shared
// router stays under the file-size cap.
func (s *Server) contentSearchTerminatedHandler(route string) func(http.ResponseWriter, *http.Request) {
	switch route {
	case contentFilesSearchPath:
		return s.contentLocalTerminal(contentFilesSearchPath, s.serveContentSearchUnknownRouteTerminated)
	case contentEntitiesSearchPath:
		return s.contentLocalTerminal(contentEntitiesSearchPath, s.serveContentSearchUnknownRouteTerminated)
	case contentDockerfileInstallsSearchPath:
		return s.contentLocalTerminal(contentDockerfileInstallsSearchPath, s.serveContentSearchUnknownRouteTerminated)
	case contentPHPConfigSearchPath:
		return s.contentLocalTerminal(contentPHPConfigSearchPath, s.serveContentSearchUnknownRouteTerminated)
	default:
		return s.serveContentSearchUnknownRouteTerminated
	}
}

// serveContentSearchUnknownRouteTerminated answers any route the W4
// switch does not know: 404, never a leg handler. Unreachable through
// routes().
func (s *Server) serveContentSearchUnknownRouteTerminated(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusNotFound, http.StatusText(http.StatusNotFound),
		"eshu-api: unknown Content search terminated route; no core routes are served")
}

// serveContentSearchTerminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveContentSearchTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveContentSearchTerminatedAs(w, r, true)
}

// contentSearchReadGate fronts the 4 W4 routes. A valid shared key
// terminates (next); a request carrying any other credential — a
// non-key Bearer [REDACTED] a foreign credential class (scoped token,
// OIDC) or a session-cookie-shaped Cookie — relays explicitly to the
// same core route on the relay lane, so core judges the class dest
// cannot resolve and dest invents no failure for it; a credential-less
// request (or a junk-cookie carrier, per the D2 follow-up lesson) gets
// the standing dest 401 with zero core contact. An empty configured
// key fails closed like RequireAuth. The routes stay authed in this
// gate: no public carve-out exists in this lane.
func (s *Server) contentSearchReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
