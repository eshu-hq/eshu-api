// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Auth-G5 seam (eshu-hq/eshu-api#580, G5 ruling section 10, L1-prep): the
// fifteen self-service credential and first-run routes split into two
// waves by SQL privilege, each served by its own library mux over its own
// pool, and both switch on the SINGLE G1-G7 compute flag
// (AuthComputeEnvVar) through this one seam:
//
//   - G5a (api/auth_g5a_wave.go, the identity_login pool): login, password
//     rotate, break-glass session, TOTP begin and confirm;
//   - G5b (api/auth_g5b_wave.go, the identity_write pool): bootstrap,
//     break-glass enable, invitation create and accept, the three admin
//     user lifecycle routes, and the setup claim, admin, and MFA trio.
//
// The seam sits at the three loops those routes register in
// (api/router_auth.go): the setup trio loop, the d8 gated loop (around
// authG4Seam), and the d8 public loop. Each loop keeps its own
// trailing-slash rule: the setup and gated loops register the slash twin
// on the same seamed handler (d8SlashSkip still skips two twins), the
// public loop registers exact paths only.
//
//   - A route in neither set (every route until the L1 leaves fill the
//     sets): the seam returns legacy itself, so the chain is unchanged.
//   - Flag OFF: legacy, byte for byte.
//   - Flag ON with the wave's library mux: the write lane
//     (serveAuthLibraryWrite, api/auth_g4_budget.go) over that mux.
//   - Flag ON without it: the G1 local 503, never the relay.
//
// No route is in two waves (TestAuthG5NoRouteInTwoWaves).

// authRouteSet turns a wave's route table into the seam's lookup set.
func authRouteSet(routes []string) map[string]bool {
	set := make(map[string]bool, len(routes))
	for _, route := range routes {
		set[route] = true
	}
	return set
}

// WithAuthG5aLibrary attaches h as the flag-ON library handler for the G5a
// routes and returns the server for chaining. A nil h is the unconfigured
// lane (flag-ON calls answer the G1 local 503). Tests attach fakes.
func (s *Server) WithAuthG5aLibrary(h http.Handler) *Server {
	s.authG5aLibrary = h
	return s
}

// WithAuthG5bLibrary attaches h as the flag-ON library handler for the G5b
// routes and returns the server for chaining. A nil h is the unconfigured
// lane (flag-ON calls answer the G1 local 503). Tests attach fakes.
func (s *Server) WithAuthG5bLibrary(h http.Handler) *Server {
	s.authG5bLibrary = h
	return s
}

// authG5Library names the library field the seam serves for route, or nil
// when route is in neither G5 set. The field is read per request, so a
// library attached after the mux is built is still served.
func (s *Server) authG5Library(route string) *http.Handler {
	switch {
	case authG5aRouteSet[route]:
		return &s.authG5aLibrary
	case authG5bRouteSet[route]:
		return &s.authG5bLibrary
	}
	return nil
}

// authG5Seam is the single, behavior-neutral G5 seam. For a route outside
// both waves it returns legacy itself; for a G5 route it returns a switch
// that reads the compute flag per request. The pattern set the mux
// registers is the same either way (pinned by TestRouteTableGolden).
func (s *Server) authG5Seam(route string, legacy http.Handler) http.Handler {
	library := s.authG5Library(route)
	if library == nil {
		return legacy
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveAuthG5Routed(w, r, legacy, library)
	})
}

// serveAuthG5Routed is the flag switch for the G5 routes: flag OFF hands
// the request to the untouched legacy lane; flag ON serves the wave's
// library through the write lane (every G5 route is a POST). The two
// branches stay textually separate so the census can certify the ON lane
// core-free.
func (s *Server) serveAuthG5Routed(w http.ResponseWriter, r *http.Request, legacy http.Handler, library *http.Handler) {
	if s.authCompute {
		s.serveAuthLibraryWrite(w, r, *library)
		return
	}
	legacy.ServeHTTP(w, r)
}
