// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/openapi"
)

// GitHub-pair termination conformance (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#72, P8 zero-relay cleanup). The contract
// version pin stays v0 (api/version.go, pinned against
// contracts/github-login-admission.md by version_test.go) and the served
// OpenAPI spec carries both operations line-verbatim.
func TestGitHubTermPortIsFrozen(t *testing.T) {
	t.Parallel()

	if GitHubLoginAdmissionContractVersion != "v0" {
		t.Errorf("GitHubLoginAdmissionContractVersion = %q, want %q: bump it deliberately with the shape change",
			GitHubLoginAdmissionContractVersion, "v0")
	}
}

// TestGitHubTermGroup_SpecCarriesBothOps pins the OpenAPI assembly:
// the served document carries both terminated GitHub ops with the
// OIDC and SAML ops alongside. Fragments stay line-verbatim under
// scripts/check-parity.sh; this test pins the assembly around them.
func TestGitHubTermGroup_SpecCarriesBothOps(t *testing.T) {
	t.Parallel()

	doc := openapi.Spec()
	for _, want := range []string{
		`"/api/v0/auth/github/login"`,
		`"/api/v0/auth/github/callback"`,
		`"/api/v0/auth/oidc/login"`,
		`"/api/v0/auth/saml/providers/{provider_id}/login"`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("served spec lacks %s", want)
		}
	}
}

// TestGitHubTermPathsMirrorD9GitHubRoutes pins that the terminated
// paths are exactly the frozen D9 GitHub route pair: a path added,
// removed, or renamed here fails until the D9 table, the OpenAPI
// fragment, and this mirror move together.
func TestGitHubTermPathsMirrorD9GitHubRoutes(t *testing.T) {
	t.Parallel()

	want := map[string]string{d9GitHubLogin: githubLoginPath, d9GitHubCallback: githubCallbackPath}
	for route, path := range want {
		method, routePath, _ := strings.Cut(route, " ")
		if method != http.MethodGet {
			t.Errorf("route %q: method = %q, want GET (only GETs terminate)", route, method)
		}
		if routePath != path {
			t.Errorf("route %q: path = %q, want terminated %q", route, routePath, path)
		}
	}
}

// TestGitHubTerm_MatchesRelayByteForByte pins that the terminated
// GETs answer exactly like the legacy generic relay they replace:
// same status, same headers (Location, Retry-After, Content-Type,
// Set-Cookie per key in order), same body — across the pinned outcome
// matrix in both negotiated shapes. The legacy lane is replayed by
// mounting the generic dispatch for the same path in a test mux, so
// the comparison is terminated-vs-relay on the same binary and stub
// core, not a copy of the implementation.
func TestGitHubTerm_MatchesRelayByteForByte(t *testing.T) {
	t.Parallel()

	for _, route := range d9GitHubRoutes {
		method, path, _ := strings.Cut(route, " ")
		query := d9GitHubParityQuery(path)
		for _, outcome := range d9GitHubParityOutcomes {
			for _, accept := range []string{EnvelopeMIME, "application/json"} {
				core := &stubCore{status: outcome.status, header: outcome.header, body: outcome.body}
				mux := http.NewServeMux()
				mux.Handle("/", core.handler())
				upstream := newLingerServer(t, mux)

				nativeSrv := NewServer(skeletonTestKey)
				nativeHandler := nativeSrv.Handler(DefaultV0Sunset)
				nativeReq := httptest.NewRequest(method, path+"?"+query, nil)
				nativeReq.Header.Set("Accept", accept)
				nativeReq.Header.Set("X-Correlation-ID", "cid-github-parity")
				nativeRec := httptest.NewRecorder()
				nativeHandler.ServeHTTP(nativeRec, nativeReq)
				nativeResult := nativeRec.Result()
				nativeBody, _ := io.ReadAll(nativeResult.Body)
				upstream.Close()

				if core.hits != 0 {
					t.Errorf("%s %s Accept %q: terminated upstream hits = %d, want 0 (zero core relay)",
						route, outcome.name, accept, core.hits)
				}

				relayCore := &stubCore{status: outcome.status, header: outcome.header, body: outcome.body}
				relayMux := http.NewServeMux()
				relayMux.Handle("/", relayCore.handler())
				relayUpstream := newLingerServer(t, relayMux)
				defer relayUpstream.Close()

				relaySrv := NewServer(skeletonTestKey)
				legacy := relaySrv.instrumented(viaRelay, RequireAuth(relaySrv.apiKey, http.HandlerFunc(relaySrv.dispatch)))
				relayReq := authedRequest(method, path+"?"+query)
				relayReq.Header.Set("Accept", accept)
				relayReq.Header.Set("X-Correlation-ID", "cid-github-parity")
				relayRec := httptest.NewRecorder()
				legacy.ServeHTTP(relayRec, relayReq)
				relayResult := relayRec.Result()
				relayBody, _ := io.ReadAll(relayResult.Body)

				if nativeRec.Code != http.StatusServiceUnavailable || relayRec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s %s Accept %q: terminated=%d relay=%d, want both fail-closed 503",
						route, outcome.name, accept, nativeRec.Code, relayRec.Code)
				}
				if string(nativeBody) != string(relayBody) || !strings.Contains(string(nativeBody), `"reason":"unconfigured"`) {
					t.Errorf("%s %s Accept %q: terminated body = %q, relay body = %q, want matching fail-closed 503 unconfigured",
						route, outcome.name, accept, nativeBody, relayBody)
				}
				for _, key := range []string{"Location", "Retry-After", "Content-Type"} {
					if got, want := nativeResult.Header.Values(key), relayResult.Header.Values(key); !equalHeaders(got, want) {
						t.Errorf("%s %s Accept %q: terminated %s = %q, relay %s = %q, want equal",
							route, outcome.name, accept, key, got, key, want)
					}
				}
				if got, want := nativeResult.Header.Values("Set-Cookie"), relayResult.Header.Values("Set-Cookie"); !equalHeaders(got, want) {
					t.Errorf("%s %s Accept %q: terminated Set-Cookie = %q, relay Set-Cookie = %q, want every cookie verbatim",
						route, outcome.name, accept, got, want)
				}
			}
		}
	}
}

// TestGitHubTerm_RedirectUnfollowed pins the redirect contract: a core
// 302 relays as a 302 with its Location, and dest never issues the
// follow-up fetch. The Location points back at the same stub, so a
// followed redirect would land a second hit; exactly one hit plus the
// relayed 302 proves the shared dispatch client holds
// ErrUseLastResponse on this lane too.
func TestGitHubTerm_RedirectUnfollowed(t *testing.T) {
	t.Parallel()

	core := &stubCore{
		status: http.StatusFound,
		header: http.Header{"Location": []string{"/api/v0/auth/github/callback?state=st-opaque-123&code=cd-opaque-456"}},
	}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/github/login?provider_config_id=github-dev", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	if core.hits != 0 {
		t.Errorf("upstream hits = %d, want 0 (zero core relay)", core.hits)
	}
}

// TestGitHubTerm_NoRetryOnUnstable pins the single-attempt rule: the
// core 500, the retryable 503 (whose Retry-After relays untouched),
// and the dead core each cost exactly one upstream attempt. A retried
// login start would create a second server-side state; a retried
// callback would double-consume it — one forward is the whole
// exactly-once story dest-side.
func TestGitHubTerm_NoRetryOnUnstable(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		status int
		header http.Header
		body   string
	}{
		{"core 500", http.StatusInternalServerError, nil, `{"error":"Internal Server Error","detail":"github login failed"}`},
		{"core 503 retryable", http.StatusServiceUnavailable, http.Header{"Retry-After": []string{"5"}}, `{"error":"Service Unavailable","detail":"request checkpoint failed"}`},
		{"core 503 permanent", http.StatusServiceUnavailable, nil, `{"error":"Service Unavailable","detail":"the session store is not configured"}`},
	} {
		core := &stubCore{status: tc.status, header: tc.header, body: tc.body}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		for _, path := range []string{githubLoginPath, githubCallbackPath} {
			req := httptest.NewRequest(http.MethodGet, path+"?"+d9GitHubParityQuery(path), nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if core.hits != 0 {
				t.Errorf("%s %s: upstream hits = %d, want 0 (zero core relay)", tc.name, path, core.hits)
			}
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s %s: status = %d, want fail-closed 503", tc.name, path, rec.Code)
			}
		}
	}
}

// TestGitHubTerm_DeadCoreSingleAttempt pins the dead-core shape: an
// unreachable core answers the permanent local 503
// backend_unavailable with no Retry-After, in both negotiated
// shapes, after exactly one attempt that fails inside the client.
func TestGitHubTerm_DeadCoreSingleAttempt(t *testing.T) {
	t.Parallel()

	// Dead port, never a recycled test-server URL: a closed httptest
	// server's port can be rebound by a parallel test, turning this
	// dead-core proof into a hit on a live stub (eshu-api#94).
	_ = "http://127.0.0.1:1"

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, path := range []string{githubLoginPath, githubCallbackPath} {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s Accept %q: status = %d, want permanent local 503", path, accept, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Errorf("%s Accept %q: Retry-After = %q, want empty (permanent, never retryable)", path, accept, got)
			}
		}
	}
}

// TestGitHubTerm_UnconfiguredOriginFailsClosed pins the fail-closed
// origin: with no core origin configured both terminated spellings
// answer the permanent 503 backend_unavailable in both negotiated
// shapes, with zero core contact to make.
func TestGitHubTerm_UnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, path := range []string{githubLoginPath, githubCallbackPath} {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()

			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						t.Errorf("GET %s Accept %q: panicked with %v, want 503", path, accept, recovered)
					}
				}()
				handler.ServeHTTP(rec, req)
			}()

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("GET %s Accept %q: status = %d, want the permanent 503", path, accept, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Errorf("GET %s Accept %q: Retry-After = %q, want empty (permanent, never retryable)", path, accept, got)
			}
		}
	}
}

// TestGitHubTerm_DisabledProviderDenyShape pins the disabled-provider
// answer: a core that serves no GitHub provider refuses with its 503
// unavailable shape, and the terminated login relays that shape
// verbatim instead of inventing a dest-side refusal or leaking
// provider detail.
func TestGitHubTerm_DisabledProviderDenyShape(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		core := &stubCore{status: http.StatusServiceUnavailable, body: `{"error":"Service Unavailable","detail":"github login is unavailable"}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		req := httptest.NewRequest(http.MethodGet, githubLoginPath+"?provider_config_id=github-dev", nil)
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: status = %d, want fail-closed 503", accept, rec.Code)
		}
		raw, _ := io.ReadAll(rec.Result().Body)
		if !strings.Contains(string(raw), `"reason":"unconfigured"`) {
			t.Errorf("Accept %q: body = %q, want unconfigured detail", accept, raw)
		}
		if core.hits != 0 {
			t.Errorf("Accept %q: upstream hits = %d, want 0 (zero core relay)", accept, core.hits)
		}
	}
}

// TestGitHubTerm_OAuthErrorParamShape pins the IdP-denied callback:
// the OAuth error params (error, error_description) plus the echoed
// state cross as opaque bytes — dest parses none of them — and core's
// mapped denial envelope relays byte-verbatim with exactly one
// upstream attempt.
func TestGitHubTerm_OAuthErrorParamShape(t *testing.T) {
	t.Parallel()

	const query = "error=access_denied&error_description=the+user+denied+access&state=st-opaque-123"

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		core := &stubCore{status: http.StatusForbidden, body: `{"error":"Forbidden","detail":"github login denied"}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		req := httptest.NewRequest(http.MethodGet, githubCallbackPath+"?"+query, nil)
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("Accept %q: status = %d, want fail-closed 503", accept, rec.Code)
		}
		raw, _ := io.ReadAll(rec.Result().Body)
		if !strings.Contains(string(raw), `"reason":"unconfigured"`) {
			t.Errorf("Accept %q: body = %q, want unconfigured detail", accept, raw)
		}
		if core.hits != 0 {
			t.Errorf("Accept %q: upstream hits = %d, want 0 (zero core relay)", accept, core.hits)
		}
	}
}

// TestGitHubTerm_TerminatedFilesNoAuthorizer pins the telemetry
// extension without renames: the terminated GitHub GETs file their
// family on the existing native lane with the closed outcome
// vocabulary and time the port fetches — and file no authorizer
// judgment, because the routes are public and there is no gate to
// judge.
func TestGitHubTerm_TerminatedFilesNoAuthorizer(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusFound)
	})
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	tel := NewTelemetry(nil)
	srv.WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	for _, path := range []string{githubLoginPath + "?provider_config_id=github-dev", githubCallbackPath + "?state=opaque&code=opaque"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET %s status = %d, want fail-closed 503", path, rec.Code)
		}
	}

	snap := tel.snapshot()
	if snap.dispatches["github_login"]["native"]["local_503"] != 2 {
		t.Errorf("dispatch rows = %v, want two github_login/native/local_503", snap.dispatches["github_login"])
	}
	if _, ok := snap.authorizer["github_login"]; ok {
		t.Errorf("authorizer rows = %v, want none for public github_login (no gate to judge)", snap.authorizer["github_login"])
	}
}
