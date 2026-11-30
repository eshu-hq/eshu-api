// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
)

// Auth-G4 L1 (eshu-hq/eshu-api#569, epic eshu-hq/eshu-api#69): the seven
// session and token lifecycle routes switch on the SINGLE G1-G7 compute
// flag (AuthComputeEnvVar) through one seam, authG4Seam, in the d8 loop
// (api/router_auth.go), wrapped around the G2 seam:
//
//   - #348 POST and #168 DELETE /api/v0/auth/browser-session, #317 PATCH
//     /api/v0/auth/browser-session/context (session create, logout, and
//     workspace switch);
//   - #186 GET and #349 POST /api/v0/auth/local/api-tokens, #350 POST
//     .../{token_id}/revoke, #351 POST .../{token_id}/rotate (the
//     personal and service-principal token lifecycle).
//
// Each pattern's trailing-slash twin rides the same seam (none of the
// seven is a d8SlashSkip entry).
//
//   - Flag OFF (default): the seam hands back the d8 chain unchanged
//     (d8Gate, the N3 front when enabled, the core write-through), so
//     every spelling answers byte for byte as before.
//   - Flag ON with the G4 library mux: the request bypasses d8Gate and the
//     session_write NewCoreServeMux built at boot
//     (cmd/eshu-api/auth_g4_boot.go) judges every credential class and
//     answers through the shared auth library lane: no relay, no capture,
//     no re-encoding, no header rewrite (N1). The six writes run under the
//     write budget (api/auth_g4_budget.go), which never replaces a library
//     2xx committed after the deadline; the GET list runs under the G2
//     read budget (api/auth_g2_budget.go).
//   - Flag ON without the G4 mux (the session_write DSN, a G2 DSN, or an
//     enforcement source absent): the G1 local 503, never the relay.
//
// Only these seven patterns reach the G4 library
// (TestAuthG4FlagOnMountsNoOtherRoute), and no pattern is in two waves
// (TestAuthG4NoRouteInTwoWaves).

// authG4Routes are the wave's patterns, in d8 registration order. Each is
// also a d8GatedRoutes entry: the d8 loop registers it and its
// trailing-slash twin, and the seam switches both.
var authG4Routes = []string{
	d8BrowserSessionCreate,
	d8BrowserSessionRevoke,
	d8BrowserSessionContext,
	d8APITokensList,
	d8APITokensCreate,
	d8APITokenRevoke,
	d8APITokenRotate,
}

// AuthG4Routes returns the seven G4 route patterns ("METHOD <path>"), the
// single source of truth for which requests the G4 seam sends to the
// library. The boot WARN for an unmounted G4 names them from here, so the
// operator-facing list cannot drift from the seam. It returns a copy.
func AuthG4Routes() []string { return append([]string(nil), authG4Routes...) }

// authG4RouteSet is authG4Routes as a lookup set for the seam.
var authG4RouteSet = func() map[string]bool {
	set := make(map[string]bool, len(authG4Routes))
	for _, route := range authG4Routes {
		set[route] = true
	}
	return set
}()

// registerAuthG4Wave registers nothing: the seven G4 patterns are d8 gated
// routes, so the d8 loop already registers them and their twins, and a
// second registration would panic. The wave rides the d8 loop through
// authG4Seam instead.
func (s *Server) registerAuthG4Wave(*http.ServeMux) {}

// authG4RouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g4.golden.
func authG4RouteTable() any { return authG4Routes }

// WithAuthG4Library attaches h as the flag-ON library handler for the G4
// routes and returns the server for chaining. The binary passes the
// coreserve NewCoreServeMux it built over the session_write pool; a nil h
// is the unconfigured lane (flag-ON calls answer the G1 local 503). Tests
// attach fakes.
func (s *Server) WithAuthG4Library(h http.Handler) *Server {
	s.authG4Library = h
	return s
}

// authG4Seam is the single, behavior-neutral seam in the d8 loop. For a
// route outside the wave it returns legacy itself, so the handler chain
// is unchanged; for a G4 route it returns a switch that reads the compute
// flag per request: off serves legacy, on serves the library lane (the
// write lane for the six writes, the read lane for the GET list). The
// pattern set the mux registers is the same either way (pinned by
// TestRouteTableGolden and the wave golden).
func (s *Server) authG4Seam(route string, legacy http.Handler) http.Handler {
	if !authG4RouteSet[route] {
		return legacy
	}
	write := !strings.HasPrefix(route, http.MethodGet+" ")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveAuthG4Routed(w, r, legacy, write)
	})
}

// serveAuthG4Routed is the flag switch for the G4 routes: flag OFF hands
// the request to the untouched d8 lane; flag ON serves the G4 library
// through the shared lane. The two branches stay textually separate so the
// census can certify the ON lane core-free.
func (s *Server) serveAuthG4Routed(w http.ResponseWriter, r *http.Request, legacy http.Handler, write bool) {
	if s.authCompute {
		if write {
			s.serveAuthLibraryWrite(w, r, s.authG4Library)
			return
		}
		s.serveAuthLibraryLocal(w, r, s.authG4Library)
		return
	}
	legacy.ServeHTTP(w, r)
}
