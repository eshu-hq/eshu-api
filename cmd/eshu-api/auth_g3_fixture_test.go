// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// g3Paths are the nine G3 reads.
var g3Paths = []string{
	"/api/v0/auth/admin/api-tokens", "/api/v0/auth/admin/idp-group-mappings",
	"/api/v0/auth/admin/idp-providers", "/api/v0/auth/admin/role-assignments",
	"/api/v0/auth/admin/roles", "/api/v0/auth/local/invitations",
	"/api/v0/auth/admin/audit/events", "/api/v0/auth/admin/audit/summary",
	"/api/v0/auth/admin/sign-in-policy",
}

// g3ProviderConfigPaths are the three reads G3 never serves (G6c).
var g3ProviderConfigPaths = []string{
	"/api/v0/auth/admin/provider-configs",
	"/api/v0/auth/admin/provider-configs/pc-act",
	"/api/v0/auth/admin/provider-configs/pc-act/revisions",
}

// g3Cases is every credential class the ruling names (shared key,
// tenant-admin cookie, non-admin cookie, scoped token, none, cross-tenant)
// plus the denial shapes around them.
func g3Cases() []g2Case {
	return []g2Case{
		{name: "no_credential", apply: func(*http.Request) {}},
		{name: "no_credential_envelope", apply: func(r *http.Request) { r.Header.Set("Accept", api.EnvelopeMIME) }},
		{name: "shared_key", apply: bearer(g2FixtureKey)},
		{name: "shared_key_with_tenant", query: "?tenant_id=t-active&workspace_id=w-1", apply: bearer(g2FixtureKey)},
		{name: "shared_key_audit_filtered", query: "?limit=1&decision=denied", apply: bearer(g2FixtureKey)},
		{name: "cookie_tenant_admin", apply: cookie("__Host-eshu_session", g2CookieValid)},
		{name: "cookie_tenant_admin_paged", query: "?limit=1", apply: cookie("__Host-eshu_session", g2CookieValid)},
		{name: "cookie_non_admin", apply: cookie("__Host-eshu_session", g2CookieNarrow)},
		{name: "cookie_cross_tenant_admin", apply: cookie("__Host-eshu_session", g3CookieOther)},
		{name: "cookie_cross_tenant_probe", query: "?tenant_id=t-active", apply: cookie("__Host-eshu_session", g3CookieOther)},
		{name: "cookie_expired", apply: cookie("__Host-eshu_session", g2CookieExpired)},
		{name: "cookie_junk", apply: cookie("__Host-eshu_session", "g3-not-a-session")},
		{name: "scoped_token_valid", apply: bearer(g2TokenValid)},
		{name: "scoped_token_expired", apply: bearer(g2TokenExpired)},
		{name: "bearer_junk", apply: bearer("esk_g3_unknown")},
	}
}

// g3Do runs one request and returns its comparable answer with the audit
// rows it appended, then deletes those rows, so the next request (the
// other side of the pair) reads the same audit table. Seeded rows carry
// the event_id prefix "ev-"; the library mints every other id.
func g3Do(t *testing.T, h http.Handler, owner *sql.DB, path string, c g2Case) g2Answer {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path+c.query, nil)
	req.Header.Set("X-Correlation-ID", "corr-g3-fixture")
	c.apply(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	a := g2Answer{status: rec.Code, headers: map[string][]string{}, body: rec.Body.String()}
	for _, k := range g2Headers {
		if v := rec.Header().Values(k); len(v) > 0 {
			a.headers[k] = v
		}
	}
	a.audit = g3AppendedAudit(t, owner)
	return a
}

// g3AppendedAudit returns the identity-free fields of the rows appended
// since the seed, in append order, and deletes them.
func g3AppendedAudit(t *testing.T, owner *sql.DB) []string {
	t.Helper()
	ctx := context.Background()
	rows, err := owner.QueryContext(ctx, `SELECT event_type, actor_class, scope_class, decision, reason_code,
COALESCE(tenant_id, ''), COALESCE(workspace_id, ''), COALESCE(correlation_id, '')
FROM governance_audit_events WHERE event_id NOT LIKE 'ev-%' ORDER BY persisted_at, event_id`)
	if err != nil {
		t.Fatalf("read audit rows: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		f := make([]string, 8)
		if err := rows.Scan(&f[0], &f[1], &f[2], &f[3], &f[4], &f[5], &f[6], &f[7]); err != nil {
			t.Fatalf("scan audit row: %v", err)
		}
		out = append(out, strings.Join(f, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("audit rows: %v", err)
	}
	mustExec(t, owner, "DELETE FROM governance_audit_events WHERE event_id NOT LIKE 'ev-%'")
	return out
}

// TestFixture_AuthG3Differential drives every credential class on every
// G3 spelling through the dest boot and the owner-backed reference mux on
// the same database and requires identical status, observable headers,
// body, and governance audit rows. The success legs must succeed, so a
// harness that denies everything cannot pass. The dest core origin counts
// calls: neither the nine reads nor the three provider-config reads (G6c,
// unmounted here) reach it, and the flag-off control fails closed locally
// with 503 backend_unavailable (unconfigured) and zero core contact.
func TestFixture_AuthG3Differential(t *testing.T) {
	f := newG3Fixture(t)
	core, calls := failingCore(t)
	env := g3FixtureEnv(t, f)
	dest, lib, _ := g3Dest(t, core.URL, env)
	ref := g2Reference(t, f.owner, env)
	successes := map[string]bool{}
	destAppends := 0
	for _, path := range g3Paths {
		for _, spelled := range []string{path, path + "/"} {
			for _, c := range g3Cases() {
				want := g3Do(t, ref, f.owner, spelled, c)
				got := g3Do(t, dest, f.owner, spelled, c)
				if d := diffG2(got, want); d != "" {
					t.Errorf("GET %s [%s]: %s", spelled, c.name, d)
				}
				if got.status == http.StatusOK {
					successes[spelled+" "+c.name] = true
				}
				destAppends += len(got.audit)
			}
		}
	}
	for _, path := range g3Paths {
		for _, leg := range []string{"cookie_tenant_admin", "cookie_cross_tenant_admin"} {
			if !successes[path+" "+leg] {
				t.Errorf("success leg %s [%s] never answered 200; the fixture is not exercising the library", path, leg)
			}
		}
	}
	for _, path := range []string{"/api/v0/auth/admin/audit/events", "/api/v0/auth/admin/audit/summary"} {
		if !successes[path+" shared_key"] {
			t.Errorf("success leg %s [shared_key] never answered 200", path)
		}
	}
	if destAppends == 0 {
		t.Fatal("the dest appended no audit rows; the denial legs are not exercising the appender")
	}
	if n := auditCounter(t, lib, "ok"); n < float64(destAppends) {
		t.Errorf("audit counter result=ok = %v, want >= %d appended rows", n, destAppends)
	}
	if n := auditCounter(t, lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v on a live store, want 0", n)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the G3 reads, want 0", n)
	}
	// The three provider-config reads select sealed_secret: they belong to
	// the G6c class (eshu-hq/eshu-api#600), not G3. Under the cohesive
	// pools (#889) provider_read is the AuthWrite pool, so G6c mounts
	// whenever AuthWrite is configured; the shared key without a tenant
	// scope is denied 403 by the chain before any store read, never
	// reaches core, and appends no audit row.
	for _, path := range g3ProviderConfigPaths {
		got := g3Do(t, dest, f.owner, path, g2Case{name: "shared_key", apply: bearer(g2FixtureKey)})
		if got.status != http.StatusForbidden || !strings.Contains(got.body, "admin tenant scope is required") ||
			len(got.audit) != 0 {
			t.Errorf("GET %s [shared_key] = %d %q audit %v, want the chain 403 tenant-scope denial and no audit row", path, got.status, got.body, got.audit)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("the provider-config reads reached core %d times, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offAns := g3Do(t, off.Handler(""), f.owner, "/api/v0/auth/admin/roles", g2Case{name: "control", apply: bearer(g2FixtureKey)})
	assertAuthFlagOffFailClosed(t, offAns.status, offAns.body, core, calls)
}

// TestFixture_AuthG3StoreDown points every dest pool and the reference at
// the same dead port (127.0.0.1:1, connection refused), so the comparison
// is like for like: every credential class answers the same on the dest
// and the reference, never 200 for a credential, and the dest never falls
// back to core. A second leg takes down only the admin_read pool: the
// chain still resolves, and the library's own store-failure answer (a 5xx,
// or its retryable 503 for a scoped-token request) reaches the client,
// never a 200 and never the relay.
func TestFixture_AuthG3StoreDown(t *testing.T) {
	f := newG3Fixture(t)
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
	env := g3FixtureEnv(t, f)
	for _, k := range []string{"ESHU_API_AUTH_WRITE_DSN", "ESHU_API_AUDIT_WRITE_DSN"} {
		env[k] = deadHost(env[k])
	}
	dest, _, _ := g3Dest(t, core.URL, env)
	refDB, err := sql.Open("pgx", deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("open dead reference: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, path := range g3Paths {
		for _, c := range g3Cases() {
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

	partial := g3FixtureEnv(t, f)
	partial["ESHU_API_AUTH_WRITE_DSN"] = deadHost(partial["ESHU_API_AUTH_WRITE_DSN"])
	half, _, _ := g3Dest(t, core.URL, partial)
	for _, path := range g3Paths {
		for _, c := range []g2Case{
			{name: "cookie_tenant_admin", apply: cookie("__Host-eshu_session", g2CookieValid)},
			{name: "shared_key", apply: bearer(g2FixtureKey)},
			{name: "scoped_token_valid", apply: bearer(g2TokenValid)},
		} {
			got := g3Do(t, half, f.owner, path, c)
			if got.status == http.StatusOK {
				t.Errorf("admin_read down GET %s [%s] = 200 %q, want a store failure or a denial", path, c.name, got.body)
			}
			// Under the cohesive pools (#889) AuthWrite serves both
			// session resolution and the admin reads, so a dead AuthWrite
			// also fails the chain: the cookie leg answers 401 (session
			// undecidable) or the library's store-failure 5xx.
			if c.name == "cookie_tenant_admin" && got.status != http.StatusUnauthorized && got.status < http.StatusInternalServerError {
				t.Errorf("admin_read down GET %s [%s] = %d %q, want 401 or the library's store-failure 5xx", path, c.name, got.status, got.body)
			}
			if strings.Contains(got.body, "127.0.0.1") || strings.Contains(got.body, f.adminReadRole) {
				t.Errorf("admin_read down GET %s [%s] leaks the pool address or role: %q", path, c.name, got.body)
			}
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with a store down, want 0", n)
	}
}
