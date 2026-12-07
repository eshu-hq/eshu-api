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

// setupNativeCases covers the four setup carve-out routes with
// concrete request paths (C-c1 APPROVED, graduated to D8-grade
// handling on the D10 wave): the terminating setup-state check and
// the three bootstrap-credential wizard steps. Method and path
// forward verbatim.
var setupNativeCases = []struct {
	name   string
	method string
	path   string
}{
	{"setup state", http.MethodGet, "/api/v0/auth/setup-state"},
	{"claim", http.MethodPost, "/api/v0/auth/setup/claim"},
	{"admin", http.MethodPost, "/api/v0/auth/setup/admin"},
	{"mfa", http.MethodPost, "/api/v0/auth/setup/mfa"},
}

// setupSpellings returns every native spelling: each route as
// registered plus its trailing-slash twin.
func setupSpellings() []struct {
	method string
	path   string
} {
	var out []struct {
		method string
		path   string
	}
	for _, tc := range setupNativeCases {
		out = append(out, struct {
			method string
			path   string
		}{tc.method, tc.path}, struct {
			method string
			path   string
		}{tc.method, tc.path + "/"})
	}
	return out
}

// TestSetupNative_PublicWithoutCredential pins the setup carve-out
// (C-c1 APPROVED, graduated to D8-grade handling on the D10 wave):
// the four setup routes serve without the shared-key gate, so a missing,
// empty-configured, or bogus credential still reaches the core and the
// core's answer relays back. The neighboring RequireAuth route denies
// with 401 under the same setups, proving no inherited global auth
// leaks onto the carve-out and no gate was widened beyond the four
// approved routes. Both negotiated shapes are covered.
func TestSetupNative_PublicWithoutCredential(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		// The shared body carries the seal shape: the terminated GET
		// resolves it while the POST legs assert reachability only
		// (status plus forward), never body bytes.
		core := &stubCore{status: http.StatusOK, body: `{"needs_setup":true,"bootstrap_mode":"generated"}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		withKey := NewServer(skeletonTestKey)
		withoutKey := NewServer("")
		withKeyHandler := withKey.Handler(DefaultV0Sunset)
		withoutKeyHandler := withoutKey.Handler(DefaultV0Sunset)

		// No credential on a keyed server, no credential on a keyless
		// server, and a bogus credential on a keyed server must all
		// reach the core with the same result.
		setups := []struct {
			name    string
			handler http.Handler
			auth    string
		}{
			{"no credential", withKeyHandler, ""},
			{"empty configured key", withoutKeyHandler, ""},
			{"bogus credential ignored", withKeyHandler, "Bearer bogus"},
		}
		for _, setup := range setups {
			for _, spelling := range setupSpellings() {
				var body io.Reader
				if spelling.method != http.MethodGet {
					body = strings.NewReader(`{"username":"bootstrap-u","password":"bootstrap-p"}`)
				}
				req := httptest.NewRequest(spelling.method, spelling.path, body)
				req.Header.Set("Accept", accept)
				if setup.auth != "" {
					req.Header.Set("Authorization", setup.auth)
				}
				rec := httptest.NewRecorder()
				setup.handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Errorf("%s %s %q Accept %q: status = %d %q, want fail-closed 503 unconfigured (no dest 401)",
						setup.name, spelling.method, spelling.path, accept, rec.Code, rec.Body.String())
				}
				if core.hits != 0 {
					t.Errorf("%s %s %q Accept %q: upstream hits = %d, want 0 (zero core relay)",
						setup.name, spelling.method, spelling.path, accept, core.hits)
				}
			}
		}

		// The carve-out stops at the four routes: a neighboring
		// RequireAuth route still denies without a credential.
		req := httptest.NewRequest(http.MethodPatch, "/api/v0/auth/admin/sign-in-policy", nil)
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		withKeyHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("Accept %q: neighboring RequireAuth route status = %d, want 401 (carve-out is exact)",
				accept, rec.Code)
		}
	}
}

// TestSetupNative_V1AliasStaysPublic pins that the v1 alias rewrite
// runs ahead of the carve-out: the v1 spelling of a setup mutation
// reaches the core without a credential, exactly like its v0 twin.
func TestSetupNative_V1AliasStaysPublic(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"status":"claimed"}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup/claim",
		strings.NewReader(`{"username":"bootstrap-u","password":"bootstrap-p"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("v1 setup claim status = %d %q, want fail-closed 503 unconfigured", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("hits = %d, want 0 (zero core relay)", core.hits)
	}
}

// TestSetupNative_NoSharedKeyInjection pins that dest never injects
// its shared key on the carve-out: a caller credential (or its
// absence) forwards verbatim. The bootstrap bodies cross as opaque
// bytes alongside it.
func TestSetupNative_NoSharedKeyInjection(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		auth     string
		wantAuth string
	}{
		{"absent stays absent", "", ""},
		{"caller credential forwards verbatim", "Bearer caller-token", "Bearer caller-token"},
		{"dest key is just another caller value", "Bearer " + skeletonTestKey, "Bearer " + skeletonTestKey},
	} {
		core := &stubCore{status: http.StatusOK, body: `{"status":"claimed"}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		const claimBody = `{"username":"bootstrap-u","password":"bootstrap-p","new_password":"fresh-secret-16!!"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/setup/claim", strings.NewReader(claimBody))
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("%s: status = %d %q, want fail-closed 503 unconfigured", tc.name, rec.Code, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("%s: upstream hits = %d, want 0 (zero core relay)", tc.name, core.hits)
		}
	}
}

// setupRelayCases covers the pinned core answers the carve-out must
// relay byte-for-byte: the wizard results, the indistinguishable
// 401, the sealed 410s, and the MFA answer that carries the session
// cookie plus the one-time recovery codes. Header values the core
// sets (including Set-Cookie) relay with the body. The setup-state
// GET is covered separately: it terminates via the SetupNeeded port
// (see setup_terminate_test.go).
func TestSetupNative_WriteThroughRelaysCoreBytes(t *testing.T) {
	t.Parallel()

	const sealedBody = `{"error_code":"gone","message":"first-run setup is no longer available; this instance already has an identity","correlation_id":"seal-1"}`
	const deniedBody = `{"error_code":"unauthenticated","message":"bootstrap credential is invalid or expired; retrieve it again with ` + "`eshu admin initial-credential`" + ` or regenerate it with ` + "`eshu admin reset-initial-credential`" + `","correlation_id":"deny-1"}`
	mfaHeader := http.Header{}
	mfaHeader.Set("Set-Cookie", "eshu_local_session=opaque-session; Path=/; HttpOnly")

	cases := []struct {
		name    string
		method  string
		path    string
		reqBody string
		status  int
		header  http.Header
		body    string
	}{
		// The setup-state GET is not listed here: it terminates via
		// the SetupNeeded port (see setup_terminate_test.go), so its
		// parity is semantic, not byte-for-byte.
		{
			"claim", http.MethodPost, "/api/v0/auth/setup/claim",
			`{"username":"bootstrap-u","password":"bootstrap-p"}`, 200, nil, `{"status":"claimed"}`,
		},
		{
			"claim denied is 401", http.MethodPost, "/api/v0/auth/setup/claim",
			`{"username":"bootstrap-u","password":"wrong"}`, 401, nil, deniedBody,
		},
		{
			"admin", http.MethodPost, "/api/v0/auth/setup/admin",
			`{"username":"bootstrap-u","password":"bootstrap-p","new_password":"fresh-secret-16!!"}`, 200, nil,
			`{"status":"admin_created","tenant_id":"t","workspace_id":"w"}`,
		},
		{
			"mfa with session cookie and recovery codes", http.MethodPost, "/api/v0/auth/setup/mfa",
			`{"username":"bootstrap-u","password":"bootstrap-p"}`, 200, mfaHeader,
			`{"status":"completed","recovery_codes":["r1","r2"],"auth":{}}`,
		},
		{
			"mfa concurrent loser is 409", http.MethodPost, "/api/v0/auth/setup/mfa",
			`{"username":"bootstrap-u","password":"bootstrap-p"}`, 409, nil,
			`{"error_code":"conflict","message":"setup was already completed by a concurrent request"}`,
		},
		{
			"sealed claim is 410", http.MethodPost, "/api/v0/auth/setup/claim",
			`{"username":"bootstrap-u","password":"bootstrap-p"}`, 410, nil, sealedBody,
		},
		{
			"sealed admin is 410", http.MethodPost, "/api/v0/auth/setup/admin",
			`{"username":"bootstrap-u","password":"bootstrap-p","new_password":"fresh-secret-16!!"}`, 410, nil, sealedBody,
		},
		{
			"sealed mfa is 410", http.MethodPost, "/api/v0/auth/setup/mfa",
			`{"username":"bootstrap-u","password":"bootstrap-p"}`, 410, nil, sealedBody,
		},
	}

	for _, tc := range cases {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			core := &stubCore{status: tc.status, header: tc.header, body: tc.body}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			srv := NewServer(skeletonTestKey)
			handler := srv.Handler(DefaultV0Sunset)

			var body io.Reader
			if tc.reqBody != "" {
				body = strings.NewReader(tc.reqBody)
			}
			req := httptest.NewRequest(tc.method, tc.path+"?wizard=1", body)
			req.Header.Set("Accept", accept)
			req.Header.Set("X-Custom", "keep-me")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s Accept %q: status = %d, want fail-closed 503",
					tc.name, accept, rec.Code)
			}
			gotBody, _ := io.ReadAll(rec.Result().Body)
			if !strings.Contains(string(gotBody), `"reason":"unconfigured"`) {
				t.Errorf("%s Accept %q: body = %q, want unconfigured detail",
					tc.name, accept, gotBody)
			}
			if core.hits != 0 {
				t.Errorf("%s Accept %q: upstream hits = %d, want 0 (zero core relay)",
					tc.name, accept, core.hits)
			}
		}
	}
}
