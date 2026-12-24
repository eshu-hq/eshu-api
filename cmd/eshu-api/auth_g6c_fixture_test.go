// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// g6cPaths are the G6c spellings the differential drives: the three exact
// routes over every seeded config shape (active with two revisions, no-key
// envelope, draft without a revision, tombstoned, the other tenant's, and
// an unknown id), plus each pattern's trailing-slash twin.
var g6cPaths = []string{
	"/api/v0/auth/admin/provider-configs",
	"/api/v0/auth/admin/provider-configs/",
	"/api/v0/auth/admin/provider-configs/pc-act",
	"/api/v0/auth/admin/provider-configs/pc-act/",
	"/api/v0/auth/admin/provider-configs/pc-act-nokey",
	"/api/v0/auth/admin/provider-configs/pc-act-draft",
	"/api/v0/auth/admin/provider-configs/pc-act-tomb",
	"/api/v0/auth/admin/provider-configs/pc-xtn",
	"/api/v0/auth/admin/provider-configs/pc-unknown",
	"/api/v0/auth/admin/provider-configs/pc-act/revisions",
	"/api/v0/auth/admin/provider-configs/pc-act/revisions/",
	"/api/v0/auth/admin/provider-configs/pc-act-draft/revisions",
	"/api/v0/auth/admin/provider-configs/pc-xtn/revisions",
}

// g6cCases is every credential class the ruling names (shared key,
// tenant-admin cookie, non-admin cookie, scoped token, none, cross-tenant)
// plus the denial shapes around them.
func g6cCases() []g2Case {
	return []g2Case{
		{name: "no_credential", apply: func(*http.Request) {}},
		{name: "no_credential_envelope", apply: func(r *http.Request) { r.Header.Set("Accept", api.EnvelopeMIME) }},
		{name: "shared_key", apply: bearer(g2FixtureKey)},
		{name: "shared_key_with_tenant", query: "?tenant_id=t-active&workspace_id=w-1", apply: bearer(g2FixtureKey)},
		{name: "cookie_tenant_admin", apply: cookie("__Host-eshu_session", g2CookieValid)},
		{name: "cookie_tenant_admin_probe_other", query: "?tenant_id=t-xtn", apply: cookie("__Host-eshu_session", g2CookieValid)},
		{name: "cookie_non_admin", apply: cookie("__Host-eshu_session", g2CookieNarrow)},
		{name: "cookie_cross_tenant_admin", apply: cookie("__Host-eshu_session", g6cCookieOther)},
		{name: "cookie_cross_tenant_probe", query: "?tenant_id=t-active", apply: cookie("__Host-eshu_session", g6cCookieOther)},
		{name: "cookie_expired", apply: cookie("__Host-eshu_session", g2CookieExpired)},
		{name: "cookie_revoked", apply: cookie("__Host-eshu_session", g2CookieRevoked)},
		{name: "cookie_junk", apply: cookie("__Host-eshu_session", "g6c-not-a-session")},
		{name: "scoped_token_valid", apply: bearer(g2TokenValid)},
		{name: "scoped_token_expired", apply: bearer(g2TokenExpired)},
		{name: "bearer_junk", apply: bearer("esk_g6c_unknown")},
	}
}

// g6cTenantAdmin is the tenant-admin cookie class.
var g6cTenantAdmin = g2Case{name: "cookie_tenant_admin", apply: cookie("__Host-eshu_session", g2CookieValid)}

// TestFixture_AuthG6cDifferential drives every credential class on every
// G6c spelling through the dest boot and the owner-backed reference mux on
// the same database and requires identical status, observable headers,
// body, and governance audit rows. The success legs must succeed, so a
// harness that denies everything cannot pass. Cross-tenant non-disclosure
// rides the same run: no t-xtn identifier reaches a t-active admin and no
// t-active identifier reaches a t-xtn admin, whatever the query names. The
// dest core origin counts calls: the reads never reach it, and the
// flag-off control fails closed locally with 503 backend_unavailable
// (unconfigured) and zero core contact.
func TestFixture_AuthG6cDifferential(t *testing.T) {
	f := newG6cFixture(t)
	core, calls := failingCore(t)
	env := g6cFixtureEnv(t, f)
	dest, _, _ := g6cDest(t, core.URL, env)
	ref := g2Reference(t, f.owner, env)
	successes := map[string]bool{}
	for _, path := range g6cPaths {
		for _, c := range g6cCases() {
			want := g3Do(t, ref, f.owner, path, c)
			got := g3Do(t, dest, f.owner, path, c)
			if d := diffG2(got, want); d != "" {
				t.Errorf("GET %s [%s]: %s", path, c.name, d)
			}
			if got.status == http.StatusOK {
				successes[path+" "+c.name] = true
			}
			switch {
			case strings.HasPrefix(c.name, "cookie_cross_tenant") && got.status == http.StatusOK:
				for _, mark := range []string{"pc-act", "t-active", "kid-act", "kid-old-act"} {
					if strings.Contains(got.body, mark) {
						t.Errorf("t-xtn admin GET %s%s discloses %q", path, c.query, mark)
					}
				}
			case strings.HasPrefix(c.name, "cookie_tenant_admin") && got.status == http.StatusOK:
				if strings.Contains(got.body, authG6cOtherMarker) {
					t.Errorf("t-active admin GET %s%s discloses a %q row", path, c.query, authG6cOtherMarker)
				}
			}
		}
	}
	for _, leg := range []string{
		"/api/v0/auth/admin/provider-configs cookie_tenant_admin",
		"/api/v0/auth/admin/provider-configs cookie_cross_tenant_admin",
		"/api/v0/auth/admin/provider-configs/pc-act cookie_tenant_admin",
		"/api/v0/auth/admin/provider-configs/pc-act/revisions cookie_tenant_admin",
	} {
		if !successes[leg] {
			t.Errorf("success leg %s never answered 200; the fixture is not exercising the library", leg)
		}
	}
	for _, leg := range []string{"/api/v0/auth/admin/provider-configs/pc-xtn cookie_tenant_admin", "/api/v0/auth/admin/provider-configs/pc-act-tomb cookie_tenant_admin"} {
		if successes[leg] {
			t.Errorf("GET %s answered 200; another tenant's or a tombstoned config must not be found", leg)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the G6c reads, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offAns := g3Do(t, off.Handler(""), f.owner, "/api/v0/auth/admin/provider-configs", g2Case{name: "control", apply: bearer(g2FixtureKey)})
	assertAuthFlagOffFailClosed(t, offAns.status, offAns.body, core, calls)
}

// TestFixture_AuthG6cNoAuditRows pins ruling section 7: the G6c wiring
// appends no governance audit row. The 200 answers of the tenant-admin
// classes append nothing on the dest or the reference, and every row a
// denial leg appends is the chain's own read-authorization row, equal on
// both sides (TestFixture_AuthG6cDifferential), never a wiring row.
func TestFixture_AuthG6cNoAuditRows(t *testing.T) {
	f := newG6cFixture(t)
	core, _ := failingCore(t)
	env := g6cFixtureEnv(t, f)
	dest, _, _ := g6cDest(t, core.URL, env)
	ok := 0
	for _, path := range g6cPaths {
		for _, c := range g6cCases() {
			got := g3Do(t, dest, f.owner, path, c)
			if got.status == http.StatusOK {
				ok++
				if len(got.audit) != 0 {
					t.Errorf("GET %s [%s] = 200 appended audit rows %v, want none", path, c.name, got.audit)
				}
			}
			for _, row := range got.audit {
				if eventType, _, _ := strings.Cut(row, "|"); eventType != "read_authorization" {
					t.Errorf("GET %s [%s] appended a %q row %q; only the chain's read_authorization rows may append", path, c.name, eventType, row)
				}
			}
		}
	}
	if ok == 0 {
		t.Fatal("no G6c read answered 200; the no-audit claim was not exercised")
	}
	var total int
	if err := f.owner.QueryRow("SELECT count(*) FROM governance_audit_events").Scan(&total); err != nil {
		t.Fatalf("count audit rows: %v", err)
	}
	if total != 0 {
		t.Fatalf("governance_audit_events holds %d rows after the run, want 0 (every appended row is read and cleared)", total)
	}
}

// TestFixture_AuthG6cSealedSecretNeverInResponse pins the ciphertext
// boundary: for the tenant admin, every provider-config answer equals the
// reference, carries has_secret, the secret_fingerprint derived from the
// seeded envelope (first 8 hex of its SHA-256), and the envelope's key_id,
// and never any byte of the envelope itself (the ciphertext canary, its
// nonce, or its ESK1 prefix). The no-key envelope answers has_secret with
// no key_id; the draft config answers has_secret false.
func TestFixture_AuthG6cSealedSecretNeverInResponse(t *testing.T) {
	f := newG6cFixture(t)
	core, _ := failingCore(t)
	env := g6cFixtureEnv(t, f)
	dest, _, _ := g6cDest(t, core.URL, env)
	ref := g2Reference(t, f.owner, env)
	active := g6cEnvelope("kid-act", "act-2")
	nokey := "not-an-envelope-" + g6cSealedCanary + "-act"
	want := map[string]map[string]any{
		"pc-act":       {"has_secret": true, "secret_fingerprint": g6cFingerprint(active), "key_id": "kid-act"},
		"pc-act-nokey": {"has_secret": true, "secret_fingerprint": g6cFingerprint(nokey), "key_id": nil},
		"pc-act-draft": {"has_secret": false, "secret_fingerprint": nil, "key_id": nil},
	}
	check := func(where string, row map[string]any) {
		w, ok := want[row["provider_config_id"].(string)]
		if !ok {
			t.Errorf("%s: unexpected provider config %v", where, row["provider_config_id"])
			return
		}
		for key, value := range w {
			if got, present := row[key]; (value == nil && present) || (value != nil && got != value) {
				t.Errorf("%s %v: %s = %v (present %v), want %v", where, row["provider_config_id"], key, got, present, value)
			}
		}
	}
	for _, path := range []string{
		"/api/v0/auth/admin/provider-configs",
		"/api/v0/auth/admin/provider-configs/pc-act",
		"/api/v0/auth/admin/provider-configs/pc-act-nokey",
		"/api/v0/auth/admin/provider-configs/pc-act-draft",
		"/api/v0/auth/admin/provider-configs/pc-act/revisions",
	} {
		got := g3Do(t, dest, f.owner, path, g6cTenantAdmin)
		if d := diffG2(got, g3Do(t, ref, f.owner, path, g6cTenantAdmin)); d != "" {
			t.Errorf("GET %s: %s", path, d)
		}
		if got.status != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, got.status)
		}
		for _, leak := range []string{g6cSealedCanary, "nonce-act", "ESK1."} {
			if strings.Contains(got.body, leak) {
				t.Errorf("GET %s: the response carries envelope bytes (%d-byte marker)", path, len(leak))
			}
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(got.body), &doc); err != nil {
			t.Fatalf("GET %s: body is not JSON (%d bytes)", path, len(got.body))
		}
		switch {
		case strings.HasSuffix(path, "/revisions"):
			revisions, _ := doc["revisions"].([]any)
			if len(revisions) != 2 {
				t.Errorf("GET %s: %d revisions, want 2", path, len(revisions))
			}
			for _, r := range revisions {
				row, _ := r.(map[string]any)
				if row["has_secret"] != true || len(row) > 6 {
					t.Errorf("GET %s: revision row keys %d has_secret %v, want metadata only with has_secret", path, len(row), row["has_secret"])
				}
			}
		case strings.HasSuffix(path, "/provider-configs"):
			items, _ := doc["provider_configs"].([]any)
			if len(items) != len(want) {
				t.Errorf("GET %s: %d configs, want %d (tombstoned and other-tenant rows excluded)", path, len(items), len(want))
			}
			for _, item := range items {
				row, _ := item.(map[string]any)
				check(path, row)
			}
		default:
			check(path, doc)
		}
	}
}

// TestFixture_AuthG6cStoreDown points every dest pool and the reference at
// the same dead port (127.0.0.1:1, connection refused), so the comparison
// is like for like: every credential class answers the same on the dest
// and the reference, never 200, and the dest never falls back to core. A
// second leg takes down only the provider_read pool: the chain still
// resolves, the tenant admin gets the library's own store-failure 5xx,
// never a 200 and never the relay, and no answer leaks the pool address or
// the role name.
func TestFixture_AuthG6cStoreDown(t *testing.T) {
	f := newG6cFixture(t)
	core, calls := failingCore(t)
	live := hostPort(t, f.sessionDSN)
	deadHost := func(dsn string) string {
		if hostPort(t, dsn) != live {
			t.Fatalf("fixture DSNs do not share one host")
		}
		dead := strings.Replace(dsn, "@"+live+"/", "@127.0.0.1:1/", 1)
		if dead == dsn {
			t.Fatalf("fixture DSN carries no user@host to rewrite")
		}
		return dead
	}
	env := g6cFixtureEnv(t, f)
	for _, k := range []string{"ESHU_API_AUTH_WRITE_DSN", "ESHU_API_AUDIT_WRITE_DSN"} {
		env[k] = deadHost(env[k])
	}
	dest, _, _ := g6cDest(t, core.URL, env)
	refDB, err := sql.Open("pgx", deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("open dead reference: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, path := range g6cPaths[:3] {
		for _, c := range g6cCases() {
			want := g3Do(t, ref, f.owner, path, c)
			got := g3Do(t, dest, f.owner, path, c)
			if d := diffG2(got, want); d != "" {
				t.Errorf("store down GET %s [%s]: %s", path, c.name, d)
			}
			if got.status == http.StatusOK {
				t.Errorf("store down GET %s [%s] = 200, want a denial", path, c.name)
			}
		}
	}

	partial := g6cFixtureEnv(t, f)
	partial["ESHU_API_AUTH_WRITE_DSN"] = deadHost(partial["ESHU_API_AUTH_WRITE_DSN"])
	half, _, _ := g6cDest(t, core.URL, partial)
	for _, path := range []string{g6cPaths[0], g6cPaths[2], g6cPaths[9]} {
		for _, c := range []g2Case{g6cTenantAdmin, {name: "shared_key", apply: bearer(g2FixtureKey)}, {name: "scoped_token_valid", apply: bearer(g2TokenValid)}} {
			got := g3Do(t, half, f.owner, path, c)
			if got.status == http.StatusOK {
				t.Errorf("provider_read down GET %s [%s] = 200, want a store failure or a denial", path, c.name)
			}
			// Under the cohesive pools (#889) AuthWrite serves both
			// session resolution and the provider reads, so a dead
			// AuthWrite also fails the chain: the cookie leg answers
			// 401 (session undecidable) or the library's 5xx.
			if c.name == g6cTenantAdmin.name && got.status != http.StatusUnauthorized && got.status < http.StatusInternalServerError {
				t.Errorf("provider_read down GET %s [%s] = %d %q, want 401 or the library's store-failure 5xx", path, c.name, got.status, got.body)
			}
			if strings.Contains(got.body, "127.0.0.1") || strings.Contains(got.body, f.providerReadRole) {
				t.Errorf("provider_read down GET %s [%s] leaks the pool address or role", path, c.name)
			}
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with a store down, want 0", n)
	}
}
