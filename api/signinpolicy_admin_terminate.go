// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// W7-read admin sign-in-policy GET termination engine (Refs
// eshu-hq/eshu#9669, D13 tracker eshu-hq/eshu#10491, satellite
// eshu-hq/eshu-api#72). The wave table lives below; this file owns
// the serving contract: the family wave gate and the terminated
// reader. The route previously rode the generic D2 Leaf B wave gate;
// this lane promotes it to family ownership under the
// SignInPolicyReadAdmission v0 pin (core eshu-hq/eshu#10432,
// satellite record contracts/upstream/
// sign_in_policy_read_admission_contract_test.go) with zero behavior
// change: same credential matrix, same forward, same bytes. The
// family's PATCH terminates natively behind its family writer gate
// (see api/signin.go); trailing-slash twins ride the same family
// route for the never-split reason; deeper subtrees and non-GET
// spellings stay on the generic relay behind RequireAuth.
//
// Lane rule (arbiter D-wave ruling, decision 4, via the D2/D5 waves):
// shared-key callers terminate natively; credential classes dest
// cannot resolve (scoped tokens, OIDC bearers, browser sessions)
// relay explicitly — core judges, core bytes come back untouched,
// dest invents no 401, 403, 404, or 500 for them; credential-less
// callers get the standing dest 401. The only dest-synthesized
// errors on the terminated path are the gate 401, the
// future-resolver family 403, and the permanent local 503 when no
// core origin is configured (never Retry-After).
//
// Cookie rule: the gate reuses hasLeafBSessionCookie from the D2
// lane — name-matched, non-empty value — so the credential matrix
// is bit-identical to the LeafB loop this route leaves. An
// empty-valued session cookie stays credential-less (dest 401 with
// zero core contact), exactly as today.

// adminSignInPolicyReadWave is the W7-read family wave: the single
// admin GET the lane terminates. It reuses the leafbRoute census
// shape with the wave-family serve kind so the LeafB frozen table
// keeps mirroring the core nativeNowWave entry by entry.
var adminSignInPolicyReadWave = []leafbRoute{
	{Method: "GET", Path: "/api/v0/auth/admin/sign-in-policy", Family: "sign_in_policy", Serve: leafbServeFamily, Fragment: "paths/auth/sign_in_policy.go"},
}

// registerAdminSignInPolicyRead registers the family wave explicitly
// inside the family gate, ahead of the generic proxy. Lives here (not
// in routes()) so the shared router stays under the file-size cap. The
// auth-G3 seam (api/auth_g3_wave.go) switches the GET and its twin on the
// compute flag per request; flag off it hands back this gated chain.
func (s *Server) registerAdminSignInPolicyRead(mux *http.ServeMux) {
	for _, entry := range adminSignInPolicyReadWave {
		route := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.authG3Seam(route, s.adminSignInPolicyReadGate(http.HandlerFunc(s.adminSignInPolicyTerminatedHandler(route)))))
		mux.Handle(route, gated)
		mux.Handle(route+"/", gated)
	}
}

// serveAdminSignInPolicyTerminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveAdminSignInPolicyTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveAdminSignInPolicyTerminatedAs(w, r, true)
}

// serveAdminSignInPolicyTerminatedAs is the testable core of the
// terminated reader: allScopes is the resolved caller scope. The
// family gate always passes true today (the shared key maps to
// AllScopes in core); the false branch is the hookup point for the
// day dest gains a scoped/session resolver, and it stays a plain
// deny until then. Like dispatch, it fails closed with the permanent
// 503 when no core origin is configured, so a native route can never
// dereference an unconfigured origin.
func (s *Server) serveAdminSignInPolicyTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A
	// deny never dispatches: it files the denied outcome on the native
	// lane. The authorizer is the sign-in-policy family authorizer
	// shared with the PATCH write-through (see api/signin.go): one
	// trust root for the family's authed legs.
	family := classifyFamily(r.URL.Path)
	if !authorizeSignInPolicyAdmin(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			"all-scopes operator authorization is required")
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// adminSignInPolicyTerminatedHandler selects the terminated handler
// for one family wave route: the admin GET. Any other route fails
// closed with 404 instead of silently riding the leg: routes() only
// passes family wave entries, so a future table add without a
// handler here breaks loudly.
func (s *Server) adminSignInPolicyTerminatedHandler(route string) func(http.ResponseWriter, *http.Request) {
	switch route {
	case "GET /api/v0/auth/admin/sign-in-policy":
		return s.serveAdminSignInPolicyTerminated
	default:
		return s.serveAdminSignInPolicyUnknownRouteTerminated
	}
}

// serveAdminSignInPolicyUnknownRouteTerminated answers any route the
// family table does not know: 404, never a leg handler. Unreachable
// through routes(); it makes a future table add without a handler
// fail loudly instead of silently riding the leg.
func (s *Server) serveAdminSignInPolicyUnknownRouteTerminated(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusNotFound, http.StatusText(http.StatusNotFound),
		"eshu-api: unknown admin sign-in-policy terminated route; no core routes are served")
}

// adminSignInPolicyReadGate fronts the family wave route. A valid
// shared key terminates (next); a request carrying any other
// credential — a non-key Bearer (scoped token, OIDC) or a
// session-cookie-shaped Cookie — relays explicitly to the same core
// route on the relay lane, so core judges the class dest cannot
// resolve and dest invents no failure for it; a credential-less
// request (or a junk-cookie carrier, per the D2 follow-up lesson)
// gets the standing dest 401 with zero core contact. An empty
// configured key fails closed like RequireAuth.
func (s *Server) adminSignInPolicyReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
