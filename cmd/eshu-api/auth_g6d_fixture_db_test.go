// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
)

// Auth-G6d fixture harness (eshu-hq/eshu-api#603). The TestFixture_AuthG6d*
// suites run only when ESHU_API_AUTH_G6D_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the auth-g6d-fixtures
// job, which fails on any skip.
//
// Each fixture builds the G2 fixture (pinned core DDL, the session and
// audit roles, the G2 seed) on that cluster, adds the G3 seed (a second
// tenant with its own all-scopes admin, and one provider config per
// tenant), the provider_probe login role with the census grants, and the
// G6d provider configs (g6dSeedBodies), created through an owner-backed
// reference mux so each sealed_secret is a real envelope under the
// fixture DEK. Every issuer, metadata_url, and API base the configs name is
// the in-process mock IdP (auth_g6d_fixture_idp_test.go) or the closed
// port 127.0.0.1:1. A differential pairs two such fixtures on the same
// mock IdP and DEK: the dest boot on one database over the real roles, the
// owner-backed reference mux (g2Reference) on the other, and every request
// runs once on each side in the same order.

// authG6dFixtureDSNEnv names the fixture cluster DSN.
const authG6dFixtureDSNEnv = "ESHU_API_AUTH_G6D_PG_DSN"

// authG6dProviderProbeRole is the census role name (G6/G7 ruling section
// 2). The fixture suffixes it per run so reruns and a crashed run's
// leftover never collide.
const authG6dProviderProbeRole = "eshu_api_authlib_provider_probe"

// authG6dProviderProbeGrants is the provider_probe role's grant set: the
// ruling's provider_read SELECT set plus UPDATE (status, updated_at) on
// identity_provider_configs (G6/G7 ruling section 2), proven on
// PostgreSQL 18 by TestFixture_AuthG6d* (docs/decisions/auth-g6d-census.md,
// the single record of these grants). Column level only, no table-level
// privilege, no INSERT, no DELETE. The statements it serves are core
// storage/postgres identity_provider_config_reads.go:29-44 (the enable
// login-readiness detail read) and :92-102 (the connection-test material,
// sealed_secret included), and identity_provider_config_writes_sql.go:96-101
// (the enable row lock, which rides the UPDATE grant) and :137-143 (the
// status flip). It holds nothing on governance_audit_events, the identity
// tables, or browser_sessions. %[1]s is the role. Any change here must
// change the census in the same change.
const authG6dProviderProbeGrants = `
GRANT SELECT (provider_config_id, tenant_id, provider_kind, status, active_revision_id, created_at, updated_at,
  tombstoned_at, display_label, brand_preset) ON identity_provider_configs TO %[1]s;
GRANT SELECT (provider_config_id, revision_id, sealed_secret, configuration) ON identity_provider_config_revisions
  TO %[1]s;
GRANT UPDATE (status, updated_at) ON identity_provider_configs TO %[1]s;
`

// authG6dCensusColumns is the census column privilege count: 14 SELECT
// and 2 UPDATE.
const authG6dCensusColumns = 16

// authG6dCensusGrantLines is the number of column GRANT statements in
// authG6dProviderProbeGrants.
const authG6dCensusGrantLines = 3

// g6dAdmin is the t-active all-scopes admin cookie with its CSRF header.
var g6dAdmin = csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)

// g6dFixture is the G2 fixture plus the G3 seed, the provider_probe role,
// and the G6d configs.
type g6dFixture struct {
	*g2Fixture
	ppRole   string
	ppDSN    string
	dek      string
	idp      *g6dIdP
	authRole string
	authDSN  string
}

// newG6dFixture builds one G6d fixture database on ESHU_API_AUTH_G6D_PG_DSN
// whose configs are sealed with dek (standard base64, 32 bytes) and name
// idp.
func newG6dFixture(t *testing.T, dek string, idp *g6dIdP) *g6dFixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG6dFixtureDSNEnv)
	f := &g6dFixture{
		g2Fixture: g2, dek: dek, idp: idp,
		ppRole: authG6dProviderProbeRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_"),
	}
	f.ppDSN = g6dRole(t, g2, f.ppRole, authG6dProviderProbeGrants)
	// The cohesive AuthWrite login (#889): cumulative grant sets;
	// ppRole above stays the pure census role.
	f.authRole = "eshu_api_auth_" + strings.TrimPrefix(g2.sessRole, "g2sess_")
	f.authDSN = g6dRole(t, g2, f.authRole, authG2SessionGrants+authG3AdminReadGrants+authG4SessionWriteGrants+authG5aIdentityLoginGrants+authG5bIdentityWriteGrants+authG6aAdminWriteGrants+authG6bProviderWriteGrants+authG6cProviderReadGrants+authG6dProviderProbeGrants)
	seedG3(t, f.owner)
	seedG6d(t, f)
	return f
}

// g6dRole creates a login role holding grants (a format string over the
// role name), dropped at cleanup, and returns its DSN.
func g6dRole(t *testing.T, f *g2Fixture, role, grants string) string {
	t.Helper()
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", role, g2FixturePassword))
	// Registered after the G2 cleanups, so it runs first, while the
	// scratch database and the owner handle still exist.
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+role)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+role)
	})
	mustExec(t, f.owner, fmt.Sprintf(grants, role))
	return dsnWith(t, f.base, f.scratch, role, g2FixturePassword)
}

// seedG6d creates every G6d config through an owner-backed reference mux
// on f (the library's own create, sealing under f.dek), each in draft on
// one active revision.
func seedG6d(t *testing.T, f *g6dFixture) {
	t.Helper()
	seeder := g2Reference(t, f.owner, g6dFixtureEnv(t, f))
	for i, body := range g6dSeedBodies(t, f.idp) {
		rec := g4Raw(seeder, g6bCase("/api/v0/auth/admin/provider-configs", body, g4Case{apply: g6dAdmin}))
		var out struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || out.Status != "draft" {
			t.Fatalf("seed create #%d = %d (decode err %v), want 200 draft", i, rec.Code, err)
		}
	}
	// The seeding creates appended audit rows; the differential compares
	// only the rows each request appends.
	g3AppendedAudit(t, f.owner)
}

// g6dFixtureEnv is the dest environment: the G2 environment with the
// fixture's DEK and AuthWrite pointed at the cohesive auth role (#889).
func g6dFixtureEnv(t *testing.T, f *g6dFixture) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	env["ESHU_AUTH_SECRET_ENC_KEY"] = f.dek
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}

// g6dDest boots one dest replica the production way and returns its
// handler, its library holder, and its pools. It installs the permissive
// fixture probe client, so the probes reach the in-process mock IdP;
// strict legs boot through applyAuthComputeWith directly instead.
func g6dDest(t *testing.T, core string, env map[string]string) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	g6dUsePermissiveProbe(t)
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g6d == nil {
		t.Fatal("dest boot did not mount the G6d library")
	}
	return srv.Handler(""), lib, pools
}

// g6dPair is one differential: the dest boot over fixture dest and the
// owner-backed reference mux over fixture ref, one DEK and one mock IdP.
type g6dPair struct {
	dest, ref   *g6dFixture
	destH, refH http.Handler
	lib         *libraryAuth
	pools       *authPools
	idp         *g6dIdP
}

// newG6dPair builds two identical fixtures and both sides.
func newG6dPair(t *testing.T, core string) *g6dPair {
	t.Helper()
	dek, idp := testDEK(t), newG6dIdP(t, "")
	p := &g6dPair{dest: newG6dFixture(t, dek, idp), ref: newG6dFixture(t, dek, idp), idp: idp}
	p.destH, p.lib, p.pools = g6dDest(t, core, g6dFixtureEnv(t, p.dest))
	p.refH = g2Reference(t, p.ref.owner, g6dFixtureEnv(t, p.ref))
	return p
}

// g6dWithProviderWrite returns env with AuthWrite pointed at f's
// cohesive auth role (#889), which holds the G6b provider_write census
// beside the G6d probe census, so one dest boot mounts G6b beside
// G6d: a provider write followed by a probe is the production pairing.
func g6dWithProviderWrite(t *testing.T, f *g6dFixture, env map[string]string) map[string]string {
	t.Helper()
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}
