// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Code-divergence relay-leg termination engine (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#125). The wave table lives in
// code_divergence_wave.go; this file owns the serving contract: the
// wave gate and the terminated reader.
//
// Lane rule (arbiter supplemental ruling on eshu-hq/eshu-api#125,
// via the Wave-7 G-a lane): shared-key callers terminate natively;
// credential classes dest cannot resolve (scoped tokens, OIDC
// bearers, browser sessions) relay explicitly — core judges, core
// bytes come back untouched, dest invents no 401, 403, 404, 409,
// 422, or 500 for them; credential-less callers get the standing
// dest 401. The only dest-synthesized errors on the terminated path
// are the gate 401, the future-resolver family 403, and the
// permanent local 503 when no core origin is configured (never
// Retry-After).
//
// Cookie rule: session cookies (eshu_session, __Host-eshu_session)
// and non-key Bearer tokens require unifiedAuth (ESHU_API_UNIFIED_AUTH=1)
// and otherwise fail closed locally with 401; junk cookies always
// return 401 with zero outbound calls.
//
// Rollback is revert-to-relay: remove the
// s.registerCodeDivergenceWave(mux) call in routes() (or this lane's
// files) and the three divergence POSTs return to the generic relay
// behind RequireAuth. The spec absences stay disclosed either way. No
// data migrates and no other family moves.

// authorizeCodeDivergenceSharedKey reports whether an identity
// carrying allScopes may terminate a divergence read natively. The
// only identity dest can construct today is the shared-key holder,
// which core maps to AllScopes, so the wave gate passes true and
// core re-judges every forwarded call as backstop (tenant scope,
// permission catalog, governance mode — which is also where the
// live 403s and mode-dependent denials come from). The false branch
// is the hookup point for the day dest gains a scoped/session
// resolver; until then it stays a plain deny (no invented reason
// codes, no audit widening). One shared authorizer covers all three
// wave routes: they share the shared-key trust root until D8
// resolves per-class handling, and the contract record
// (contracts/code-divergence-termination.md) carries the
// scope-honesty label.
func authorizeCodeDivergenceSharedKey(allScopes bool) bool {
	return allScopes
}

// codeDivergenceFamilyDenyMessage is the documented family-403 text
// the dest authorizer adds on the unreachable-until-D8 deny branch.
const codeDivergenceFamilyDenyMessage = "all-scopes operator authorization is required"

// serveCodeDivergenceTerminatedAs is the testable core of the
// terminated reader: allScopes is the resolved caller scope. The
// wave gate always passes true today (the shared key maps to
// AllScopes in core); the false branch is the hookup point for the
// day dest gains a scoped/session resolver, and it stays a plain
// deny until then. Like dispatch, it fails closed with the permanent
// 503 when no core origin is configured, so a native route can never
// dereference an unconfigured origin.
func (s *Server) serveCodeDivergenceTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A
	// deny never dispatches: it files the denied outcome on the native
	// lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeCodeDivergenceSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			codeDivergenceFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// serveCodeDivergenceTerminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveCodeDivergenceTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveCodeDivergenceTerminatedAs(w, r, true)
}

// codeDivergenceReadGate fronts the 3 divergence routes. A valid
// shared key terminates (next); a request carrying any other
// credential — a non-key bearer naming a foreign credential class
// (scoped token, OIDC) or a session-cookie-shaped Cookie — relays
// explicitly to the same core route on the relay lane, so core
// judges the class dest cannot resolve and dest invents no failure
// for it; a credential-less request (or a junk-cookie carrier, per
// the D2 follow-up lesson) gets the standing dest 401 with zero core
// contact. An empty configured key fails closed like RequireAuth.
// The routes stay authed in this gate: no public carve-out exists in
// this lane.
func (s *Server) codeDivergenceReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
