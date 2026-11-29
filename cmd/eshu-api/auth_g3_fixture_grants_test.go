// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// authG3GrantLine parses one census GRANT of authG3AdminReadGrants.
var authG3GrantLine = regexp.MustCompile(`GRANT SELECT \(([^)]*)\)\s+ON (\w+) TO`)

// TestFixture_AuthG3NegativeGrants pins least privilege on the admin_read
// role: every census column is readable (so the grant text is live), and
// every statement outside it is refused with 42501: each census secret
// column (sealed_secret included), a non-census column of a census table,
// a non-census table, and every write. The role is a member of no role.
func TestFixture_AuthG3NegativeGrants(t *testing.T) {
	f := newG3Fixture(t)
	db, err := sql.Open("pgx", f.adminReadDSN)
	if err != nil {
		t.Fatalf("open admin_read role: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	grants := authG3GrantLine.FindAllStringSubmatch(authG3AdminReadGrants, -1)
	if len(grants) != 9 {
		t.Fatalf("census grant lines = %d, want 9 tables", len(grants))
	}
	for _, g := range grants {
		cols := strings.Join(strings.Fields(g[1]), " ")
		if _, err := db.ExecContext(ctx, fmt.Sprintf("SELECT %s FROM %s LIMIT 1", cols, g[2])); err != nil {
			t.Errorf("census read of %s (%s) = %v, want allowed", g[2], cols, err)
		}
	}
	refused := []string{
		"SELECT * FROM identity_provider_config_revisions",
		"SELECT policy_revision_hash FROM identity_invitations",
		"SELECT persisted_at FROM governance_audit_events",
		"SELECT role_key_hash FROM identity_roles",
		"SELECT tenant_id FROM tenants",
		"SELECT tenant_id FROM browser_sessions",
		"SELECT * FROM identity_local_credentials",
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		"INSERT INTO identity_invitations (invite_id) VALUES ('x')",
		"UPDATE identity_roles SET status = 'disabled'",
		"UPDATE identity_sign_in_policies SET require_sso = true",
		"UPDATE identity_token_metadata SET status = 'revoked'",
		"DELETE FROM identity_membership_roles",
		"DELETE FROM governance_audit_events",
		"TRUNCATE identity_provider_group_role_mappings",
	}
	for table, cols := range authG3SecretColumns {
		for _, col := range cols {
			refused = append(refused, fmt.Sprintf("SELECT %s FROM %s", col, table))
		}
	}
	for _, stmt := range refused {
		_, err := db.ExecContext(ctx, stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%q = %v, want permission denied (42501)", stmt, err)
		}
	}
	var memberships int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member
WHERE r.rolname = $1`, f.adminReadRole).Scan(&memberships); err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("admin_read role is a member of %d roles, want none", memberships)
	}
}

// TestFixture_AuthG3CrossTenantNonDisclosure pins tenant isolation on the
// dest: a tenant admin of t-active never sees a t-xtn row on any G3 read,
// a tenant admin of t-xtn never sees a t-active row, even when it names
// t-active in the query, and both legs answer 200 with their own rows.
func TestFixture_AuthG3CrossTenantNonDisclosure(t *testing.T) {
	f := newG3Fixture(t)
	core, calls := failingCore(t)
	dest, _, _ := g3Dest(t, core.URL, g3FixtureEnv(t, f))
	active := cookie("__Host-eshu_session", g2CookieValid)
	other := cookie("__Host-eshu_session", g3CookieOther)
	activeMarks := []string{"t-active", "inv-act", "pc-act", "r-reader", "tok-0", "corr-act"}
	own := map[string][2]string{
		"/api/v0/auth/local/invitations":    {"inv-act", "inv-" + authG3OtherMarker},
		"/api/v0/auth/admin/idp-providers":  {"pc-act", "pc-" + authG3OtherMarker},
		"/api/v0/auth/admin/roles":          {"r-reader", "r-xtn-admin"},
		"/api/v0/auth/admin/api-tokens":     {"tok-0", "tok-xtn"},
		"/api/v0/auth/admin/sign-in-policy": {`"require_mfa_for_all_users":false`, `"require_mfa_for_all_users":true`},
	}
	for _, path := range g3Paths {
		a := g3Do(t, dest, f.owner, path, g2Case{name: "active", apply: active})
		if a.status != http.StatusOK || strings.Contains(a.body, authG3OtherMarker) {
			t.Errorf("t-active admin GET %s = %d %q, want 200 with no %q row", path, a.status, a.body, authG3OtherMarker)
		}
		for _, query := range []string{"", "?tenant_id=t-active&workspace_id=w-1"} {
			o := g3Do(t, dest, f.owner, path, g2Case{name: "other", query: query, apply: other})
			if o.status != http.StatusOK {
				t.Errorf("t-xtn admin GET %s%s = %d %q, want 200", path, query, o.status, o.body)
			}
			for _, mark := range activeMarks {
				if strings.Contains(o.body, mark) {
					t.Errorf("t-xtn admin GET %s%s discloses %q: %s", path, query, mark, o.body)
				}
			}
			if want, ok := own[path]; ok && !strings.Contains(o.body, want[1]) {
				t.Errorf("t-xtn admin GET %s%s lacks its own row %q: %s", path, query, want[1], o.body)
			}
		}
		if want, ok := own[path]; ok && !strings.Contains(a.body, want[0]) {
			t.Errorf("t-active admin GET %s lacks its own row %q: %s", path, want[0], a.body)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// TestFixture_AuthG3AuditSummaryUnderRealRoles pins the audit summary pool
// trap. The shared-operator summary (#174) reads through the wiring's
// GovernanceAudit store: on the G3 mux that is a store over the admin_read
// pool, whose census grants cover the summary SQL, so the shared key and a
// tenant admin both get 200 equal to the owner-backed reference. The
// control wires the G2 shape instead (the audit-pool store, whose role
// holds only INSERT and SELECT(event_id)) and the same shared-key summary
// is refused, so the trap the G3 wiring avoids is real.
func TestFixture_AuthG3AuditSummaryUnderRealRoles(t *testing.T) {
	f := newG3Fixture(t)
	core, calls := failingCore(t)
	env := g3FixtureEnv(t, f)
	dest, lib, pools := g3Dest(t, core.URL, env)
	ref := g2Reference(t, f.owner, env)
	const path = "/api/v0/auth/admin/audit/summary"
	for _, c := range []g2Case{
		{name: "shared_key", apply: bearer(g2FixtureKey)},
		{name: "cookie_tenant_admin", apply: cookie("__Host-eshu_session", g2CookieValid)},
		{name: "cookie_cross_tenant_admin", apply: cookie("__Host-eshu_session", g3CookieOther)},
	} {
		want := g3Do(t, ref, f.owner, path, c)
		got := g3Do(t, dest, f.owner, path, c)
		if got.status != http.StatusOK || want.status != http.StatusOK {
			t.Fatalf("GET %s [%s] = dest %d %q, reference %d %q; want 200 on both", path, c.name, got.status, got.body, want.status, want.body)
		}
		if d := diffG2(got, want); d != "" {
			t.Errorf("GET %s [%s]: %s", path, c.name, d)
		}
	}
	adminRead, _ := pools.DB(authwrite.AdminRead)
	audit, _ := pools.DB(authwrite.Audit)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	trap, _, err := buildAuthLibraryMux(lib, authLibraryInputs{
		getenv: bootEnv(env), apiKey: g2FixtureKey, cookieSecure: coreserve.CookieSecureAuto,
		bootstrapMode: "generated", pools: pools, log: log,
	}, lib.chain, authMuxClass{wave: "trap", db: adminRead, audit: coreserve.NewGovernanceAuditStore(audit, nil, log)})
	if err != nil {
		t.Fatalf("build the audit-pool control mux: %v", err)
	}
	if got := g3Do(t, trap, f.owner, path, g2Case{name: "shared_key", apply: bearer(g2FixtureKey)}); got.status == http.StatusOK {
		t.Fatalf("control: the audit-pool store answered the shared-key summary 200 %q; the trap is not real", got.body)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
