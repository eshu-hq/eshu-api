// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Auth-G3 L1 (eshu-hq/eshu-api#557, epic eshu-hq/eshu-api#69): the nine
// admin reads switch on the SINGLE G1-G7 compute flag (AuthComputeEnvVar)
// through one seam, authG3Seam, at their two registration sites:
//
//   - the d3 loop (api/router.go) for the eight d3Wave rows: #172
//     api-tokens, #175 idp-group-mappings, #176 idp-providers, #180
//     role-assignments, #181 roles, #187 local/invitations, #173
//     audit/events, #174 audit/summary;
//   - the admin sign-in-policy family registrar
//     (api/signinpolicy_admin_terminate.go) for #182 sign-in-policy.
//
// Each pattern's trailing-slash twin rides the same seam.
//
//   - Flag OFF (default): the seam hands back the legacy chain unchanged
//     (d3ReadGate or adminSignInPolicyReadGate, then the core forward), so
//     every spelling answers byte for byte as before.
//   - Flag ON with the G3 library mux: the request bypasses the legacy
//     gate and the admin_read NewCoreServeMux built at boot
//     (cmd/eshu-api/auth_g3_boot.go) judges every credential class and
//     answers through the shared auth library lane
//     (api/auth_library_lane.go): no relay, no capture, no re-encoding, no
//     header rewrite (N1), under the G2 request budget.
//   - Flag ON without the G3 mux (the admin_read DSN, a G2 DSN, or an
//     enforcement source absent): the G1 local 503, never the relay.
//
// The three provider-config reads (#177 #178 #179) select sealed_secret:
// by the sealed-column ruling they moved to G6c and never reach G3 (flag off
// they relay; flag on they take the G6c lane or the G1 local 503). Only
// these nine patterns reach the G3 library
// (TestAuthG3FlagOnMountsNoOtherRoute).

// authG3Routes are the wave's patterns: the eight d3Wave rows in d3Wave
// order, then the admin sign-in-policy family row.
var authG3Routes = []string{
	"GET /api/v0/auth/admin/api-tokens",
	"GET /api/v0/auth/admin/idp-group-mappings",
	"GET /api/v0/auth/admin/idp-providers",
	"GET /api/v0/auth/admin/role-assignments",
	"GET /api/v0/auth/admin/roles",
	"GET /api/v0/auth/local/invitations",
	"GET /api/v0/auth/admin/audit/events",
	"GET /api/v0/auth/admin/audit/summary",
	"GET /api/v0/auth/admin/sign-in-policy",
}

// AuthG3Routes returns the nine G3 route patterns ("GET <path>"), the single
// source of truth for which requests the G3 seam sends to the library. The
// boot WARN for an unmounted G3 names them from here, so the operator-facing
// list cannot drift from the seam. It returns a copy.
func AuthG3Routes() []string { return append([]string(nil), authG3Routes...) }

// authG3RouteSet is authG3Routes as a lookup set for the seam.
var authG3RouteSet = func() map[string]bool {
	set := make(map[string]bool, len(authG3Routes))
	for _, route := range authG3Routes {
		set[route] = true
	}
	return set
}()

// registerAuthG3Wave registers nothing: the nine G3 patterns and their
// twins are registered by the d3 loop and the admin sign-in-policy
// registrar, and a second registration would panic. The wave rides those
// registrations through authG3Seam instead.
func (s *Server) registerAuthG3Wave(*http.ServeMux) {}

// authG3RouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g3.golden.
func authG3RouteTable() any { return authG3Routes }

// WithAuthG3Library attaches h as the flag-ON library handler for the G3
// routes and returns the server for chaining. The binary passes the
// coreserve NewCoreServeMux it built over the admin_read pool; a nil h is
// the unconfigured lane (flag-ON calls answer the G1 local 503). Tests
// attach fakes.
func (s *Server) WithAuthG3Library(h http.Handler) *Server {
	s.authG3Library = h
	return s
}

// authG3Seam is the single, behavior-neutral seam at the G3 registration
// sites. For a route outside the wave it returns legacy itself, so the
// handler chain is unchanged; for a G3 route it returns a switch that
// reads the compute flag per request: off serves legacy, on serves the
// library lane. The pattern set the mux registers is the same either way
// (pinned by TestRouteTableGolden and the wave golden).
func (s *Server) authG3Seam(route string, legacy http.Handler) http.Handler {
	if !authG3RouteSet[route] {
		return legacy
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveAuthG3Routed(w, r, legacy)
	})
}

// serveAuthG3Routed is the flag switch for the G3 routes: flag OFF hands
// the request to the untouched legacy lane; flag ON serves the G3 library
// through the shared lane. The two branches stay textually separate so the
// census can certify the ON lane core-free.
func (s *Server) serveAuthG3Routed(w http.ResponseWriter, r *http.Request, legacy http.Handler) {
	if s.authCompute {
		s.serveAuthLibraryLocal(w, r, s.authG3Library)
		return
	}
	legacy.ServeHTTP(w, r)
}
