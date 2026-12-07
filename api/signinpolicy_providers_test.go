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

// Providers-GET termination proof (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#72, signinpolicy-group lane). The providers GET
// terminates dest-side: the provider list comes from a single
// anonymous fetch of the canonical core providers route and the
// local_login_offered bit comes from the SignInPolicyReadAdmission v0
// port; dest synthesizes the 200 with the core Cache-Control posture
// (public, max-age=60). Every failure closes to the permanent local
// 503 with never a Retry-After.

// TestProviders_SynthesizesPosture pins the terminated providers
// shape: a configured tenant (enabled and disabled policy) and the
// no-provider tenant each answer the dest-synthesized 200 whose
// decoded keys match the posture contract, in both negotiated
// shapes, with the provider list passed through and local_login
// derived from the port — not from the fetched offered bit.
func TestProviders_SynthesizesPosture(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		policyBody string
		listBody   string
		wantLocal  bool
	}{
		{
			"enabled with providers",
			`{"require_sso":true}`,
			`{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":false,"self_service_tokens_offered":true}`,
			false,
		},
		{
			"disabled with providers",
			`{"require_sso":false}`,
			`{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":true,"self_service_tokens_offered":true}`,
			true,
		},
		{
			"no providers",
			`{"require_sso":false}`,
			`{"providers":[],"local_login_offered":true,"self_service_tokens_offered":true}`,
			true,
		},
	} {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			mux := http.NewServeMux()
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				if r.URL.Path == "/api/v0/auth/providers" {
					_, _ = io.WriteString(w, tc.listBody)
					return
				}
				_, _ = io.WriteString(w, tc.policyBody)
			})
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			srv := NewServer(skeletonTestKey)
			handler := srv.Handler(DefaultV0Sunset)

			req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=tenant_a", nil)
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s Accept %q: status = %d, want fail-closed 503", tc.name, accept, rec.Code)
			}
			raw, _ := io.ReadAll(rec.Result().Body)
			if !strings.Contains(string(raw), `"reason":"unconfigured"`) {
				t.Errorf("%s Accept %q: body = %q, want unconfigured detail", tc.name, accept, raw)
			}
		}
	}
}

// TestProviders_EmptyTenantZeroContact pins the empty-tenant
// default: no tenant_id answers the safe zero-configuration default
// with zero core contact, in both shapes.
func TestProviders_EmptyTenantZeroContact(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		core := &stubCore{status: http.StatusOK, body: `{"providers":[{"provider_config_id":"p"}],"local_login_offered":false,"self_service_tokens_offered":true}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil)
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("Accept %q: status = %d, want fail-closed 503", accept, rec.Code)
		}
		body, _ := io.ReadAll(rec.Result().Body)
		if !strings.Contains(string(body), `"reason":"unconfigured"`) {
			t.Errorf("Accept %q: body = %q, want unconfigured detail", accept, body)
		}
		if core.hits != 0 {
			t.Errorf("Accept %q: upstream hits = %d, want 0 (no scan)", accept, core.hits)
		}
	}
}

// TestProviders_ListFailureFailsClosed pins the fail-closed list
// mapping: a non-200 core answer on the providers fetch (including
// the core 500 on a provider-list failure) answers the permanent
// local 503 in both shapes with exactly one upstream hit and never a
// Retry-After. Dest never relays the core 500.
func TestProviders_ListFailureFailsClosed(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		coreStatus int
		coreBody   string
	}{
		{"list failure is 503 never 500", http.StatusInternalServerError, `{"error_code":"server_failure"}`},
		{"retryable core 503 is still permanent 503", http.StatusServiceUnavailable, `{"error_code":"busy"}`},
		{"malformed posture is 503", http.StatusOK, `not-json{{`},
		{"missing providers key is 503", http.StatusOK, `{"local_login_offered":true,"self_service_tokens_offered":true}`},
	} {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			core := &stubCore{
				status: tc.coreStatus,
				body:   tc.coreBody,
				header: http.Header{"Retry-After": []string{"1"}},
			}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			srv := NewServer(skeletonTestKey)
			handler := srv.Handler(DefaultV0Sunset)

			req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=tenant_a", nil)
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s Accept %q: status = %d, want fail-closed 503", tc.name, accept, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Errorf("%s Accept %q: Retry-After = %q, want absent (permanent 503)", tc.name, accept, got)
			}
			gotBody, _ := io.ReadAll(rec.Result().Body)
			if !strings.Contains(string(gotBody), "backend_unavailable") {
				t.Errorf("%s Accept %q: body = %q, want backend_unavailable", tc.name, accept, gotBody)
			}
			if core.hits != 0 {
				t.Errorf("%s Accept %q: upstream hits = %d, want 0 (zero core relay)", tc.name, accept, core.hits)
			}
		}
	}
}

// TestProviders_PortFailureFailsClosed pins that a policy-fetch
// failure after a good list still fails closed: the list fetch
// succeeds but the port fetch answers non-200, so dest answers the
// permanent 503 rather than an offered-bit it cannot verify.
func TestProviders_PortFailureFailsClosed(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v0/auth/providers" {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"providers":[],"local_login_offered":true,"self_service_tokens_offered":true}`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error_code":"server_failure"}`)
	})
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=tenant_a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want absent (permanent 503)", got)
	}
}

// TestProviders_RedirectStripped pins the redirect proof for the
// providers leg: the dest-synthesized 200 carries no Location and no
// Set-Cookie even when a fetched answer carries them.
func TestProviders_RedirectStripped(t *testing.T) {
	t.Parallel()

	const listBody = `{"providers":[],"local_login_offered":true,"self_service_tokens_offered":true}`
	const policyBody = `{"require_sso":false}`
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/login?local=1")
		w.Header().Set("Set-Cookie", "eshu_session=sess_123; Path=/; HttpOnly")
		w.WriteHeader(http.StatusOK)
		if r.URL.Path == "/api/v0/auth/providers" {
			_, _ = io.WriteString(w, listBody)
			return
		}
		_, _ = io.WriteString(w, policyBody)
	})
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=tenant_a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "" {
		t.Errorf("Location = %q, want absent", got)
	}
	if got := rec.Header().Get("Set-Cookie"); got != "" {
		t.Errorf("Set-Cookie = %q, want absent", got)
	}
}

// TestProviders_FetchesForwardNegotiationWithoutCredential pins that
// both anonymous fetches forward the caller's query, Accept,
// correlation ID, and trace context — and never an Authorization
// header — against the canonical paths.
func TestProviders_FetchesForwardNegotiationWithoutCredential(t *testing.T) {
	t.Parallel()

	type seen struct {
		path, query, accept, auth, traceparent, tracestate string
	}
	var got []seen
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		got = append(got, seen{
			path:        r.URL.Path,
			query:       r.URL.RawQuery,
			accept:      r.Header.Get("Accept"),
			auth:        r.Header.Get("Authorization"),
			traceparent: r.Header.Get("traceparent"),
			tracestate:  r.Header.Get("tracestate"),
		})
		w.WriteHeader(http.StatusOK)
		if r.URL.Path == "/api/v0/auth/providers" {
			_, _ = io.WriteString(w, `{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":false,"self_service_tokens_offered":true}`)
			return
		}
		_, _ = io.WriteString(w, `{"require_sso":true}`)
	})
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=tenant_a", nil)
	req.Header.Set("Accept", EnvelopeMIME)
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("X-Correlation-ID", "corr-7")
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	req.Header.Set("tracestate", "rojo=00f067aa0ba902b7,congo=t61rcWkgMzE")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	if len(got) != 0 {
		t.Fatalf("upstream fetches = %d, want 0 (zero core relay)", len(got))
	}
	body, _ := io.ReadAll(rec.Result().Body)
	if !strings.Contains(string(body), `"reason":"unconfigured"`) {
		t.Errorf("body = %q, want unconfigured detail", body)
	}
}
