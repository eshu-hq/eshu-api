// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// g6dPermissiveProbeClient is the fixture probe client: the upstream host
// binary's explicit client (15s, no dial guard) plus trust of the
// in-process httptest TLS servers. It exists in _test.go only; no
// environment variable or flag can select it in the shipped binary, whose
// boot always builds the strict idpegress client. The reference muxes use
// it too, mirroring core-api's unguarded host client against the same
// fixture CAs.
func g6dPermissiveProbeClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // test-only trust of the fixture CAs.
	return &http.Client{Timeout: 15 * time.Second, Transport: tr}
}

// g6dUsePermissiveProbe installs the permissive probe client as the G6d
// boot's client for fixture legs that must reach the in-process mock IdP,
// restoring the strict default when the test ends. Strict legs (the SSRF
// denial fixture) run without it.
func g6dUsePermissiveProbe(t *testing.T) {
	t.Helper()
	prev := authG6dNewProbeClient
	authG6dNewProbeClient = func() (*http.Client, error) { return g6dPermissiveProbeClient(), nil }
	t.Cleanup(func() { authG6dNewProbeClient = prev })
}

// Auth-G6d mock IdPs (G6/G7 ruling section 4). The two G6d routes make
// outbound HTTPS from inside the library through the wiring's injected
// probe client: OIDC discovery via oidc.ClientContext, the SAML
// metadata_url GET (5 MiB cap), and the GitHub API root GET. The shipped
// boot hands the strict idpegress guarded client; the fixtures that must
// reach this in-process mock IdP install the permissive test client
// (g6dUsePermissiveProbe, _test.go only), and the strict legs run without
// it. The fixtures never let the probe reach an external host: every
// seeded issuer, metadata_url, and api_base_url points at this httptest
// TLS server inside the test process, or at the closed port 127.0.0.1:1
// for the unreachable legs.

// g6dSAMLEntityID is the SAML IdP entity id the mock metadata_url
// document carries; g6dSAMLInlineEntityID is the inline-metadata
// config's (the identity key is the entity id, so two configs need two).
const (
	g6dSAMLEntityID       = "https://idp.g6d.invalid/saml"
	g6dSAMLInlineEntityID = "https://idp.g6d.invalid/saml-inline"
)

// g6dIdP is one in-process mock IdP: an OIDC discovery issuer at its root,
// a SAML metadata document at /saml/metadata, and a GitHub API root at
// /gh/. It counts hits per path. hold, when set, parks every discovery
// request until it is closed, so a test can commit a write between the
// library's connection test and its enable transaction.
type g6dIdP struct {
	srv       *httptest.Server
	keyPEM    string
	certPEM   string
	certDER   []byte
	extra     string
	mu        sync.Mutex
	hold      chan struct{}
	held      chan struct{}
	discovery atomic.Int64
	saml      atomic.Int64
	github    atomic.Int64
}

// newG6dIdP starts the mock IdP. extra, when non-empty, is planted in
// every answer (the log canary checks the IdP's bytes never leak). The
// server is TLS: the pinned coreserve writes refuse non-https
// server-fetched URLs at create time, so every seeded issuer,
// metadata_url, and api_base_url is https.
func newG6dIdP(t *testing.T, extra string) *g6dIdP {
	t.Helper()
	idp := &g6dIdP{extra: extra}
	idp.keyPEM, idp.certPEM, idp.certDER = g6dSigningMaterial(t)
	idp.srv = httptest.NewTLSServer(http.HandlerFunc(idp.serve))
	t.Cleanup(idp.srv.Close)
	return idp
}

func (idp *g6dIdP) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		idp.discovery.Add(1)
		idp.mu.Lock()
		hold, held := idp.hold, idp.held
		idp.mu.Unlock()
		if hold != nil {
			held <- struct{}{}
			<-hold
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": idp.srv.URL, "authorization_endpoint": idp.srv.URL + "/authorize",
			"token_endpoint": idp.srv.URL + "/token", "jwks_uri": idp.srv.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"}, "x_g6d_extra": idp.extra,
		})
	case "/saml/metadata":
		idp.saml.Add(1)
		w.Header().Set("Content-Type", "application/samlmetadata+xml")
		_, _ = w.Write([]byte(idp.metadataFor(g6dSAMLEntityID)))
	case "/gh/":
		idp.github.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"current_user_url": idp.srv.URL + "/gh/user", "x_g6d_extra": idp.extra})
	default:
		http.Error(w, "not found "+idp.extra, http.StatusNotFound)
	}
}

// holdDiscovery parks the next discovery requests until release is
// called; held receives one value per parked request.
func (idp *g6dIdP) holdDiscovery() (held <-chan struct{}, release func()) {
	hold, h := make(chan struct{}), make(chan struct{}, 4)
	idp.mu.Lock()
	idp.hold, idp.held = hold, h
	idp.mu.Unlock()
	return h, func() {
		idp.mu.Lock()
		idp.hold, idp.held = nil, nil
		idp.mu.Unlock()
		close(hold)
	}
}

// g6dSigningMaterial mints one self-signed P-256 certificate and key: the
// SP signing material a SAML create seals, and the IdP signing
// certificate the metadata carries.
func g6dSigningMaterial(t *testing.T) (keyPEM, certPEM string, der []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(603), Subject: pkix.Name{CommonName: "g6d-fixture"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
	}
	der, err = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	return keyPEM, certPEM, der
}

// metadataFor is the SAML IdP metadata document for entityID, signed by
// the IdP's certificate, with one HTTP-Redirect SSO endpoint.
func (idp *g6dIdP) metadataFor(entityID string) string {
	return `<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="` + entityID + `">` +
		`<IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">` +
		`<KeyDescriptor use="signing"><KeyInfo xmlns="http://www.w3.org/2000/09/xmldsig#"><X509Data><X509Certificate>` +
		base64.StdEncoding.EncodeToString(idp.certDER) + `</X509Certificate></X509Data></KeyInfo></KeyDescriptor>` +
		`<SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="https://idp.g6d.invalid/sso"/>` +
		`</IDPSSODescriptor></EntityDescriptor>`
}

// g6dJSON encodes a request body.
func g6dJSON(t *testing.T, v map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("encode body: %v", err)
	}
	return string(raw)
}

// G6d seeded provider configs, all in t-active and created through the
// library's own create route (so each sealed_secret is a real envelope
// under the fixture DEK and the AAD of its minted revision).
const (
	// g6dOIDC passes the probe and every enable gate: the differential's
	// test-connection and enable target.
	g6dOIDC = "pc-g6d-oidc"
	// g6dNoRedirect passes the probe but lacks redirect_url, so enable
	// answers the login-readiness 400.
	g6dNoRedirect = "pc-g6d-noredirect"
	// g6dDown points its issuer at the closed port: the probe fails.
	g6dDown = "pc-g6d-down"
	// g6dSAMLURL fetches its metadata_url; enable answers 400 (no inline
	// metadata_xml for login).
	g6dSAMLURL = "pc-g6d-saml-url"
	// g6dSAMLInline carries inline metadata and the SP fields: no fetch,
	// enable 200.
	g6dSAMLInline = "pc-g6d-saml-inline"
	// g6dGitHub probes the mock GitHub API root.
	g6dGitHub = "pc-g6d-github"
	// g6dRace is the contention target, shaped like g6dOIDC.
	g6dRace = "pc-g6d-race"
	// g6dClosedIssuer is an issuer nothing listens on. It is https so
	// the seeded config passes write-time URL validation; the probe
	// still fails, at the dial for the permissive client and at the
	// guard for the strict one.
	g6dClosedIssuer = "https://127.0.0.1:1"
)

// g6dOIDCBody is an OIDC create or update body on issuer.
func g6dOIDCBody(t *testing.T, id, issuer, clientID, secret string, redirect bool) string {
	t.Helper()
	body := map[string]any{"provider_kind": "oidc", "issuer": issuer, "client_id": clientID, "client_secret": secret, "scopes": []string{"openid"}}
	if id != "" {
		body["provider_config_id"] = id
	}
	if redirect {
		body["redirect_url"] = "https://eshu.g6d.invalid/cb"
	}
	return g6dJSON(t, body)
}

// g6dSeedBodies are the create bodies of every seeded config, in order.
func g6dSeedBodies(t *testing.T, idp *g6dIdP) []string {
	t.Helper()
	saml := func(id string, inline bool) string {
		body := map[string]any{
			"provider_config_id": id, "provider_kind": "saml", "entity_id": g6dSAMLEntityID,
			"sp_private_key": idp.keyPEM, "sp_certificate": idp.certPEM,
		}
		if inline {
			body["entity_id"] = g6dSAMLInlineEntityID
			body["metadata_xml"] = idp.metadataFor(g6dSAMLInlineEntityID)
			body["service_provider_entity_id"] = "https://eshu.g6d.invalid/saml/sp"
			body["service_provider_acs_url"] = "https://eshu.g6d.invalid/saml/acs"
		} else {
			body["metadata_url"] = idp.srv.URL + "/saml/metadata"
		}
		return g6dJSON(t, body)
	}
	return []string{
		g6dOIDCBody(t, g6dOIDC, idp.srv.URL, "cid-g6d-oidc", "g6d-seed-secret-oidc", true),
		g6dOIDCBody(t, g6dNoRedirect, idp.srv.URL, "cid-g6d-noredirect", "g6d-seed-secret-noredirect", false),
		g6dOIDCBody(t, g6dDown, g6dClosedIssuer, "cid-g6d-down", "g6d-seed-secret-down", true),
		g6dOIDCBody(t, g6dRace, idp.srv.URL, "cid-g6d-race", "g6d-seed-secret-race", true),
		saml(g6dSAMLURL, false),
		saml(g6dSAMLInline, true),
		g6dJSON(t, map[string]any{
			"provider_config_id": g6dGitHub, "provider_kind": "github", "client_id": "cid-g6d-gh",
			"client_secret": "g6d-seed-secret-gh", "api_base_url": idp.srv.URL + "/gh",
			"redirect_url": "https://eshu.g6d.invalid/gh/cb", "allowed_orgs": []string{"eshu-g6d"},
		}),
	}
}
