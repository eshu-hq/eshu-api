// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// W8b-narrow terminated-leg termination engine (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#101). The wave table lives in
// w8bnarrow_wave.go; this file owns the serving contract: the wave
// gate and the terminated reader.
//
// Lane rule (arbiter SUPPLEMENTAL-PIN-OWED rulings on
// eshu-hq/eshu-api#101, via the D2-D6 waves, the Wave-7 G-a lane, and
// the W8a lane, post-P8): shared-key callers terminate natively;
// credential classes dest cannot resolve (scoped tokens, OIDC bearers,
// browser sessions) fail closed locally at the wave gate (the gate 401,
// never a relay — credentials never cross, no core handler runs, P8
// zero-relay); credential-less callers get the standing dest 401. The
// only dest-synthesized errors on the terminated path are the gate 401,
// the future-resolver family 403, and the permanent local 503 when no
// local compute lane is wired (never Retry-After).
//
// Cookie rule: session cookies (eshu_session, __Host-eshu_session)
// and non-key Bearer tokens require unifiedAuth (ESHU_API_UNIFIED_AUTH=1)
// and otherwise fail closed locally with 401; junk cookies always
// return 401 with zero outbound calls.
//
// Rollback: unsetting a compute flag returns its route to the
// terminated local 503; removing the s.registerW8bNarrowWave(mux)
// call in routes() (or this lane's files) returns the 15 W8b-narrow
// routes to the /api/ dispatch catch-all local 503 behind RequireAuth
// (api/dispatch.go) — never to a generic relay, which no longer
// exists. The spec absences stay disclosed either way.
// No data migrates and no other family moves.

// authorizeW8bNarrowSharedKey reports whether an identity carrying
// allScopes may terminate a W8b-narrow read natively. The only
// identity dest can construct today is the shared-key holder, so the
// wave gate passes true and no forwarded call exists for any backstop
// to re-judge — post-P8 denials are dest-synthesized (the gate 401,
// the family 403). The false branch is the
// hookup point for the day dest gains a scoped/session resolver;
// until then it stays a plain deny (no invented reason codes, no
// audit widening). One shared authorizer covers all 15 wave routes:
// they share the shared-key trust root until D8 resolves per-class
// handling, and the contract record
// (contracts/w8b-narrow-termination.md) carries the scope-honesty
// label.
func authorizeW8bNarrowSharedKey(allScopes bool) bool {
	return allScopes
}

// w8bNarrowFamilyDenyMessage is the documented family-403 text the
// dest authorizer adds on the unreachable-until-D8 deny branch.
const w8bNarrowFamilyDenyMessage = "all-scopes operator authorization is required"

// serveW8bNarrowTerminatedAs is the testable core of the terminated
// reader: allScopes is the resolved caller scope. The wave gate
// always passes true today (only the shared-key identity resolves);
// the false branch is the hookup point for the day dest gains
// a scoped/session resolver, and it stays a plain deny until then.
// Like dispatch, it fails closed with the permanent 503 (no local
// compute lane is wired), so a native route answers locally with zero
// core contact.
func (s *Server) serveW8bNarrowTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A
	// deny never dispatches: it files the denied outcome on the native
	// lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeW8bNarrowSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			w8bNarrowFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// serveW8bNarrowTerminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveW8bNarrowTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveW8bNarrowTerminatedAs(w, r, true)
}

// w8bNarrowReadGate fronts the 15 W8b-narrow routes. A valid shared
// key terminates (next); a request carrying any other credential — a
// non-key bearer naming a foreign credential class (scoped token,
// OIDC) or a session-cookie-shaped Cookie — fails closed locally at
// requireAuthGate (the gate 401 with zero core contact; unifiedAuth ON
// judges it locally through coreserve.WrapCoreAuth, never relaying); a
// credential-less request (or a junk-cookie carrier, per the D2
// follow-up lesson) gets the standing 401 with zero core contact. An
// empty configured key fails closed like RequireAuth. The routes stay
// authed in this gate: no public carve-out exists in this lane.
func (s *Server) w8bNarrowReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
