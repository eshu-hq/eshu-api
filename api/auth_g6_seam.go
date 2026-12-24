// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Auth-G6 seam (eshu-hq/eshu-api#593, G6/G7 ruling sections 1 and 9,
// L1-prep): the fifteen admin identity and provider-config routes split
// into four privilege classes, each served by its own library mux over its
// own pool through this one seam:
//
//   - G6a admin_write (api/auth_g6a_wave.go): invitation revoke, role
//     assignment grant and revoke, IdP group mapping create and delete, and
//     the sign-in-policy PATCH;
//   - G6b provider_write (api/auth_g6b_wave.go): provider-config create,
//     update, revert, and disable;
//   - G6c provider_read (api/auth_g6c_wave.go): the three provider-config
//     reads;
//   - G6d provider_probe (api/auth_g6d_wave.go): provider-config enable and
//     test-connection.
//
// The seam sits at the four registration sites those routes ride: the
// admin-identity loop and the provider-config loop (api/router_auth.go),
// the sign-in-policy PATCH single (api/native_singles.go), and the Leaf B
// wave-gated loop (api/router.go), which also registers the eight non-auth
// Leaf B reads. Each site registers its trailing-slash twin on the same
// seamed handler.
//
//   - A route in no G6 set (every route until the L1 leaves fill the sets,
//     and the non-auth Leaf B reads always): the seam returns legacy
//     itself, so the chain is unchanged.
//   - Flag OFF: legacy, byte for byte.
//   - Flag ON with the class's library mux: the write lane
//     (serveAuthLibraryWrite, api/auth_g4_budget.go) over that mux for the
//     G6a, G6b and G6d writes (ruling section 7); the G6c reads take the
//     read lane (serveAuthLibraryLocal), whose expired-budget answer is
//     the retryable 503 a read can safely repeat.
//   - Flag ON without it: the G1 local 503, never the relay.
//
// No route is in two waves (TestAuthG6G7NoRouteInTwoWaves).

// WithAuthG6aLibrary attaches h as the flag-ON library handler for the G6a
// admin_write routes and returns the server for chaining. A nil h is the
// unconfigured lane (flag-ON calls answer the G1 local 503). Tests attach
// fakes.
func (s *Server) WithAuthG6aLibrary(h http.Handler) *Server {
	s.authG6aLibrary = h
	return s
}

// WithAuthG6bLibrary attaches h as the flag-ON library handler for the G6b
// provider_write routes and returns the server for chaining. A nil h is
// the unconfigured lane (flag-ON calls answer the G1 local 503). Tests
// attach fakes.
func (s *Server) WithAuthG6bLibrary(h http.Handler) *Server {
	s.authG6bLibrary = h
	return s
}

// WithAuthG6cLibrary attaches h as the flag-ON library handler for the G6c
// provider_read routes and returns the server for chaining. A nil h is the
// unconfigured lane (flag-ON calls answer the G1 local 503). Tests attach
// fakes.
func (s *Server) WithAuthG6cLibrary(h http.Handler) *Server {
	s.authG6cLibrary = h
	return s
}

// WithAuthG6dLibrary attaches h as the flag-ON library handler for the G6d
// provider_probe routes and returns the server for chaining. A nil h is
// the unconfigured lane (flag-ON calls answer the G1 local 503). Tests
// attach fakes.
func (s *Server) WithAuthG6dLibrary(h http.Handler) *Server {
	s.authG6dLibrary = h
	return s
}

// authG6Library names the library field the seam serves for route, or nil
// when route is in no G6 set. The field is read per request, so a library
// attached after the mux is built is still served.
func (s *Server) authG6Library(route string) *http.Handler {
	switch {
	case authG6aRouteSet[route]:
		return &s.authG6aLibrary
	case authG6bRouteSet[route]:
		return &s.authG6bLibrary
	case authG6cRouteSet[route]:
		return &s.authG6cLibrary
	case authG6dRouteSet[route]:
		return &s.authG6dLibrary
	}
	return nil
}

// authG6Seam is the single, behavior-neutral G6 seam. For a route outside
// every G6 class it returns legacy itself; for a G6 route it returns a
// switch that reads the compute flag per request. The pattern set the mux
// registers is the same either way (pinned by TestRouteTableGolden).
func (s *Server) authG6Seam(route string, legacy http.Handler) http.Handler {
	library := s.authG6Library(route)
	if library == nil {
		return legacy
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveAuthG6Routed(w, r, library)
	})
}

// serveAuthG6Routed serves the G6 routes from the class's library through
// the write lane, except the G6c provider-config reads, which take the
// read lane (serveAuthLibraryLocal).
func (s *Server) serveAuthG6Routed(w http.ResponseWriter, r *http.Request, library *http.Handler) {
	if library == &s.authG6cLibrary {
		s.serveAuthLibraryLocal(w, r, *library)
		return
	}
	s.serveAuthLibraryWrite(w, r, *library)
}
