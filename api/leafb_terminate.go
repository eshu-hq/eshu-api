// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// D2 Leaf B Native-now termination engine (Refs eshu-hq/eshu#9669,
// part of #6707). The wave table lives in leafb_wave.go; this file
// owns the serving contract: the wave gate, the terminated reader,
// the public carve-out readers, and the doc-UI shells.
//
// Lane rule (arbiter D-wave ruling, decision 4): shared-key callers
// terminate natively; credential classes dest cannot resolve (scoped
// tokens, OIDC bearers, browser sessions) relay explicitly — core
// judges, core bytes come back untouched, dest invents no 401, 403,
// 404, or 500 for them; credential-less callers get the standing dest
// 401. The only dest-synthesized errors on the terminated path are
// the gate 401, the future-resolver family 403, and the permanent
// local 503 when no core origin is configured (never Retry-After).

// authorizeLeafBSharedKey reports whether an identity carrying
// allScopes may terminate a wave-gated read natively. The only
// identity dest can construct today is the shared-key holder, which
// core maps to AllScopes, so the wave gate passes true and core
// re-judges every forwarded call as backstop (tenant scope,
// permission catalog, governance mode — which is also where the live
// 403s and mode-dependent denials come from). The false branch is the
// hookup point for the day dest gains a scoped/session resolver; until
// then it stays a plain deny (no invented reason codes, no audit
// widening). One shared authorizer covers all 12 gated wave routes:
// they share the shared-key trust root until D8 resolves per-class
// handling, and the contract record (contracts/leafb-native-now.md)
// carries the scope-honesty label for each family.
func authorizeLeafBSharedKey(allScopes bool) bool {
	return allScopes
}

// leafbFamilyDenyMessage is the documented family-403 text the dest
// authorizer adds on the unreachable-until-D8 deny branch.
const leafbFamilyDenyMessage = "all-scopes operator authorization is required"

// serveLeafBTerminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveLeafBTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveLeafBTerminatedAs(w, r, true)
}

// serveLeafBTerminatedAs is the testable core of the terminated
// reader: allScopes is the resolved caller scope. The wave gate always
// passes true today (the shared key maps to AllScopes in core); the
// false branch is the hookup point for the day dest gains a
// scoped/session resolver, and it stays a plain deny until then. Like
// dispatch, it fails closed with the permanent 503 when no core origin
// is configured, so a native route can never dereference an
// unconfigured origin.
func (s *Server) serveLeafBTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A deny
	// never dispatches: it files the denied outcome on the native lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeLeafBSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			leafbFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// leafbWaveGate fronts the 12 wave-gated routes. A valid shared key
// terminates (next); a request carrying any other credential — a
// non-key Bearer (scoped token, OIDC) or a session cookie — relays
// explicitly to the core on the relay lane, so core judges the class
// dest cannot resolve and dest invents no failure for it; a
// credential-less request gets the standing dest 401 with zero outbound
// contact. An empty configured key fails closed like RequireAuth.
func (s *Server) leafbWaveGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
