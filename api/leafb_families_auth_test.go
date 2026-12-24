// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// D2 Leaf B per-family authorizer proof (Refs eshu-hq/eshu#9669, part
// of #6707). Scope-honesty label: the dest authorizer covers the
// shared-key (AllScopes) identity only — the single class dest can
// construct today. Scoped tokens, OIDC bearers, and browser sessions
// relay explicitly (core judges; TestLeafBWaveUnresolvableIdentitiesFailClosed401 pins
// that), and the deny branch below is unreachable on live routes until
// the D8 session resolver lands. Core re-judges every forwarded call
// as backstop (tenant scope, permission catalog, governance mode),
// which is where the live 403s come from.

// TestLeafBAuthorizerSharedKeyAllowDeny pins the family gate: the
// shared-key identity allows, anything else denies. One shared
// authorizer covers the remaining 11 gated wave routes until D8
// resolves per-class handling (the admin sign-in-policy GET
// terminated in its own family lane under its family authorizer).
func TestLeafBAuthorizerSharedKeyAllowDeny(t *testing.T) {
	t.Parallel()

	if !authorizeLeafBSharedKey(true) {
		t.Errorf("authorizeLeafBSharedKey(true) = deny, want allow (shared key is AllScopes)")
	}
	if authorizeLeafBSharedKey(false) {
		t.Errorf("authorizeLeafBSharedKey(false) = allow, want deny (family 403)")
	}
}

// TestLeafBAuthorizerCountersPinned pins the authorizer telemetry for
// the wave: a terminated shared-key call files one allow judgment on
// its family, and the unreachable deny branch stays observable.
func TestLeafBAuthorizerCountersPinned(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"data":[]}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v0/capabilities"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	snap := tel.snapshot()
	if got := snap.authorizer["capabilities"][decisionAllow]; got != 1 {
		t.Errorf("authorizer[capabilities][allow] = %d, want 1", got)
	}
	if got := snap.authorizer["capabilities"][decisionDeny]; got != 0 {
		t.Errorf("authorizer[capabilities][deny] = %d, want 0 on the allow path", got)
	}
}

// TestLeafBDenyBranchShapePinned pins the deny shape for the day dest
// gains a scoped/session resolver: a non-AllScopes identity is denied
// with the documented family 403 in both negotiated shapes and the
// core is never reached. The branch is unreachable on the live routes
// today (the wave gate passes true; the live 403s are core's), so this
// pins the contract, not a live path.
func TestLeafBDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v0/capabilities"},
		{http.MethodPost, "/api/v0/answer-quality/score"},
		{http.MethodPost, "/api/v0/investigation/packet/render"},
		{http.MethodPost, "/api/v0/report/bundle/capture"},
		{http.MethodPost, "/api/v0/report/bundle/validate"},
		{http.MethodPost, "/api/v0/service/report/compose"},
		{http.MethodPost, "/api/v0/ask"},
		{http.MethodGet, "/api/v0/services/checkout/intelligence-report"},
		{http.MethodGet, "/api/v0/auth/admin/provider-configs"},
		{http.MethodGet, "/api/v0/auth/admin/provider-configs/prov_1"},
		{http.MethodGet, "/api/v0/auth/admin/provider-configs/prov_1/revisions"},
	}
	if len(cases) != 11 {
		t.Fatalf("deny-shape cases = %d, want the 11 gated wave routes (admin sign-in-policy GET denies on its family lane)", len(cases))
	}
	for _, tc := range cases {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			req := authedRequest(tc.method, tc.path)
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			srv.serveLeafBTerminatedAs(rec, req, false)

			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s Accept %q: status = %d, want 403", tc.method, tc.path, accept, rec.Code)
			}
			body, _ := io.ReadAll(rec.Result().Body)
			if !strings.Contains(string(body), leafbFamilyDenyMessage) {
				t.Errorf("%s %s Accept %q: body = %q, want the family-403 message", tc.method, tc.path, accept, body)
			}
		}
	}
}

// TestLeafBGated_UnauthenticatedIs401 pins that every wave-gated
// route keeps the dest 401 shape: envelope callers get the envelope
// error, everyone else the plain error_code body, both with the bare
// Bearer challenge — and the core is never contacted.
func TestLeafBGated_UnauthenticatedIs401(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"ok":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, entry := range leafbWave {
		if entry.Serve != leafbServeGated {
			continue
		}
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			key := entry.Method + " " + entry.Path
			req := httptest.NewRequest(entry.Method, leafbConcretePaths[key], nil)
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if authG6cRouteSet[key] {
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s %s Accept %q: status = %d, want 503 (unconfigured auth G6c lane)", entry.Method, entry.Path, accept, rec.Code)
				}
				continue
			}
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s Accept %q: status = %d, want 401", entry.Method, entry.Path, accept, rec.Code)
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
				t.Errorf("%s %s Accept %q: WWW-Authenticate = %q, want bare Bearer", entry.Method, entry.Path, accept, got)
			}
		}
	}
}

// TestLeafBGated_JunkCookieIs401WithoutCoreContact pins the
// auth-gate-overreach fix (eshu-api#51): a Cookie header with no
// session-cookie-shaped credential (a junk tracking cookie) is a
// credential-less caller — it keeps the standing dest 401 with zero
// core contact. Only a session-named cookie relays explicitly for
// core judgment; the companion relay cases live in
// TestLeafBWaveUnresolvableIdentitiesFailClosed401.
func TestLeafBGated_JunkCookieIs401WithoutCoreContact(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"ok":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, cookie := range []string{
		"tracking_id=abc123",
		"eshu_session=",
		"session=Bearer " + skeletonTestKey,
		"__Host-eshu_csrf=csrf_456",
		"eshu_csrf=csrf_456",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
		req.Header.Set("Cookie", cookie)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("Cookie %q: status = %d, want 401 (no session credential, no relay)", cookie, rec.Code)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
			t.Errorf("Cookie %q: WWW-Authenticate = %q, want bare Bearer", cookie, got)
		}
	}
}

// TestLeafBGated_UnconfiguredOriginFailsClosed pins the fail-closed
// origin on the terminated path: without a valid core origin every
// wave-gated call answers the permanent local 503 (no Retry-After) in
// both wire shapes.
func TestLeafBGated_UnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	for _, origin := range []string{"", "://missing-scheme-host"} {
		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			req := authedRequest(http.MethodGet, "/api/v0/capabilities")
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("origin %q Accept %q: status = %d, want 503", origin, accept, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Errorf("origin %q Accept %q: Retry-After is set on the permanent 503", origin, accept)
			}
			body, _ := io.ReadAll(rec.Result().Body)
			if !strings.Contains(string(body), "backend_unavailable") {
				t.Errorf("origin %q Accept %q: body = %s, want backend_unavailable", origin, accept, body)
			}
		}
	}
}

// TestLeafBGated_TrailingSlashStaysNative pins the never-split rule:
// the trailing-slash spelling of each wave-gated route rides the wave
// gate (shared-key terminates on the native lane), not the generic
// relay.
func TestLeafBGated_TrailingSlashStaysNative(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"data":[]}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	targets := []struct {
		method, path string
		wantStatus   int
		wantOutcome  string
	}{
		{http.MethodGet, "/api/v0/capabilities/", http.StatusServiceUnavailable, outcomeLocal503},
		{http.MethodPost, "/api/v0/ask/", http.StatusServiceUnavailable, outcomeLocal503},
		{http.MethodGet, "/api/v0/services/checkout/intelligence-report/", http.StatusNotFound, outcomeLocalOK},
		{http.MethodGet, "/api/v0/auth/admin/provider-configs/prov_1/", http.StatusServiceUnavailable, outcomeLocal503},
	}
	for _, tc := range targets {
		req := authedRequest(tc.method, tc.path)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.wantStatus {
			t.Fatalf("%s status = %d, want %d", tc.path, rec.Code, tc.wantStatus)
		}
	}
	snap := tel.snapshot()
	for _, check := range []struct{ family, outcome string }{
		{"capabilities", outcomeLocal503},
		{"ask", outcomeLocal503},
		{"service_intel", outcomeLocalOK},
		{"provider_config", outcomeLocal503},
	} {
		if got := snap.dispatches[check.family][viaNative][check.outcome]; got < 1 {
			t.Errorf("family %q native %s = %d, want >= 1 (slash spelling on the native lane)", check.family, check.outcome, got)
		}
	}
}

// TestLeafBGated_V1AliasTerminates pins that the v1 alias rewrite lands
// wave-gated routes on the same native handler: the core sees the
// rewritten v0 path and the response carries no deprecation headers.
func TestLeafBGated_V1AliasTerminates(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"data":[]}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := authedRequest(http.MethodGet, "/api/v1/capabilities")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	if got := rec.Header().Get("Deprecation"); got != "" {
		t.Errorf("Deprecation = %q, want empty on v1", got)
	}
}
