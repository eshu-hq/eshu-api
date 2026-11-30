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
	// Native dispatch, AdminIdentityMutations (tier C-b): the five
	// tenant-scoped admin identity mutation routes have their explicit
	// per-family routes with the AllScopes authorizer, ahead of the
	// generic proxy. Each trailing-slash spelling stays on the native
	// route for the same never-split reason; the family's reads and
	// every other family still cross the byte-relay below.
	// The auth-G6 seam (api/auth_g6_seam.go) returns the native chain
	// unchanged for every route outside the G6 sets.
	for _, route := range adminIdentityRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.authG6Seam(route, RequireAuth(s.apiKey, http.HandlerFunc(s.adminIdentityWriteThrough)))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.authG6Seam(route, RequireAuth(s.apiKey, http.HandlerFunc(s.adminIdentityWriteThrough)))))
	}
	// Native dispatch, Setup (D10 GET plus W7-writers trio): the four
	// pre-auth first-run wizard routes are the strict
	// arbiter-approved carve-out (C-c1 APPROVED on eshu-hq/eshu#9669,
	// graduated to D8-grade public-route handling on the D10 wave):
	// registered explicitly OUTSIDE RequireAuth, ahead of the generic
	// proxy. The setup-state GET terminates dest-side via the
	// SetupNeeded port (see setup_terminate.go); the three credential
	// POSTs terminate natively as writers on the same native-public
	// handler (see setup.go). Each trailing-slash spelling stays on
	// its route's handler for the same never-split reason. No other
	// /api/* route leaves RequireAuth in this lane: the carve-out is
	// exactly these four.
	mux.Handle(setupStateRoute, s.instrumented(viaNative, http.HandlerFunc(s.serveSetupStateRouted)))
	mux.Handle(setupStateRoute+"/", s.instrumented(viaNative, http.HandlerFunc(s.serveSetupStateRouted)))
	// The auth-G5 seam (api/auth_g5_seam.go) returns the setup handler
	// unchanged for every route outside the G5 sets.
	for _, route := range setupMutationRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.authG5Seam(route, http.HandlerFunc(s.setupWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.authG5Seam(route, http.HandlerFunc(s.setupWriteThrough))))
	}
	// Native dispatch, AdminProviderConfigMutations (tier C-b): the six
	// admin provider-config mutation routes have their explicit
	// per-family routes with the AllScopes authorizer, ahead of the
	// generic proxy. Each trailing-slash spelling stays on the native
	// route for the same never-split reason; the family's reads and
	// every other family still cross the byte-relay below. The create
	// and update POSTs share path keys with the family list/detail
	// GETs, but Go matches method and path together, so the POSTs ride
	// the native route while those GETs stay relayed. The auth-G6 seam
	// (api/auth_g6_seam.go) returns the native chain unchanged for every
	// route outside the G6 sets.
	for _, route := range providerConfigRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.authG6Seam(route, RequireAuth(s.apiKey, http.HandlerFunc(s.providerConfigWriteThrough)))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.authG6Seam(route, RequireAuth(s.apiKey, http.HandlerFunc(s.providerConfigWriteThrough)))))
	}
	// Native dispatch, SessionResolver tier-C clones (D8): the 18
	// authed session/token-lifecycle routes cross the D8
	// credential-class gate — a valid shared key rides the native
	// write-through with the family authorizer; a foreign credential
	// class (scoped token, OIDC bearer, session cookie) relays
	// explicitly on the relay lane so core judges it;
	// credential-less callers keep the standing 401. Each
	// trailing-slash spelling stays on the native route for the same
	// never-split reason. See api/d8.go and
	// contracts/d8-session-resolver.md: tier-C dispatch only, not
	// termination. The auth-G2 seam (api/auth_g2_wave.go) returns the
	// d8 chain unchanged for every route but the three G2 reads, which
	// switch on the compute flag per request; the auth-G4 seam
	// (api/auth_g4_wave.go) wraps it the same way for the seven session
	// and token lifecycle routes, and the auth-G5 seam
	// (api/auth_g5_seam.go) wraps both for the G5 credential routes. The
	// registered patterns are identical either way.
	for _, route := range d8GatedRoutes {
		gated := s.instrumented(viaNative, s.authG5Seam(route, s.authG4Seam(route, s.authG2Seam(route, s.d8Gate(http.HandlerFunc(s.d8WriteThrough))))))
		mux.Handle(route, gated)
		// The two d8SlashSkip entries skip the slash double: their
		// slash subtree would panic against the
		// invitations/{invite_id}/revoke wildcard sibling. Those
		// spellings stay on the generic relay.
		if !d8SlashSkip[route] {
			mux.Handle(route+"/", gated)
		}
	}
	// Native dispatch, SessionResolver public carve-out (D8, C-c1
	// grade): the 4 pre-auth public routes register exactly those
	// paths outside every gate, ahead of the generic proxy, on the
	// public write-through handler. No other D8 route leaves the gate
	// in this lane: the carve-out is exactly these four exact paths.
	// Credential bodies cross as opaque bytes; the dest shared key is
	// never injected here. The auth-G5 seam (api/auth_g5_seam.go)
	// returns the public handler unchanged for every route outside the
	// G5 sets.
	for _, route := range d8PublicRoutes {
		public := s.instrumented(viaNative, s.authG5Seam(route, http.HandlerFunc(s.d8PublicWriteThrough)))
		// Exact paths only: a trailing-slash twin would be a
		// subtree pattern swallowing /login/* past the auth
		// bypass, and the carve-out is exactly these four paths.
		// The slash spellings stay on the generic relay (keyless
		// callers keep the standing 401 there; keyed callers get
		// core's answer for the spelled path).
		mux.Handle(route, public)
	}
	// Native termination, OIDC-login pair (see
	// api/oidc_terminate.go): the 2 pre-auth public GETs terminate
	// dest-side, registered exactly those paths outside every gate.
	// GitHub/SAML ride their own lanes; non-GET spellings keep the
	// standing 401; credentials cross as opaque bytes.
	// The auth-G7 seam (api/auth_g7_seam.go) returns the terminated
	// handler unchanged for every route outside the G7 sets.
	for _, route := range d9Routes {
		terminated := s.instrumented(viaNative, s.authG7Seam(route, http.HandlerFunc(s.oidcTerminatedHandler(route))))
		// Exact paths only: a trailing-slash twin would be a
		// subtree pattern swallowing past the auth bypass, and the
		// carve-out is exactly these two paths. The slash
		// spellings stay on the generic relay (keyless callers keep
		// the standing 401 there; keyed callers get core's answer
		// for the spelled path).
		mux.Handle(route, terminated)
	}
	// Native termination, GitHub-login pair (see
	// api/github_terminate.go): the 2 pre-auth public GETs terminate
	// dest-side, registered exactly those paths outside every gate.
	// OIDC stays on its own landed termination lane and SAML rides
	// its own landed lane; non-GET spellings keep the standing 401;
	// credentials cross as opaque bytes.
	// The auth-G7 seam (api/auth_g7_seam.go) returns the terminated
	// handler unchanged for every route outside the G7 sets.
	for _, route := range d9GitHubRoutes {
		terminated := s.instrumented(viaNative, s.authG7Seam(route, http.HandlerFunc(s.githubTerminatedHandler(route))))
		// Exact paths only: a trailing-slash twin would be a
		// subtree pattern swallowing past the auth bypass, and the
		// carve-out is exactly these two paths. The slash
		// spellings stay on the generic relay (keyless callers keep
		// the standing 401 there; keyed callers get core's answer
		// for the spelled path).
		mux.Handle(route, terminated)
	}
	// Native termination, SAML-login triple (see
	// api/saml_terminate.go): the 2 pre-auth public GETs plus the
	// pre-auth public ACS POST terminate dest-side, registered
	// exactly those paths outside every gate. OIDC and GitHub stay
	// on their own landed termination lanes; non-GET spellings of
	// the metadata/login paths (plus non-POST spellings of the ACS
	// path) keep the standing 401; credentials cross as opaque bytes.
	// The auth-G7 seam (api/auth_g7_seam.go) returns the terminated
	// handler unchanged for every route outside the G7 sets.
	for _, route := range d9SAMLRoutes {
		terminated := s.instrumented(viaNative, s.authG7Seam(route, http.HandlerFunc(s.samlTerminatedHandler(route))))
		// Exact paths only: a trailing-slash twin would be a
		// subtree pattern swallowing past the auth bypass, and the
		// carve-out is exactly these three paths. The slash
		// spellings stay on the generic relay (keyless callers keep
		// the standing 401 there; keyed callers get core's answer
		// for the spelled path).
		mux.Handle(route, terminated)
	}
	// W7-read admin sign-in-policy GET: family-owned termination
	// (see api/signinpolicy_admin_terminate.go), ahead of the LeafB loop.
	s.registerAdminSignInPolicyRead(mux)
	// Signinpolicy-group native termination (Refs eshu-hq/eshu#9669,
	// satellite eshu-hq/eshu-api#72): the two public login-picker
	// reads terminate dest-side via the SignInPolicyReadAdmission v0
	// port (see api/signinpolicy_terminate.go), registered explicitly
	// OUTSIDE any gate, ahead of the generic proxy and ahead of the D2
	// wave-public loop below. Exact paths only: the trailing-slash
	// twins and deeper subtrees stay on the generic relay behind
	// RequireAuth (keyless callers keep the standing 401 there; keyed
	// callers get core's answer for the spelled path), and non-GET
	// spellings keep the standing 401. The public registration is
	// exactly these two; the admin sign-in-policy GET terminates on
	// its family lane (see api/signinpolicy_admin_terminate.go) and
	// the PATCH terminates behind its family writer gate (see
	// api/signin.go).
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
