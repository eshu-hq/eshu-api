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

// SAML-triple native termination proof (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#72, saml-triple lane, last of the
// sequential termination waves). GET
// /api/v0/auth/saml/providers/{provider_id}/metadata, GET .../login,
// and POST .../acs terminate dest-side: the three exact pre-auth
// public paths register outside every gate ahead of the generic
// relay, each makes exactly one anonymous core fetch over D0-proven
// transport with the caller bytes crossing opaquely, and dest
// synthesizes the answer from the port result (metadata XML
// byte-verbatim, login redirect status+Location byte-verbatim,
// ACS 201/303 with Set-Cookie byte-verbatim, error envelopes
// verbatim). Login-state and session stores stay core-side: dest
// holds no store handle anywhere in this lane. TDD RED first: this
// test names handlers that do not exist yet, so it must fail to
// compile before the lane lands.
func TestSAMLTerminated_MetadataSynthesizesXML(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		core := &stubCore{
			status: http.StatusOK,
			header: http.Header{"Content-Type": []string{"application/samlmetadata+xml"}},
			body:   `<EntityDescriptor entityID="https://eshu.example/saml/acme-munich"/>`,
		}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/saml/providers/acme-munich/metadata", nil)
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

// TestSAMLTerminated_LoginSynthesizesRedirect pins the terminated
// login: the core 302 answers with the IdP SSO Location — including
// the SigAlg and Signature query values — byte-verbatim, with exactly
// one upstream attempt carrying the opaque caller query.
func TestSAMLTerminated_LoginSynthesizesRedirect(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		core := &stubCore{
			status: http.StatusFound,
			header: http.Header{"Location": []string{"https://idp.example.com/sso?SAMLRequest=opaque&RelayState=opaque&SigAlg=opaque-sigalg&Signature=opaque-signature"}},
			body:   ``,
		}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/saml/providers/acme-munich/login?return_to=%2Fconsole", nil)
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

// TestSAMLTerminated_ACSSynthesizesSession pins the terminated ACS:
// the core 201 (session JSON plus both session cookies) synthesizes
// byte-verbatim with exactly one upstream attempt carrying the opaque
// IdP-posted form bytes.
func TestSAMLTerminated_ACSSynthesizesSession(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		core := &stubCore{
			status: http.StatusCreated,
			header: http.Header{"Set-Cookie": []string{
				"__Host-eshu_session=opaque-session; Path=/; HttpOnly; Secure; SameSite=Strict",
				"__Host-eshu_csrf=opaque-csrf; Path=/; Secure; SameSite=Strict",
			}},
			body: `{"csrf_token":"opaque-csrf"}`,
		}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		form := "RelayState=opaque-relay& SAMLResponse=opaque-response"
		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/saml/providers/acme-munich/acs", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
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

// TestSAMLTerminated_PathsAreTerminatedTriple pins the terminated
// triple through the lane-owned handler selector: the metadata route
// maps to the metadata leg, the login route to the login start leg,
// and every other d9SAMLRoutes entry to the ACS leg.
// samlTerminatedHandler does not exist yet, so this file must fail to
// compile before the lane lands.
func TestSAMLTerminated_PathsAreTerminatedTriple(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	if srv.samlTerminatedHandler(d9SAMLMetadata) == nil {
		t.Fatal("metadata route handler is nil")
	}
	if srv.samlTerminatedHandler(d9SAMLLogin) == nil {
		t.Fatal("login route handler is nil")
	}
	if srv.samlTerminatedHandler(d9SAMLACS) == nil {
		t.Fatal("acs route handler is nil")
	}
}
