// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"compress/flate"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"io"
	"math/big"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"
)

// Auth-G7a test identity provider (eshu-hq/eshu-api#606). The fixtures need
// assertions the real crewjam verifier inside the library accepts, signed
// the way a real IdP signs them. This helper mirrors the pinned core
// module's own signer (core query/saml_verifier_go20266909_test.go:179-202:
// an enveloped RSA-SHA256 signature over the assertion with exclusive
// C14N), using the etree and goxmldsig modules the library already links;
// no dependency is added. It runs in the test process only: no request
// ever leaves it, and the SAML routes make no outbound call (DB and env
// providers both carry inline metadata, core samlauth/db_provider_config.go
// 84-116).

// G7a SAML identities (test-only, never production values).
const (
	// g7aProvider is the env SAML provider, seeded active in t-active.
	g7aProvider = "pc-g7a-saml"
	// g7aIdPEntity and g7aIdPSSO are the IdP issuer and SSO endpoint the
	// metadata advertises; the login redirect points at g7aIdPSSO.
	g7aIdPEntity = "https://idp.g7a.invalid/saml"
	g7aIdPSSO    = "https://idp.g7a.invalid/sso"
	// g7aSPEntity and g7aACSURL are the service provider identity and ACS.
	g7aSPEntity = "https://eshu.g7a.invalid/api/v0/auth/saml/providers/" + g7aProvider + "/metadata"
	g7aACSURL   = "https://eshu.g7a.invalid/api/v0/auth/saml/providers/" + g7aProvider + "/acs"
	// g7aMetadataEnv names the variable that carries the IdP metadata.
	g7aMetadataEnv = "ESHU_G7A_IDP_METADATA_XML"
	// The three NameIDs: an admin mapped to an all-scopes membership, a
	// reader mapped to the seeded u-1 (permission catalog enforced), and
	// a stranger with no external subject.
	g7aNameAdmin    = "alice.admin@g7a.invalid"
	g7aNameReader   = "bob.reader@g7a.invalid"
	g7aNameStranger = "mallory@g7a.invalid"
)

// g7aIdP is one signing identity: an RSA key and its self-signed
// certificate, valid around now.
type g7aIdP struct {
	key  *rsa.PrivateKey
	cert []byte
}

// newG7aIdP generates a fresh IdP signing identity.
func newG7aIdP(t *testing.T) *g7aIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate IdP key: %v", err)
	}
	now := time.Now().UTC()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "idp.g7a.invalid"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(48 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create IdP cert: %v", err)
	}
	return &g7aIdP{key: key, cert: der}
}

// metadata is the IdP metadata document both sides read from the
// environment: the issuer, one signing certificate, the redirect SSO
// endpoint, and a validUntil a day out.
func (idp *g7aIdP) metadata() string {
	return `<md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" xmlns:ds="http://www.w3.org/2000/09/xmldsig#" entityID="` +
		g7aIdPEntity + `" validUntil="` + time.Now().UTC().Add(24*time.Hour).Format(time.RFC3339) +
		`"><md:IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">` +
		`<md:KeyDescriptor use="signing"><ds:KeyInfo><ds:X509Data><ds:X509Certificate>` +
		base64.StdEncoding.EncodeToString(idp.cert) +
		`</ds:X509Certificate></ds:X509Data></ds:KeyInfo></md:KeyDescriptor>` +
		`<md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="` + g7aIdPSSO + `"/>` +
		`</md:IDPSSODescriptor></md:EntityDescriptor>`
}

// env is the SAML environment both sides read: one env provider whose
// provider_config_id is the seeded g7aProvider row, and its metadata.
func (idp *g7aIdP) env() map[string]string {
	return map[string]string{
		authSAMLProvidersEnv: `[{"provider_config_id":"` + g7aProvider + `","service_provider_entity_id":"` + g7aSPEntity +
			`","service_provider_acs_url":"` + g7aACSURL + `","identity_provider_metadata_xml_env":"` + g7aMetadataEnv +
			`","expected_identity_provider_entity_id":"` + g7aIdPEntity + `"}]`,
		g7aMetadataEnv: idp.metadata(),
	}
}

// g7aAssertion is one IdP answer to an AuthnRequest.
type g7aAssertion struct {
	requestID string
	nameID    string
	// audience overrides the SP entity (a wrong audience must be denied).
	audience string
	// unsigned skips the signature (the verifier must refuse it).
	unsigned bool
	// signer overrides the signing identity (a foreign key must be denied).
	signer *g7aIdP
	// expired moves the validity window into the past.
	expired bool
}

// g7aRandomID is a fresh SAML ID (an NCName: a letter first).
func g7aRandomID(t *testing.T) string {
	t.Helper()
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("random id: %v", err)
	}
	return "id-" + hex.EncodeToString(b[:])
}

// response builds the base64 SAMLResponse for a: the Response envelope
// (unsigned, as many IdPs send it) around an enveloped-signature assertion.
func (idp *g7aIdP) response(t *testing.T, a g7aAssertion) string {
	t.Helper()
	now := time.Now().UTC()
	if a.expired {
		now = now.Add(-2 * time.Hour)
	}
	ts, later := now.Format(time.RFC3339), now.Add(5*time.Minute).Format(time.RFC3339)
	audience := g7aSPEntity
	if a.audience != "" {
		audience = a.audience
	}
	assertion := `<saml:Assertion xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="` + g7aRandomID(t) +
		`" IssueInstant="` + ts + `" Version="2.0"><saml:Issuer>` + g7aIdPEntity + `</saml:Issuer>` +
		`<saml:Subject><saml:NameID Format="urn:oasis:names:tc:SAML:2.0:nameid-format:persistent">` + xmlEscape(a.nameID) +
		`</saml:NameID><saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer">` +
		`<saml:SubjectConfirmationData InResponseTo="` + a.requestID + `" NotOnOrAfter="` + later + `" Recipient="` + g7aACSURL + `"/>` +
		`</saml:SubjectConfirmation></saml:Subject><saml:Conditions NotBefore="` + ts + `" NotOnOrAfter="` + later + `">` +
		`<saml:AudienceRestriction><saml:Audience>` + audience + `</saml:Audience></saml:AudienceRestriction></saml:Conditions>` +
		`<saml:AuthnStatement AuthnInstant="` + ts + `" SessionIndex="s1"><saml:AuthnContext><saml:AuthnContextClassRef>` +
		`urn:oasis:names:tc:SAML:2.0:ac:classes:PasswordProtectedTransport</saml:AuthnContextClassRef></saml:AuthnContext>` +
		`</saml:AuthnStatement></saml:Assertion>`
	if !a.unsigned {
		signer := idp
		if a.signer != nil {
			signer = a.signer
		}
		assertion = signer.sign(t, assertion)
	}
	envelope := `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ` +
		`ID="` + g7aRandomID(t) + `" InResponseTo="` + a.requestID + `" Version="2.0" IssueInstant="` + ts +
		`" Destination="` + g7aACSURL + `"><saml:Issuer>` + g7aIdPEntity + `</saml:Issuer>` +
		`<samlp:Status><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:Success"/></samlp:Status>` +
		assertion + `</samlp:Response>`
	return base64.StdEncoding.EncodeToString([]byte(envelope))
}

// sign returns the assertion with an enveloped signature by idp's key.
func (idp *g7aIdP) sign(t *testing.T, assertion string) string {
	t.Helper()
	doc := etree.NewDocument()
	if err := doc.ReadFromString(assertion); err != nil {
		t.Fatalf("parse assertion: %v", err)
	}
	ctx, err := dsig.NewSigningContext(idp.key, [][]byte{idp.cert})
	if err != nil {
		t.Fatalf("signing context: %v", err)
	}
	ctx.Canonicalizer = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")
	signed, err := ctx.SignEnveloped(doc.Root())
	if err != nil {
		t.Fatalf("sign assertion: %v", err)
	}
	out := etree.NewDocument()
	out.SetRoot(signed)
	text, err := out.WriteToString()
	if err != nil {
		t.Fatalf("serialize signed assertion: %v", err)
	}
	return text
}

// xmlEscape escapes s for XML character data.
func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// g7aLoginRedirect is what the IdP learns from a login redirect: the
// AuthnRequest ID (the InResponseTo an answer must carry) and the
// RelayState the browser posts back to the ACS.
type g7aLoginRedirect struct {
	requestID  string
	relayState string
}

// parseG7aLogin decodes a login Location: the HTTP-Redirect binding's
// deflated, base64 SAMLRequest and its RelayState. It fails the test (and
// names no value) when the Location is not an IdP redirect.
func parseG7aLogin(t *testing.T, location string) g7aLoginRedirect {
	t.Helper()
	u, err := url.Parse(location)
	if err != nil || u.Scheme+"://"+u.Host+u.Path != g7aIdPSSO {
		t.Fatalf("login Location is not the IdP SSO redirect (parse err %v)", err)
	}
	raw, err := base64.StdEncoding.DecodeString(u.Query().Get("SAMLRequest"))
	if err != nil {
		t.Fatalf("decode SAMLRequest: %v", err)
	}
	inflated, err := io.ReadAll(flate.NewReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatalf("inflate SAMLRequest: %v", err)
	}
	var request struct {
		ID string `xml:"ID,attr"`
	}
	if err := xml.Unmarshal(inflated, &request); err != nil || request.ID == "" {
		t.Fatalf("parse AuthnRequest: %v (id present %v)", err, request.ID != "")
	}
	relay := u.Query().Get("RelayState")
	if relay == "" {
		t.Fatal("login Location carries no RelayState")
	}
	return g7aLoginRedirect{requestID: request.ID, relayState: relay}
}

// acsForm is the form body the browser posts to the ACS.
func acsForm(relayState, samlResponse string) string {
	return url.Values{"RelayState": {relayState}, "SAMLResponse": {samlResponse}}.Encode()
}
