// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// D3 admin/identity/recovery reads termination engine (Refs
// eshu-hq/eshu#9669, part of #6707). The wave table lives in
// d3_wave.go; this file owns the serving contract: the wave gate, the
// terminated reader, and the session-cookie shape check.
//
// Lane rule (arbiter D-wave ruling, decision 4, via the D2 wave):
// shared-key callers terminate natively; credential classes dest
// cannot resolve (scoped tokens, OIDC bearers, browser sessions) relay
// explicitly — core judges, core bytes come back untouched, dest
// invents no 401, 403, 404, or 500 for them; credential-less callers
// get the standing dest 401. The only dest-synthesized errors on the
// terminated path are the gate 401, the future-resolver family 403,
// and the permanent local 503 when no core origin is configured
// (never Retry-After).
//
// Cookie rule (D2 follow-up lesson): only session-cookie-shaped
// credentials relay. A Cookie header carrying the eshu_session (or
// __Host-eshu_session) member names a browser-session caller and
// relays explicitly; any other Cookie (junk) is not a credential and
// stays dest-401 with zero core contact, exactly like a
// credential-less caller.

// authorizeD3SharedKey reports whether an identity carrying
// allScopes may terminate a D3 read natively. The only identity dest
// can construct today is the shared-key holder, which core maps to
// AllScopes, so the wave gate passes true and core re-judges every
// forwarded call as backstop (tenant scope, permission catalog,
// governance mode — which is also where the live 403s and
// mode-dependent denials come from). The false branch is the hookup
// point for the day dest gains a scoped/session resolver; until then
// it stays a plain deny (no invented reason codes, no audit
// widening). One shared authorizer covers all 16 D3 wave routes: they
// share the shared-key trust root until D8 resolves per-class
// handling, and the contract record (contracts/d3-admin-reads.md)
// carries the scope-honesty label for each family.
func authorizeD3SharedKey(allScopes bool) bool {
	return allScopes
}

// d3FamilyDenyMessage is the documented family-403 text the dest
// authorizer adds on the unreachable-until-D8 deny branch.
const d3FamilyDenyMessage = "all-scopes operator authorization is required"

// serveD3Terminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveD3Terminated(w http.ResponseWriter, r *http.Request) {
	s.serveD3TerminatedAs(w, r, true)
}

// serveD3TerminatedAs is the testable core of the terminated reader:
// allScopes is the resolved caller scope. The wave gate always passes
// true today (the shared key maps to AllScopes in core); the false
// branch is the hookup point for the day dest gains a
// scoped/session resolver, and it stays a plain deny until then. Like
// dispatch, it fails closed with the permanent 503 when no core origin
// is configured, so a native route can never dereference an
// unconfigured origin.
func (s *Server) serveD3TerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A deny
	// never dispatches: it files the denied outcome on the native lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeD3SharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			d3FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// d3ReadGate fronts the 16 D3 wave routes. A valid shared key
// terminates (next); a request carrying any other credential — a
// non-key Bearer (scoped token, OIDC) or a session-cookie-shaped
// Cookie — relays explicitly to the core on the relay lane, so core
// judges the class dest cannot resolve and dest invents no failure
// for it; a credential-less request (or a junk-cookie carrier, per the
// D2 follow-up lesson) gets the standing dest 401 with zero core
// contact. An empty configured key fails closed like RequireAuth.
func (s *Server) d3ReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
