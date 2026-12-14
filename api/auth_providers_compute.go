// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// G1 auth compute leaf (Refs eshu-hq/eshu-api#191, epic
// eshu-hq/eshu-api#69): flag-gated local computation of the public
// providers discovery read (GET /api/v0/auth/providers).
//
// The SINGLE G1-G7 compute flag (AuthComputeEnvVar) rides dark:
// default OFF means byte-for-byte the current core-fetch behavior
// (serveProviders, untouched). Flag ON serves the pinned coreserve
// AuthProviderListHandler from the PG-backed store wired by
// WithAuthProviderStore; ON with the store absent or unreachable
// fails closed with the permanent local 503 and NEVER falls back to
// the core fetch.
//
// Library rule (N1 #446 no-fork): the leaf mounts the pinned
// coreserve handler and never hand-copies core derivation logic.
// The dest PG store behind it lives in internal/authread and
// implements the store port (coreserve.AuthProviderStore) plus the
// consumer-side SSO gate port (ssoGateReader) over the single
// require_sso column. The library policy port stays nil AND
// unreachable for gated tenants: the lane consults the gate before
// mounting the handler, so require_sso=true closes to the local 503
// instead of ever serving the library nil-policy default true.
// (coreserve v0.1.0 did not export the policy value type, so the G1
// leaf could not implement SignInPolicyReadStore; the gate answers
// the boolean the lane actually enforces. coreserve v0.2.0 exports
// SignInPolicy and SignInPolicyReadStore (types.go:29, :67), but the
// gate stays consumer-owned until a G-wave revisits it.)

// AuthComputeEnvVar is the single G1-G7 compute flag. Read once at
// boot by cmd/eshu-api; unset or any other value keeps every leaf on
// its legacy core-fetch path. "1" or "true" (case-insensitive)
// switches the wired leaves to local library-backed computation.
const AuthComputeEnvVar = "ESHU_API_AUTH_COMPUTE"

// AuthComputeEnabled reports whether the G1-G7 compute flag is
// switched on for this process. Default off: today's behavior.
func AuthComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(AuthComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithAuthCompute switches the G1-G7 compute flag on this server and
// returns the server for chaining. The binary wires it from
// AuthComputeEnabled at boot; tests toggle it directly. Default
// (zero value) is off: the legacy core-fetch path, byte for byte.
func (s *Server) WithAuthCompute(on bool) *Server {
	s.authCompute = on
	return s
}

// WithAuthProviderStore attaches store as this server's PG-backed
// provider source behind the flag-gated providers lane and returns
// the server for chaining. A nil store is the unconfigured lane:
// flag-ON calls answer the local 503 and never forward. The binary
// wires this from the ESHU_API_AUTH_READ_DSN environment; tests
// attach fakes.
func (s *Server) WithAuthProviderStore(store coreserve.AuthProviderStore) *Server {
	s.authProviders = store
	return s
}

// serveProvidersRouted is the flag switch for GET
// /api/v0/auth/providers: flag OFF serves the legacy core-fetch
// handler untouched (byte-for-byte current behavior); flag ON serves
// the local library-backed lane. The two closures stay textually
// separate so the route census can certify the ON lane core-free
// while the OFF lane keeps its documented fetch.
func (s *Server) serveProvidersRouted(w http.ResponseWriter, r *http.Request) {
	if s.authCompute {
		s.serveProvidersLocal(w, r)
		return
	}
	s.serveProviders(w, r)
}

// ssoGateReader is the consumer-side SSO gate port the flag-ON
// providers lane consults before mounting the library handler. The
// production authread store implements it over the single
// require_sso column; the type assertion below keeps the lane
// honest: a wired store that cannot answer the gate fails closed
// instead of serving ungated.
type ssoGateReader interface {
	GetRequireSSO(ctx context.Context, tenantID string) (bool, error)
}

// serveProvidersLocal terminates one providers GET from the local
// PG-backed store through the pinned coreserve handler with zero
// core contact.
//
// The lane first consults the per-tenant SSO gate on the resolved
// tenant (an empty tenant_id resolves to the default tenant, core
// parity at #12774 — see auth_providers_default_tenant.go — and a
// missing policy row reads as require_sso=false, the core no-row
// default): require_sso=true closes to the permanent local 503
// backend_unavailable with never a Retry-After and never a
// local_login_offered=true body. A gate query error closes the same
// way — fail-closed, explicitly stricter than the core fail-open
// default, which keeps local login offered when the policy read
// fails — and a store without the gate method closes too, so no
// wiring can serve ungated. Only then does the lane mount the
// pinned AuthProviderListHandler (Policy stays nil) and capture its
// answer. A 200 relays byte-for-byte, preserving the library
// Cache-Control posture (public, max-age=60). Any non-200 closes to
// the permanent local 503 backend_unavailable with never a
// Retry-After: a store failure must never surface as the library 500
// and a client cancel as the 499. A nil store answers the same 503
// without touching the library or the core: the unconfigured lane
// fails closed, never falls back. Dest synthesizes no Location and
// no Set-Cookie here; whatever the capture holds on the 200 path is
// the library's own headers. The lane files local_ok on a 200 and
// local_503 otherwise — never a core outcome, since no core
// answered.

// dispatchLocalOutcome files one native-compute dispatch step. It
// mirrors dispatchOutcome (same row, same log line) but files the
// elapsed time inside the lane as the local latency and always
// leaves the core latency zero: no core answered this lane.
func (s *Server) dispatchLocalOutcome(r *http.Request, outcome string, elapsed time.Duration) {
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.localLatency = elapsed
		rec.retryAfter = false
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), viaNative, outcome, 0)
	}
}

func (s *Server) serveProvidersLocal(w http.ResponseWriter, r *http.Request) {
	entryStart := time.Now()
	store := s.authProviders
	if store == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute store is not configured")
		return
	}
	// coreserve v0.9.22 (core #12774) lists the default tenant when the
	// request names none, so the gate judges the resolved tenant on
	// every request and the library is handed the same default: the
	// tenant gated is always the tenant listed.
	defaultTenant := resolveAuthDefaultTenantID(s.authDefaultTenantID)
	tenant := strings.TrimSpace(r.URL.Query().Get("tenant_id"))
	if tenant == "" {
		tenant = defaultTenant
	}
	gate, ok := store.(ssoGateReader)
	if !ok {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute store cannot answer the sign-in gate")
		return
	}
	requireSSO, err := gate.GetRequireSSO(r.Context(), tenant)
	if err != nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute backend is unavailable")
		return
	}
	if requireSSO {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute backend is unavailable")
		return
	}
	handler := &coreserve.AuthProviderListHandler{Store: store, DefaultTenantID: defaultTenant}
	mux := http.NewServeMux()
	handler.Mount(mux)
	captured := &captureResponseWriter{header: http.Header{}}
	if s.callLocalWithPanicRecovery(w, r, nil, func() { mux.ServeHTTP(captured, r) }) {
		s.dispatchLocalOutcome(r, outcomeLocalError, time.Since(entryStart))
		return
	}
	if captured.status != http.StatusOK && captured.status != http.StatusBadRequest {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute backend is unavailable")
		return
	}
	s.dispatchLocalOutcome(r, outcomeLocalOK, time.Since(entryStart))
	for key, values := range captured.header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(captured.status)
	_, _ = w.Write(captured.body)
}

// captureResponseWriter records one handler answer for the
// fail-local relay: headers, status, and body. The pinned handler
// only writes plain Header/Write/WriteHeader calls, so no
// Hijacker/Flusher/Pusher surface is needed.
type captureResponseWriter struct {
	header http.Header
	body   []byte
	status int
}

func (c *captureResponseWriter) Header() http.Header { return c.header }

func (c *captureResponseWriter) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}

func (c *captureResponseWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	c.body = append(c.body, b...)
	return len(b), nil
}
