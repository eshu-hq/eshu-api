// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Compare terminated-leg termination engine (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#72, gap 04). The wave table lives in
// compare_wave.go; this file owns the serving contract: the wave
// gate and the terminated reader.
//
// Lane rule (arbiter D-wave ruling, decision 4, via the D2-D6 waves,
// post-P8): shared-key callers terminate natively; credential classes
// dest cannot resolve (scoped tokens, OIDC bearers, browser sessions)
// fail closed locally at the wave gate (the gate 401, never a relay —
// credentials never cross, no core handler runs, P8 zero-relay);
// credential-less callers get the standing dest 401. The only
// dest-synthesized errors on the terminated path are the gate 401,
// the future-resolver family 403, and the permanent local 503 when no
// local compute lane is wired (never Retry-After).
//
// Cookie rule: session cookies (eshu_session, __Host-eshu_session)
// and non-key Bearer tokens require unifiedAuth (ESHU_API_UNIFIED_AUTH=1)
// and otherwise fail closed locally with 401; junk cookies always
// return 401 with zero outbound calls.
//
// Rollback: unsetting ESHU_API_COMPARE_COMPUTE returns the route to
// the terminated local 503; removing the s.registerCompareWave(mux)
// call in routes() (or this lane's files) returns the Compare POST to
// the /api/ dispatch catch-all local 503 behind RequireAuth
// (api/dispatch.go) — never to a generic relay, which no longer
// exists. No data migrates and no other family moves.

// authorizeCompareSharedKey reports whether an identity carrying
// allScopes may terminate the Compare POST natively. The only
// identity dest can construct today is the shared-key holder, so the
// wave gate passes true and no forwarded call exists for any backstop
// to re-judge — post-P8 denials are dest-synthesized (the gate 401,
// the family 403). The false branch
// is the hookup point for the day dest gains a scoped/session
// resolver; until then it stays a plain deny (no invented reason
// codes, no audit widening). The scope-honesty label for the family
// lives in the contract record
// (contracts/compare-termination.md).
func authorizeCompareSharedKey(allScopes bool) bool {
	return allScopes
}

// compareFamilyDenyMessage is the documented family-403 text the
// dest authorizer adds on the unreachable-until-D8 deny branch.
const compareFamilyDenyMessage = "all-scopes operator authorization is required"

// serveCompareTerminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveCompareTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveCompareTerminatedAs(w, r, true)
}

// serveCompareTerminatedAs is the testable core of the terminated
// reader: allScopes is the resolved caller scope. The wave gate
// always passes true today (only the shared-key identity resolves);
// the false branch is the hookup point for the day dest
// gains a scoped/session resolver, and it stays a plain deny until
// then. Like dispatch, it fails closed with the permanent 503 (no
// local compute lane is wired), so a native route answers locally
// with zero core contact.
func (s *Server) serveCompareTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A
	// deny never dispatches: it files the denied outcome on the
	// native lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeCompareSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			compareFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// compareReadGate fronts the Compare wave route. A valid shared key
// terminates (next); a request carrying any other credential — a
// non-key Bearer [REDACTED] a foreign credential class (scoped
// token, OIDC) or a session-cookie-shaped Cookie — fails closed
// locally at requireAuthGate (the gate 401 with zero core contact;
// unifiedAuth ON judges it locally through coreserve.WrapCoreAuth,
// never relaying); a
// credential-less request (or a junk-cookie carrier, per the D2
// follow-up lesson) gets the standing dest 401 with zero core
// contact. An empty configured key fails closed like RequireAuth.
// The route stays authed in this gate: no public carve-out exists in
// this lane, and keyless callers keep the standing 401 here.
func (s *Server) compareReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
