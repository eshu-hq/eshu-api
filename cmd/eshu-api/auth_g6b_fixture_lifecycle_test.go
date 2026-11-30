// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// g6bWrite is the decoded write result of a G6b 200.
type g6bWrite struct {
	ProviderConfigID string `json:"provider_config_id"`
	RevisionID       string `json:"revision_id"`
	Status           string `json:"status"`
	Changed          bool   `json:"changed"`
}

// g6bMustWrite runs c on h and requires a 200 write result.
func g6bMustWrite(t *testing.T, h http.Handler, what string, c g4Case) g6bWrite {
	t.Helper()
	rec := g4Raw(h, c)
	var w g6bWrite
	if err := json.Unmarshal(rec.Body.Bytes(), &w); err != nil || rec.Code != http.StatusOK || w.ProviderConfigID == "" {
		t.Fatalf("%s = %d (decode err %v), want 200 with a write result", what, rec.Code, err)
	}
	return w
}

// TestFixture_AuthG6bReadYourWrites pins read-your-writes across two dest
// replicas and across the pools of one boot (every auth library pool is
// primary-pinned): a config created with a minted id on replica A is
// updated by the very next request on replica B, reverted to its first
// revision on A, and disabled on B, each answering 200 on the state the
// previous request committed; and after every write the governance audit
// row it appended on the audit pool is already visible to the owner.
func TestFixture_AuthG6bReadYourWrites(t *testing.T) {
	core, calls := failingCore(t)
	f := newG6bFixture(t, testDEK(t))
	a, _, _ := g6bDest(t, core.URL, g6bFixtureEnv(t, f))
	b, _, _ := g6bDest(t, core.URL, g6bFixtureEnv(t, f))
	admin := g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)}
	audits := 0
	audited := func(what string) {
		t.Helper()
		n := g4Scalar(t, f.owner, `SELECT count(*) FROM governance_audit_events`)
		if n <= audits {
			t.Fatalf("%s: no audit row visible right after the write (%d rows before, %d after)", what, audits, n)
		}
		audits = n
	}
	audits = g4Scalar(t, f.owner, `SELECT count(*) FROM governance_audit_events`)

	created := g6bMustWrite(t, a, "create on A", g6bCase("/api/v0/auth/admin/provider-configs",
		g6bOIDCBody("", "cid-g6b-ryw", "g6b-ryw-secret-1"), admin))
	audited("create on A")
	base := "/api/v0/auth/admin/provider-configs/" + created.ProviderConfigID
	updated := g6bMustWrite(t, b, "update on B right after the create", g6bCase(base,
		g6bOIDCBody("", "cid-g6b-ryw-2", "g6b-ryw-secret-2"), admin))
	audited("update on B")
	if updated.RevisionID == created.RevisionID || updated.Status != "draft" {
		t.Fatalf("update on B = revision changed %v, status %q; want a new revision in draft", updated.RevisionID != created.RevisionID, updated.Status)
	}
	reverted := g6bMustWrite(t, a, "revert on A right after the update", g6bCase(base+"/revert", g6bRevertBody(created.RevisionID), admin))
	audited("revert on A")
	if reverted.RevisionID != created.RevisionID {
		t.Fatalf("revert on A did not land on the created revision")
	}
	g6bMustWrite(t, b, "disable on B right after the revert", g6bCase(base+"/disable", `{}`, admin))
	audited("disable on B")
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM identity_provider_configs c JOIN identity_provider_config_revisions r
ON r.provider_config_id = c.provider_config_id AND r.revision_id = c.active_revision_id
WHERE c.provider_config_id = $1 AND c.status = 'draft' AND r.revision_id = $2 AND r.status = 'active'`,
		created.ProviderConfigID, created.RevisionID); n != 1 {
		t.Fatalf("final state: the config is not draft on its reverted first revision")
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// g6bDiscovery is a local OIDC issuer that serves only the discovery
// document (oidc.NewProvider reads nothing else), and counts its hits.
// It is TLS: the pinned coreserve writes refuse non-https issuers at
// create time.
func g6bDiscovery(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL, "authorization_endpoint": srv.URL + "/authorize", "token_endpoint": srv.URL + "/token",
			"jwks_uri": srv.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// g6bProbe runs the owner-backed reference test-connection (#345, the
// only route that opens a sealed provider secret) on h and returns its
// ok flag and detail.
func g6bProbe(t *testing.T, h http.Handler, id string) (bool, string) {
	t.Helper()
	rec := g4Raw(h, g6bCase("/api/v0/auth/admin/provider-configs/"+id+"/test-connection", `{}`,
		g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)}))
	var body struct {
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("reference test-connection = %d (decode err %v), want 200", rec.Code, err)
	}
	return body.OK, body.Detail
}

// TestFixture_AuthG6bSealedSecretRoundTrip proves the dest seals provider
// secrets the way core opens them: a client secret sealed by the dest mux
// on provider_write (create, then an update that seals a new revision
// under its own AAD) opens under the owner-backed reference mux with the
// same DEK (ESHU_AUTH_SECRET_ENC_KEY), through core's own test-connection,
// against a local discovery-only issuer. A reference holding a different
// DEK on the same rows fails to decrypt, so the pass is the DEK and not a
// probe that never opens the envelope.
func TestFixture_AuthG6bSealedSecretRoundTrip(t *testing.T) {
	core, calls := failingCore(t)
	issuer, hits := g6bDiscovery(t)
	f := newG6bFixture(t, testDEK(t))
	env := g6bFixtureEnv(t, f)
	dest, _, _ := g6bDest(t, core.URL, env)
	ref := g2Reference(t, f.owner, env)
	otherEnv := maps.Clone(env)
	otherEnv["ESHU_AUTH_SECRET_ENC_KEY"] = testDEK(t)
	if otherEnv["ESHU_AUTH_SECRET_ENC_KEY"] == f.dek {
		t.Fatal("testDEK returned the same key twice")
	}
	other := g2Reference(t, f.owner, otherEnv)
	admin := g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)}
	body := func(secret string) string {
		return `{"provider_kind":"oidc","issuer":"` + issuer.URL + `","client_id":"cid-g6b-seal","client_secret":"` + secret +
			`","scopes":["openid"],"redirect_url":"https://eshu.g6b.invalid/cb"}`
	}
	created := g6bMustWrite(t, dest, "dest create", g6bCase("/api/v0/auth/admin/provider-configs", body("g6b-seal-secret-1"), admin))
	if ok, detail := g6bProbe(t, ref, created.ProviderConfigID); !ok {
		t.Fatalf("reference open of the dest-sealed create secret: ok=false (%s)", detail)
	}
	if ok, detail := g6bProbe(t, other, created.ProviderConfigID); ok || detail != "stored secret failed to decrypt" {
		t.Fatalf("a reference with another DEK: ok=%v detail %q, want the decrypt failure", ok, detail)
	}
	updated := g6bMustWrite(t, dest, "dest update", g6bCase("/api/v0/auth/admin/provider-configs/"+created.ProviderConfigID,
		body("g6b-seal-secret-2"), admin))
	if updated.RevisionID == created.RevisionID {
		t.Fatal("the update did not seal a new revision")
	}
	if ok, detail := g6bProbe(t, ref, created.ProviderConfigID); !ok {
		t.Fatalf("reference open of the dest-sealed update secret: ok=false (%s)", detail)
	}
	if hits.Load() < 3 {
		t.Fatalf("the issuer saw %d discovery requests, want at least 3 (the probe never reached the open)", hits.Load())
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
