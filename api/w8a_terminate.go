// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// W8a satellite termination engine (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#100). The wave table lives in
// w8a_wave.go; this file owns the serving contract: the wave gate
// and the terminated reader.
//
// Lane rule (arbiter W8a ruling, via the D2-D6 waves, post-P8):
// shared-key callers terminate natively; credential classes dest
// cannot resolve (scoped tokens, OIDC bearers, browser sessions) fail
// closed locally at the wave gate (the gate 401, never a relay —
// credentials never cross, no core handler runs, P8 zero-relay);
// credential-less callers get the standing dest 401. The
// dest-synthesized errors on the terminated path are the gate 401,
// the future-resolver family 403, and the permanent local 503 when no
// local compute lane is wired (never Retry-After). A route a findings selector serves locally (the
// secrets/IAM GETs behind ESHU_API_SECRETS_IAM_COMPUTE,
// api/findings_lanes.go) adds two: the local 503 when the findings
// library or a store it needs is not ready (no Retry-After; the
// posture-summary route needs the graph as well as the reader), and
// the request-budget expiry 503 with Retry-After: 1, written only when
// the library returned without writing. Everything else there is the
// library's own answer, including the fixed 500 for a caller deadline
// inside the posture-summary graph leg, as core answers it
// (docs/decisions/secrets-iam-graph-errors.md). The status rows' own
// flag-on errors are in docs/decisions/status-read-census.md.
//
// Cookie rule: session cookies (eshu_session, __Host-eshu_session)
// and non-key Bearer tokens require unifiedAuth (ESHU_API_UNIFIED_AUTH=1)
// and otherwise fail closed locally with 401; junk cookies always
// return 401 with zero outbound calls.
//
// Rollback: unsetting a compute flag returns its route to the
// terminated local 503; removing the s.registerW8aWave(mux) call in
// routes() (or this lane's files) returns the 16 W8a wave routes to
// the /api/ dispatch catch-all local 503 behind RequireAuth
// (api/dispatch.go) — never to a generic relay, which no longer
// exists. No data migrates and no other family moves.

// authorizeW8aSharedKey reports whether an identity carrying
// allScopes may terminate a W8a read natively. The only identity
// dest can construct today is the shared-key holder, which core maps
// to AllScopes, so the wave gate passes true and no forwarded call
// exists for any backstop to re-judge — post-P8 denials are
// dest-synthesized (the gate 401, the family 403). The false branch
// is the hookup
// point for the day dest gains a scoped/session resolver; until then
// it stays a plain deny (no invented reason codes, no audit
// widening). One shared authorizer covers all 16 W8a wave routes:
// they share the shared-key trust root until D8 resolves per-class
// handling, and the contract record (contracts/w8a-termination.md)
// carries the scope-honesty label for each family.
func authorizeW8aSharedKey(allScopes bool) bool {
	return allScopes
}

// w8aFamilyDenyMessage is the documented family-403 text the dest
// authorizer adds on the unreachable-until-D8 deny branch.
const w8aFamilyDenyMessage = "all-scopes operator authorization is required"

// serveW8aTerminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveW8aTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveW8aTerminatedAs(w, r, true)
}

// serveW8aTerminatedAs is the testable core of the terminated
// reader: allScopes is the resolved caller scope. The wave gate
// always passes true today (the shared key maps to AllScopes in
// core); the false branch is the hookup point for the day dest
// gains a scoped/session resolver, and it stays a plain deny until
// then. Like dispatch, it fails closed with the permanent 503 when
// no core origin is configured, so a native route can never
// dereference an unconfigured origin.
func (s *Server) serveW8aTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A
	// deny never dispatches: it files the denied outcome on the
	// native lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeW8aSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			w8aFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// w8aReadGate fronts the 16 W8a wave routes. A valid shared key
// terminates (next); a request carrying any other credential — a
// non-key Bearer [REDACTED] a foreign credential class (scoped
// token, OIDC) or a session-cookie-shaped Cookie — fails closed
// locally at requireAuthGate (the gate 401 with zero core contact;
// unifiedAuth ON judges it locally through coreserve.WrapCoreAuth,
// never relaying); a credential-less request (or a junk-cookie
// carrier, per the D2 follow-up lesson) gets the standing dest 401
// with zero core contact. An empty configured key fails closed like
// RequireAuth.
// The route stays authed in this gate: no public carve-out exists in
// this lane, and keyless callers keep the standing 401 here.
func (s *Server) w8aReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
