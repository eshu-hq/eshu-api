// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"
)

// Auth-G2 L1 (eshu-hq/eshu-api#514, epic eshu-hq/eshu-api#69): the
// three session/self reads — #183 GET /api/v0/auth/browser-session,
// #194 GET /api/v0/auth/sessions, #190 GET /api/v0/auth/profile — and
// their trailing-slash twins switch on the SINGLE G1-G7 compute flag
// (AuthComputeEnvVar) through one seam in the d8 loop
// (api/router_auth.go, authG2Seam).
//
//   - Flag OFF (default): the seam hands back the d8 lane unchanged, so
//     every spelling answers byte for byte as before (d8Gate, the N3
//     front when enabled, the core write-through).
//   - Flag ON with a library mux: the request bypasses d8Gate and the N3
//     front entirely and the pinned coreserve NewCoreServeMux built at
//     boot (cmd/eshu-api/auth_g2_boot.go) judges every credential class
//     and answers. Nothing relays to core. The library writes straight
//     to the client: no capture, no re-encoding, no header rewrite (N1).
//   - Flag ON without a library mux (a G2 DSN unset): the G1 local 503,
//     the same bytes the providers lane answers with no store. A
//     nil-database library is never served: it would 401 valid cookies.
//
// Only these patterns reach the library. The mux the boot builds holds
// the whole core surface, but no other route in this server hands it a
// request (TestAuthG2FlagOnMountsNoOtherRoute).

// authG2Routes are the wave's patterns, in d8 registration order. Each is
// also a d8GatedRoutes entry: the d8 loop registers it and its
// trailing-slash twin, and the seam switches both.
var authG2Routes = []string{
	d8BrowserSessionRead,
	d8SessionList,
	d8Profile,
}

// authG2RouteSet is authG2Routes as a lookup set for the seam.
var authG2RouteSet = func() map[string]bool {
	set := make(map[string]bool, len(authG2Routes))
	for _, route := range authG2Routes {
		set[route] = true
	}
	return set
}()

// registerAuthG2Wave registers nothing: the three G2 patterns are d8
// gated routes, so the d8 loop already registers them and their twins,
// and a second registration would panic. The wave rides the d8 loop
// through authG2Seam instead. Not the satellite G2 reads lane
// (api/g2_wave.go).
func (s *Server) registerAuthG2Wave(*http.ServeMux) {}

// authG2RouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g2.golden.
func authG2RouteTable() any { return authG2Routes }

// WithAuthG2Library attaches h as the flag-ON library handler for the G2
// routes and returns the server for chaining. The binary passes the one
// coreserve NewCoreServeMux it built over the session and audit pools; a
// nil h is the unconfigured lane (flag-ON calls answer the G1 local
// 503). Tests attach fakes.
func (s *Server) WithAuthG2Library(h http.Handler) *Server {
	s.authG2Library = h
	return s
}

// authG2Seam is the single, behavior-neutral seam in the d8 loop. For a
// route outside the wave it returns legacy itself, so the handler chain
// is unchanged; for a G2 route it returns a switch that reads the
// compute flag per request: off serves legacy, on serves the library
// lane. The pattern set the mux registers is the same either way
// (pinned by TestRouteTableGolden and the wave golden).
func (s *Server) authG2Seam(route string, legacy http.Handler) http.Handler {
	if !authG2RouteSet[route] {
		return legacy
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveAuthG2Routed(w, r, legacy)
	})
}

// serveAuthG2Routed is the flag switch for the G2 routes: flag OFF hands
// the request to the untouched d8 lane; flag ON serves the library lane.
// The two branches stay textually separate so the census can certify the
// ON lane core-free.
func (s *Server) serveAuthG2Routed(w http.ResponseWriter, r *http.Request, legacy http.Handler) {
	if s.authCompute {
		s.serveAuthG2Local(w, r)
		return
	}
	legacy.ServeHTTP(w, r)
}

// serveAuthG2Local serves one G2 request from the library mux with zero
// core contact. The nil-core and nil-library legs answer the G1 local 503
// bytes (serveProvidersLocal) and never run a handler. Otherwise the
// library writes directly to the client; the lane only observes the
// status to file the dispatch outcome the way the core lane does: a
// library 503 files local_503 (local_retryable_503 when it carries
// Retry-After), every other answer files local_ok.
func (s *Server) serveAuthG2Local(w http.ResponseWriter, r *http.Request) {
	entryStart := time.Now()
	if s.core == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	library := s.authG2Library
	if library == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute store is not configured")
		return
	}
	observed := &authG2StatusWriter{ResponseWriter: w}
	library.ServeHTTP(observed, r)
	s.fileAuthG2Outcome(r, observed, time.Since(entryStart))
}

// fileAuthG2Outcome files the library answer the way the delta-union
// lane does (fileDeltaUnionOutcome): a 503 that carried Retry-After is
// local_retryable_503 with retry_after=true on the request log line, any
// other 503 local_503, every other answer local_ok. No core answered, so
// the core latency stays zero.
func (s *Server) fileAuthG2Outcome(r *http.Request, sw *authG2StatusWriter, elapsed time.Duration) {
	outcome, retryAfter := outcomeLocalOK, false
	if sw.status == http.StatusServiceUnavailable {
		outcome = outcomeLocal503
		if sw.retryAfter {
			outcome, retryAfter = outcomeLocalRetryable, true
		}
	}
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.localLatency = elapsed
		rec.retryAfter = retryAfter
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), viaNative, outcome, 0)
	}
}

// authG2StatusWriter passes every call straight through to the client
// writer and remembers the first status and whether Retry-After was set
// when it was written. It buffers nothing and changes nothing: the
// library's headers and bytes reach the client as written.
type authG2StatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

func (w *authG2StatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *authG2StatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *authG2StatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
