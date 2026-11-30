// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Auth-G5a L1 (eshu-hq/eshu-api#581, G5 ruling sections 1 and 10): the
// five self-service credential routes switch on the SINGLE G1-G7 compute
// flag (AuthComputeEnvVar) through the G5 seam (api/auth_g5_seam.go):
//
//   - #358 POST /api/v0/auth/local/login, #361 POST
//     /api/v0/auth/local/password/rotate, and #354 POST
//     /api/v0/auth/local/break-glass/session: d8 public routes, exact paths
//     only (their slash spellings stay on the generic relay);
//   - #359 POST /api/v0/auth/local/mfa/totp/begin and #360 POST
//     /api/v0/auth/local/mfa/totp/confirm: d8 gated routes, whose
//     trailing-slash twins ride the same seam.
//
// Flag OFF the seam hands back the d8 lane unchanged. Flag ON with the G5a
// library mux (the identity_login NewCoreServeMux built at boot,
// cmd/eshu-api/auth_g5a_boot.go) the request bypasses d8Gate and the
// library judges every credential class and answers through the write lane
// (serveAuthLibraryWrite, api/auth_g4_budget.go, reused unchanged): no
// relay, no capture, no re-encoding, no header rewrite (N1), and a library
// 2xx committed after the budget passes verbatim with its Set-Cookie or
// one-time secret. The lane never reads the request body. Flag ON without
// the G5a mux (the identity_login DSN, a G2 DSN, or an enforcement source
// absent): the G1 local 503, never the relay.
//
// Only these five patterns reach the G5a library
// (TestAuthG5aFlagOnMountsNoOtherRoute), and no pattern is in two waves
// (TestAuthG5NoRouteInTwoWaves).

// registerAuthG5aWave registers nothing: the five G5a patterns are d8
// public or gated routes, so the d8 loops already register them (and the
// gated pair's slash twins), and a second registration would panic. The
// wave rides those loops through authG5Seam instead.
func (s *Server) registerAuthG5aWave(*http.ServeMux) {}

// authG5aRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g5a.golden.
func authG5aRouteTable() any { return authG5aRoutes }

// authG5aRoutes are the G5a patterns ("POST <path>") the G5 seam
// (api/auth_g5_seam.go) sends to the identity_login library mux, in ruling
// order: the three public credential routes, then the two gated TOTP
// enrollment routes.
var authG5aRoutes = []string{
	d8Login,
	d8PasswordRotate,
	d8BreakGlassSession,
	d8TOTPBegin,
	d8TOTPConfirm,
}

// AuthG5aRoutes returns the G5a route patterns, the single source of
// truth for which requests the G5 seam sends to the G5a library. The boot
// WARN for an unmounted G5a names them from here, so the operator-facing
// list cannot drift from the seam. It returns a copy.
func AuthG5aRoutes() []string { return append([]string(nil), authG5aRoutes...) }

// authG5aRouteSet is authG5aRoutes as a lookup set for the seam.
var authG5aRouteSet = authRouteSet(authG5aRoutes)
