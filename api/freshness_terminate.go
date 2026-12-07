// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Wave-1 Freshness reads termination engine (Refs eshu-hq/eshu#9669,
// D13 tracker eshu-hq/eshu#10491, satellite eshu-hq/eshu-api#72). The
// wave table lives in freshness_wave.go; this file owns the serving
// contract: the wave gate and the terminated reader.
//
// Lane rule (arbiter D-wave ruling, decision 4, via the D2/D5 waves):
// shared-key callers terminate natively; credential classes dest
// cannot resolve (scoped tokens, OIDC bearers, browser sessions) relay
// explicitly — core judges, core bytes come back untouched, dest
// invents no 401, 403, 404, or 500 for them; credential-less callers
// get the standing dest 401. The only dest-synthesized errors on the
// terminated path are the gate 401, the future-resolver family 403,
// and the permanent local 503 when no core origin is configured
// (never Retry-After).
//
// Cookie rule: session cookies (eshu_session, __Host-eshu_session)
// and non-key Bearer tokens require unifiedAuth (ESHU_API_UNIFIED_AUTH=1)
// and otherwise fail closed locally with 401; junk cookies always
// return 401 with zero outbound calls.

// authorizeFreshnessSharedKey reports whether an identity carrying
// allScopes may terminate a Wave-1 read natively. The only identity
// dest can construct today is the shared-key holder, which core maps
// to AllScopes, so the wave gate passes true; under flag OFF core
// re-judges every forwarded call as backstop (tenant scope, permission
// catalog, governance mode — which is also where the live 403s and
// mode-dependent denials come from), while under flag ON
// (ESHU_API_FRESHNESS_COMPUTE) the local coreserve mux enforces the
// shared key and governance with zero core calls. The false branch is
// the hookup point for the day dest gains a scoped/session resolver;
// until then it stays a plain deny (no invented reason codes, no audit
// widening). One shared authorizer covers all 3 Wave-1 routes: they
// share the shared-key trust root until D8 resolves per-class
// handling, and the contract record
// (contracts/freshness-wave.md) carries the scope-honesty label.
func authorizeFreshnessSharedKey(allScopes bool) bool {
	return allScopes
}

// freshnessFamilyDenyMessage is the documented family-403 text the
// dest authorizer adds on the unreachable-until-D8 deny branch.
const freshnessFamilyDenyMessage = "all-scopes operator authorization is required"

// serveFreshnessTerminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveFreshnessTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveFreshnessTerminatedAs(w, r, true)
}

// serveFreshnessTerminatedAs is the testable core of the terminated
// reader: allScopes is the resolved caller scope. The wave gate always
// passes true today (the shared key maps to AllScopes in core); the
// false branch is the hookup point for the day dest gains a
// scoped/session resolver, and it stays a plain deny until then. Like
// dispatch, it fails closed with the permanent 503 when no core origin
// is configured, so a native route can never dereference an
// unconfigured origin.
func (s *Server) serveFreshnessTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A deny
	// never dispatches: it files the denied outcome on the native lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeFreshnessSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			freshnessFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// freshnessTerminatedHandler selects the terminated handler for one
// Wave-1 route: the changed-since leg, the generations leg, or the
// service changed-since leg. Any other route fails closed with 404
// instead of silently riding a leg: routes() only passes freshnessWave
// entries, so a future table add without a handler here (and in the
// mirror test) breaks loudly. Lives here (not in routes()) so the
// shared router stays under the file-size cap.
func (s *Server) freshnessTerminatedHandler(route string) func(http.ResponseWriter, *http.Request) {
	switch route {
	case freshnessChangedSincePath:
		return s.serveFreshnessTerminated
	case freshnessGenerationsPath:
		return s.serveFreshnessTerminated
	case freshnessServiceChangedSincePath:
		return s.serveFreshnessTerminated
	default:
		return s.serveFreshnessUnknownRouteTerminated
	}
}

// serveFreshnessUnknownRouteTerminated answers any route the
// terminated table does not know: 404, never a leg handler.
// Unreachable through routes(); it makes a future table add without a
// handler fail loudly instead of silently riding a leg.
func (s *Server) serveFreshnessUnknownRouteTerminated(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusNotFound, http.StatusText(http.StatusNotFound),
		"eshu-api: unknown Freshness terminated route; no core routes are served")
}

// freshnessReadGate fronts the 3 Wave-1 routes. A valid shared key
// terminates (next); a request carrying any other credential — a
// non-key Bearer [REDACTED] a foreign credential class (scoped
// token, OIDC) or a session-cookie-shaped Cookie — relays explicitly
// to the same core route on the relay lane, so core judges the class
// dest cannot resolve and dest invents no failure for it; a
// credential-less request (or a junk-cookie carrier, per the D2
// follow-up lesson) gets the standing dest 401 with zero core
// contact. An empty configured key fails closed like RequireAuth.
func (s *Server) freshnessReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
