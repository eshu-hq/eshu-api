// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Auth-G7 seam (eshu-hq/eshu-api#593, G6/G7 ruling sections 1 and 9,
// L1-prep): the seven public login routes split into two privilege
// classes, each served by its own library mux over its own pool, and both
// switch on the SINGLE G1-G7 compute flag (AuthComputeEnvVar) through this
// one seam:
//
//   - G7a saml_login (api/auth_g7a_wave.go): SAML metadata, login, and ACS;
//   - G7b oauth_login (api/auth_g7b_wave.go): the OIDC and GitHub login and
//     callback pairs.
//
// The seam sits at the three registration loops those routes ride
// (api/router_auth.go): the OIDC pair, the GitHub pair, and the SAML
// triple. Each loop registers exact paths only; the slash spellings stay
// on the generic relay.
//
//   - A route in no G7 set (every route until the L1 leaves fill the sets):
//     the seam returns legacy itself, so the chain is unchanged.
//   - Flag OFF: legacy, byte for byte.
//   - Flag ON with the class's library mux: the G7 lane (serveAuthG7Lane)
//     over that mux.
//   - Flag ON without it: the G1 local 503, never the relay.
//
// No route is in two waves (TestAuthG6G7NoRouteInTwoWaves).

// WithAuthG7aLibrary attaches h as the flag-ON library handler for the G7a
// saml_login routes and returns the server for chaining. A nil h is the
// unconfigured lane (flag-ON calls answer the G1 local 503). Tests attach
// fakes.
func (s *Server) WithAuthG7aLibrary(h http.Handler) *Server {
	s.authG7aLibrary = h
	return s
}

// WithAuthG7bLibrary attaches h as the flag-ON library handler for the G7b
// oauth_login routes and returns the server for chaining. A nil h is the
// unconfigured lane (flag-ON calls answer the G1 local 503). Tests attach
// fakes.
func (s *Server) WithAuthG7bLibrary(h http.Handler) *Server {
	s.authG7bLibrary = h
	return s
}

// authG7Library names the library field the seam serves for route, or nil
// when route is in no G7 set. The field is read per request, so a library
// attached after the mux is built is still served.
func (s *Server) authG7Library(route string) *http.Handler {
	switch {
	case authG7aRouteSet[route]:
		return &s.authG7aLibrary
	case authG7bRouteSet[route]:
		return &s.authG7bLibrary
	}
	return nil
}

// authG7Seam is the single, behavior-neutral G7 seam. For a route outside
// both G7 classes it returns legacy itself; for a G7 route it returns a
// switch that reads the compute flag per request. The pattern set the mux
// registers is the same either way (pinned by TestRouteTableGolden).
func (s *Server) authG7Seam(route string, legacy http.Handler) http.Handler {
	library := s.authG7Library(route)
	if library == nil {
		return legacy
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveAuthG7Routed(w, r, legacy, library)
	})
}

// serveAuthG7Routed is the flag switch for the G7 routes: flag OFF hands
// the request to the untouched legacy lane; flag ON serves the class's
// library through the G7 lane. The two branches stay textually separate so
// the census can certify the ON lane core-free.
func (s *Server) serveAuthG7Routed(w http.ResponseWriter, r *http.Request, legacy http.Handler, library *http.Handler) {
	if s.authCompute {
		s.serveAuthG7Lane(w, r, *library)
		return
	}
	legacy.ServeHTTP(w, r)
}

// serveAuthG7Lane is the single place the G7 routes reach their library.
// G7 has its own lane (ruling section 7, api/auth_g7_budget.go, owned by
// G7a since eshu-hq/eshu-api#606): a late 2xx OR a late 3xx passes
// verbatim, because a login redirect carries the session cookies, where
// the G4 write lane would turn a late 3xx into a 503. The one read route,
// SAML metadata (authG7ReadRoute), keeps the G2 read lane and its
// retryable 503.
func (s *Server) serveAuthG7Lane(w http.ResponseWriter, r *http.Request, library http.Handler) {
	if authG7ReadRoute(r) {
		s.serveAuthLibraryLocal(w, r, library)
		return
	}
	s.serveAuthG7Login(w, r, library)
}
