// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// registerAuthMounts registers the /api/v0/auth/* mounts that live
// here: the admin identity, setup, provider-config, D8 and D9 lanes,
// the admin sign-in-policy read, and the two public G1 reads. The
// blocks moved here verbatim from routes() so the auth waves
// (G2..G7) can land without editing the shared router; the move is
// behavior-neutral because ServeMux resolves by pattern specificity,
// never by registration order (pinned by TestRouteTableGolden).
//
// Not every auth path registers here. Three groups stay in their own
// tables: the d3Wave admin GETs (api/d3_wave.go: api-tokens,
// idp-group-mappings, idp-providers, role-assignments, roles,
// local/invitations, audit/events, audit/summary), the six auth
// entries in leafbWave (api/leafb_wave.go: providers, sign-in-policy,
// admin sign-in-policy, and the three provider-configs reads), and
// the PATCH sign-in-policy route registered through the native
// singles (api/native_singles.go, signInPolicyRoute).
//
// Each wave registrar below is a no-op until its wave adds routes in
// its own auth_g<N>_wave.go. Registrars are explicit calls, never an
// init() registry or a global slice.
func (s *Server) registerAuthMounts(mux *http.ServeMux) {
	// Native dispatch, AdminIdentityMutations: the five tenant-scoped admin
	// identity mutation routes register explicitly with the AllScopes
	// authorizer, ahead of the /api/ fallback (dispatch.go). Each
	// trailing-slash spelling stays on the native route for the same
	// never-split reason; unconfigured routes fail closed locally with 503
	// backend_unavailable (details.reason=unconfigured) and zero outbound
	// core HTTP relay. The auth-G6 seam (api/auth_g6_seam.go) returns the
	// native chain unchanged for every route outside the G6 sets.
	for _, route := range adminIdentityRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.authG6Seam(route, s.requireAuthGate(http.HandlerFunc(s.adminIdentityWriteThrough)))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.authG6Seam(route, s.requireAuthGate(http.HandlerFunc(s.adminIdentityWriteThrough)))))
	}
	// Native dispatch, Setup (D10 GET plus W7-writers trio): the four
	// pre-auth first-run wizard routes are the strict arbiter-approved
	// carve-out (C-c1 APPROVED on eshu-hq/eshu#9669, graduated to D8-grade
	// public-route handling on the D10 wave): registered explicitly OUTSIDE
	// requireAuthGate, ahead of the /api/ fallback. The setup-state GET
	// terminates locally via the setup compute lane (see
	// setup_terminate.go); the three credential POSTs run through the G5
	// compute seam (unconfigured lanes fail closed locally with 503
	// backend_unavailable and zero outbound core HTTP relay). Each
	// trailing-slash spelling stays on its route's handler for the same
	// never-split reason. No other /api/* route leaves requireAuthGate in
	// this lane: the carve-out is exactly these four.
	mux.Handle(setupStateRoute, s.instrumented(viaNative, http.HandlerFunc(s.serveSetupStateRouted)))
	mux.Handle(setupStateRoute+"/", s.instrumented(viaNative, http.HandlerFunc(s.serveSetupStateRouted)))
	// The auth-G5 seam (api/auth_g5_seam.go) returns the setup handler
	// unchanged for every route outside the G5 sets.
	for _, route := range setupMutationRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.authG5Seam(route, http.HandlerFunc(s.setupWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.authG5Seam(route, http.HandlerFunc(s.setupWriteThrough))))
	}
	// Setup step 4 (core #12776) seals setup permanently and is
	// authenticated, so it registers behind requireAuthGate rather than
	// in the public carve-out above: flag OFF an unauthenticated caller
	// gets 401 and an authenticated one the terminated local 503; flag
	// ON the G5 seam hands it to the G5b library, which requires an
	// all-scope session and answers 403 otherwise. The trailing-slash
	// spelling rides the same chain for the never-split reason.
	for _, route := range setupAuthenticatedRoutes {
		gated := s.instrumented(viaNative, s.authG5Seam(route, s.requireAuthGate(http.HandlerFunc(s.setupWriteThrough))))
		mux.Handle(route, gated)
		mux.Handle(route+"/", gated)
	}
	// Native dispatch, AdminProviderConfigMutations: the six admin
	// provider-config mutation routes register explicitly with the
	// AllScopes authorizer, ahead of the /api/ fallback. Each
	// trailing-slash spelling stays on the native route for the same
	// never-split reason; unconfigured routes fail closed locally with 503
	// backend_unavailable (details.reason=unconfigured) and zero outbound
	// core HTTP relay. The create and update POSTs share path keys with the
	// family list/detail GETs, which Go dispatches separately by method onto
	// their own read lanes. The auth-G6 seam (api/auth_g6_seam.go) returns
	// the native chain unchanged for every route outside the G6 sets.
	for _, route := range providerConfigRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.authG6Seam(route, s.requireAuthGate(http.HandlerFunc(s.providerConfigWriteThrough)))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.authG6Seam(route, s.requireAuthGate(http.HandlerFunc(s.providerConfigWriteThrough)))))
	}
	// Native dispatch, SessionResolver auth routes (D8): the 18 authed
	// session/token-lifecycle routes cross d8Gate (requireAuthGate, which
	// resolves configured credentials locally and rejects unresolved or
	// missing credentials locally with 401); unconfigured compute lanes fail
	// closed locally with 503 backend_unavailable (details.reason=unconfigured)
	// and zero outbound core HTTP relay. Each trailing-slash spelling stays
	// on the native route for the same never-split reason. The auth-G2 seam
	// (api/auth_g2_wave.go) switches the three G2 reads on the compute flag
	// per request; the auth-G4 seam (api/auth_g4_wave.go) wraps it for the
	// seven session and token lifecycle routes, and the auth-G5 seam
	// (api/auth_g5_seam.go) wraps both for the G5 credential routes. The
	// registered patterns are identical either way.
	for _, route := range d8GatedRoutes {
		gated := s.instrumented(viaNative, s.authG5Seam(route, s.authG4Seam(route, s.authG2Seam(route, s.d8Gate(http.HandlerFunc(s.d8WriteThrough))))))
		mux.Handle(route, gated)
		// The two d8SlashSkip entries skip the slash double: their
		// slash subtree would panic against the
		// invitations/{invite_id}/revoke wildcard sibling. Those
		// spellings hit the /api/ fallback (dispatch.go), answering 401
		// for unauthenticated callers and local 503 backend_unavailable
		// (details.reason=unconfigured) for authorized callers with zero
		// outbound core HTTP relay.
		if !d8SlashSkip[route] {
			mux.Handle(route+"/", gated)
		}
	}
	// Native dispatch, SessionResolver public carve-out (D8, C-c1 grade):
	// the 4 pre-auth public routes register exactly those paths outside
	// every gate, ahead of the /api/ fallback. No other D8 route leaves
	// requireAuthGate in this lane: the carve-out is exactly these four
	// exact paths, and unconfigured lanes fail closed locally with 503
	// backend_unavailable (details.reason=unconfigured) and zero outbound
	// core HTTP relay. The auth-G5 seam (api/auth_g5_seam.go) returns the
	// public handler unchanged for every route outside the G5 sets.
	for _, route := range d8PublicRoutes {
		public := s.instrumented(viaNative, s.authG5Seam(route, http.HandlerFunc(s.d8PublicWriteThrough)))
		// Exact paths only: a trailing-slash twin would be a
		// subtree pattern swallowing /login/* past the auth
		// bypass, and the carve-out is exactly these four paths.
		// The slash spellings hit the /api/ fallback (dispatch.go):
		// requireAuthGate rejects missing/unresolved credentials locally
		// with 401, and authorized callers get local 503
		// backend_unavailable (details.reason=unconfigured) with zero
		// outbound core HTTP relay.
		mux.Handle(route, public)
	}
	// Native termination, OIDC-login pair (see api/oidc_terminate.go): the
	// 2 pre-auth public GETs terminate locally, registered at exact paths
	// outside every gate. GitHub/SAML ride their own lanes; non-GET
	// spellings hit the /api/ fallback behind requireAuthGate (401 when
	// unauthenticated, local 503 backend_unavailable when authorized). The
	// auth-G7 seam (api/auth_g7_seam.go) returns the terminated handler
	// unchanged for every route outside the G7 sets.
	for _, route := range d9Routes {
		terminated := s.instrumented(viaNative, s.authG7Seam(route, http.HandlerFunc(s.oidcTerminatedHandler(route))))
		// Exact paths only: a trailing-slash twin would be a
		// subtree pattern swallowing past the auth bypass, and the
		// carve-out is exactly these two paths. The slash spellings hit
		// the /api/ fallback (dispatch.go): requireAuthGate rejects
		// missing/unresolved credentials locally with 401, and authorized
		// callers get local 503 backend_unavailable
		// (details.reason=unconfigured) with zero outbound core HTTP relay.
		mux.Handle(route, terminated)
	}
	// Native termination, GitHub-login pair (see api/github_terminate.go):
	// the 2 pre-auth public GETs terminate locally, registered at exact
	// paths outside every gate. OIDC and SAML ride their own lanes; non-GET
	// spellings hit the /api/ fallback behind requireAuthGate. The auth-G7
	// seam (api/auth_g7_seam.go) returns the terminated handler unchanged
	// for every route outside the G7 sets.
	for _, route := range d9GitHubRoutes {
		terminated := s.instrumented(viaNative, s.authG7Seam(route, http.HandlerFunc(s.githubTerminatedHandler(route))))
		// Exact paths only: a trailing-slash twin would be a
		// subtree pattern swallowing past the auth bypass, and the
		// carve-out is exactly these two paths. The slash spellings hit
		// the /api/ fallback (dispatch.go): requireAuthGate rejects
		// missing/unresolved credentials locally with 401, and authorized
		// callers get local 503 backend_unavailable
		// (details.reason=unconfigured) with zero outbound core HTTP relay.
		mux.Handle(route, terminated)
	}
	// Native termination, SAML-login triple (see api/saml_terminate.go):
	// the 2 pre-auth public GETs plus the pre-auth public ACS POST
	// terminate locally, registered at exact paths outside every gate. OIDC
	// and GitHub ride their own lanes; non-GET spellings of the
	// metadata/login paths (plus non-POST spellings of the ACS path) hit
	// the /api/ fallback behind requireAuthGate. The auth-G7 seam
	// (api/auth_g7_seam.go) returns the terminated handler unchanged for
	// every route outside the G7 sets.
	for _, route := range d9SAMLRoutes {
		terminated := s.instrumented(viaNative, s.authG7Seam(route, http.HandlerFunc(s.samlTerminatedHandler(route))))
		// Exact paths only: a trailing-slash twin would be a
		// subtree pattern swallowing past the auth bypass, and the
		// carve-out is exactly these three paths. The slash spellings hit
		// the /api/ fallback (dispatch.go): requireAuthGate rejects
		// missing/unresolved credentials locally with 401, and authorized
		// callers get local 503 backend_unavailable
		// (details.reason=unconfigured) with zero outbound core HTTP relay.
		mux.Handle(route, terminated)
	}
	// W7-read admin sign-in-policy GET: family-owned termination
	// (see api/signinpolicy_admin_terminate.go), ahead of the LeafB loop.
	s.registerAdminSignInPolicyRead(mux)
	// Signinpolicy-group native termination (Refs eshu-hq/eshu#9669,
	// satellite eshu-hq/eshu-api#72): the two public login-picker reads
	// terminate locally (see api/signinpolicy_terminate.go), registered
	// explicitly OUTSIDE any gate, ahead of the /api/ fallback and ahead of
	// the D2 wave-public loop. Exact paths only: the trailing-slash twins
	// and deeper subtrees hit the /api/ fallback (dispatch.go) behind
	// requireAuthGate (401 for missing/unresolved credentials, local 503
	// backend_unavailable with details.reason=unconfigured for authorized
	// callers, with zero outbound core HTTP relay), and non-GET spellings
	// hit that same fallback. The public registration is exactly these two;
	// the admin sign-in-policy GET terminates on its family lane (see
	// api/signinpolicy_admin_terminate.go) and the PATCH terminates behind
	// its family writer gate (see api/signin.go).
	mux.Handle("GET /api/v0/auth/sign-in-policy", s.instrumented(viaNative, http.HandlerFunc(s.servePublicSignInPolicyRouted)))
	mux.Handle("GET /api/v0/auth/providers", s.instrumented(viaNative, http.HandlerFunc(s.serveProvidersRouted)))

	s.registerAuthG2Wave(mux)
	s.registerAuthG3Wave(mux)
	s.registerAuthG4Wave(mux)
	s.registerAuthG5aWave(mux)
	s.registerAuthG5bWave(mux)
	s.registerAuthG6Wave(mux)
	s.registerAuthG7Wave(mux)
}
