// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
)

// Auth-G6b fixture harness (eshu-hq/eshu-api#597). The TestFixture_AuthG6b*
// suites run only when ESHU_API_AUTH_G6B_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the auth-g6b-fixtures
// job, which fails on any skip.
//
// Each fixture builds the G2 fixture (pinned core DDL, the session and
// audit roles, the G2 seed) on that cluster, adds the G3 seed (a second
// tenant with its own all-scopes admin, and one provider config per
// tenant), the G6b rows below (provider configs of the library's own kind
// with an active and a superseded revision), and the provider_write login
// role with the census grants. The G6b routes write, so a differential
// pairs two such fixtures: the dest boot runs on one database over the
// real roles, the owner-backed reference mux (g2Reference) on the other,
// both reading the same DEK, and every request runs once on each side in
// the same order.

// authG6bFixtureDSNEnv names the fixture cluster DSN.
const authG6bFixtureDSNEnv = "ESHU_API_AUTH_G6B_PG_DSN"

// authG6bProviderWriteRole is the census role name (G6/G7 ruling section
// 2). The fixture suffixes it per run so reruns and a crashed run's
// leftover never collide.
const authG6bProviderWriteRole = "eshu_api_authlib_provider_write"

// authG6bProviderWriteGrants is the provider_write role's grant set,
// derived column for column from the pinned SQL
// (core storage/postgres/identity_provider_config_writes_sql.go:17-143)
// and proven on PostgreSQL 18 by TestFixture_AuthG6b*
// (docs/decisions/auth-g6b-census.md, the single record of these grants),
// grouped INSERT, UPDATE, then SELECT. Column level only, no table-level
// privilege, no DELETE. The role INSERTs a revision's sealed_secret and
// configuration but never SELECTs either; it holds nothing on
// governance_audit_events, the identity tables, or browser_sessions. The
// SELECT set is exactly the columns the statements read: the partial-index
// ON CONFLICT arbiter (tenant_id, provider_kind, provider_key_hash) and its
// predicate column tombstoned_at, the RETURNING columns
// (provider_config_id, status), and every WHERE column; FOR UPDATE rides
// the UPDATE grant. %[1]s is the role. Any change here must change the
// census in the same change.
//
// coreserve v0.9.22 (core #12774, migration 499) adds the login-button
// branding: the create INSERT names display_label and brand_preset, the
// row lock (selectProviderConfigForUpdateQuery) selects both, and an
// update carrying branding runs setProviderConfigBrandingQuery, an UPDATE
// whose CASE ... ELSE display_label / brand_preset arms read the current
// values. Each of the three privileges on the two columns is probed on
// PostgreSQL 18 against the pinned SQL. The create's ON CONFLICT now names
// no arbiter (ON CONFLICT DO NOTHING), so it no longer reads
// provider_key_hash; that SELECT stays granted so an already-provisioned
// role is not narrowed by this pin.
const authG6bProviderWriteGrants = `
GRANT INSERT (provider_config_id, tenant_id, provider_kind, provider_key_hash, status, issuer_hash,
  metadata_url_hash, entity_id_hash, client_id_hash, credential_handle, active_revision_id,
  duplicate_of_provider_config_id, created_at, updated_at, tombstoned_at, display_label, brand_preset) ON
  identity_provider_configs TO %[1]s;
GRANT INSERT (provider_config_id, revision_id, status, configuration_hash, metadata_hash, metadata_handle,
  credential_handle, sealed_secret, configuration, created_at, activated_at, superseded_at) ON
  identity_provider_config_revisions TO %[1]s;
GRANT UPDATE (active_revision_id, status, updated_at, display_label, brand_preset) ON identity_provider_configs TO
  %[1]s;
GRANT UPDATE (status, activated_at, superseded_at) ON identity_provider_config_revisions TO %[1]s;
GRANT SELECT (provider_config_id, tenant_id, provider_kind, provider_key_hash, status, active_revision_id,
  tombstoned_at, display_label, brand_preset) ON identity_provider_configs TO %[1]s;
GRANT SELECT (provider_config_id, revision_id, status) ON identity_provider_config_revisions TO %[1]s;
`

// authG6bCensusColumns is the census column privilege count: 29 INSERT,
// 8 UPDATE and 12 SELECT.
const authG6bCensusColumns = 49

// authG6bCensusGrantLines is the number of column GRANT statements in
// authG6bProviderWriteGrants (two tables x INSERT, UPDATE, SELECT).
const authG6bCensusGrantLines = 6

// G6b fixture identities (test-only, never production values).
const (
	// g6bSeed is an OIDC provider config in t-active of the library's own
	// kind, active on g6bSeedRev1 with g6bSeedRev0 superseded: the
	// differential's update, revert and disable target.
	g6bSeed     = "pc-g6b-seed"
	g6bSeedRev0 = "rev-g6b-seed-0"
	g6bSeedRev1 = "rev-g6b-seed-1"
	// g6bRace is the contention target, shaped like g6bSeed.
	g6bRace     = "pc-g6b-race"
	g6bRaceRev0 = "rev-g6b-race-0"
	g6bRaceRev1 = "rev-g6b-race-1"
	// g6bIssuer is the OIDC issuer of every fixture create; no request
	// ever reaches it (no G6b route calls the IdP).
	g6bIssuer = "https://idp.g6b.invalid"
)

// g6bFixture is the G2 fixture plus the G3 seed, the G6b rows, and the
// provider_write role.
type g6bFixture struct {
	*g2Fixture
	pwRole   string
	pwDSN    string
	dek      string
	authRole string
	authDSN  string
}

// newG6bFixture builds one G6b fixture database on ESHU_API_AUTH_G6B_PG_DSN
// whose dest and reference both seal with dek (standard base64, 32 bytes).
func newG6bFixture(t *testing.T, dek string) *g6bFixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG6bFixtureDSNEnv)
	f := &g6bFixture{
		g2Fixture: g2, dek: dek,
		pwRole: authG6bProviderWriteRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_"),
	}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.pwRole, g2FixturePassword))
	// Registered after the G2 cleanups, so it runs first, while the
	// scratch database and the owner handle still exist.
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.pwRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.pwRole)
	})
	f.pwDSN = dsnWith(t, f.base, f.scratch, f.pwRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG6bProviderWriteGrants, f.pwRole))
	// The cohesive AuthWrite login (#889): one pool serves session
	// resolution, prior waves, and this wave, so this role holds the
	// cumulative grant sets; the wave role above stays the pure
	// census role (its least privilege is pinned directly).
	f.authRole = "eshu_api_auth_" + strings.TrimPrefix(g2.sessRole, "g2sess_")
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.authRole, g2FixturePassword))
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.authRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.authRole)
	})
	f.authDSN = dsnWith(t, f.base, f.scratch, f.authRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG2SessionGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG3AdminReadGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG4SessionWriteGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG5aIdentityLoginGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG5bIdentityWriteGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG6aAdminWriteGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG6bProviderWriteGrants, f.authRole))
	seedG3(t, f.owner)
	seedG6b(t, f.owner)
	return f
}

// seedG6b adds the two library-shaped provider configs (g6bSeed, g6bRace)
// in t-active, each active on its second revision with the first
// superseded. The seeded sealed_secret is an opaque fixed string, not a
// real envelope: no G6b route opens it.
func seedG6b(t *testing.T, db *sql.DB) {
	t.Helper()
	past := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	for _, pc := range []struct{ id, rev0, rev1 string }{{g6bSeed, g6bSeedRev0, g6bSeedRev1}, {g6bRace, g6bRaceRev0, g6bRaceRev1}} {
		mustExec(t, db, `INSERT INTO identity_provider_configs (provider_config_id, tenant_id, provider_kind, provider_key_hash, status,
active_revision_id, created_at, updated_at) VALUES ($1, 't-active', 'external_oidc', $2, 'active', $3, $4, $4)`,
			pc.id, g2Hash("key-"+pc.id), pc.rev1, past)
		for i, rev := range []string{pc.rev0, pc.rev1} {
			status, superseded := "superseded", any(past.Add(time.Minute))
			if i == 1 {
				status, superseded = "active", nil
			}
			mustExec(t, db, `INSERT INTO identity_provider_config_revisions (provider_config_id, revision_id, status, configuration_hash,
sealed_secret, configuration, created_at, activated_at, superseded_at) VALUES ($1, $2, $3, $4, 'ESK1.seeded.placeholder', $5, $6, $6, $7)`,
				pc.id, rev, status, g2Hash("config-"+rev), `{"issuer":"`+g6bIssuer+`","client_id":"cid-`+rev+`"}`, past.Add(time.Duration(i)*time.Second), superseded)
		}
	}
}

// g6bFixtureEnv is the dest environment: the G2 environment with the
// fixture's DEK and AuthWrite pointed at the cohesive auth role (#889).
func g6bFixtureEnv(t *testing.T, f *g6bFixture) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	env["ESHU_AUTH_SECRET_ENC_KEY"] = f.dek
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}

// g6bDest boots one dest replica the production way and returns its
// handler, its library holder, and its pools.
func g6bDest(t *testing.T, env map[string]string) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g6b == nil {
		t.Fatal("dest boot did not mount the G6b library")
	}
	return srv.Handler(""), lib, pools
}

// g6bPair is one differential: the dest boot over fixture dest and the
// owner-backed reference mux over fixture ref, both on one DEK.
type g6bPair struct {
	dest, ref   *g6bFixture
	destH, refH http.Handler
	lib         *libraryAuth
	pools       *authPools
}

// newG6bPair builds two identical fixtures and both sides.
func newG6bPair(t *testing.T) *g6bPair {
	t.Helper()
	dek := testDEK(t)
	p := &g6bPair{dest: newG6bFixture(t, dek), ref: newG6bFixture(t, dek)}
	p.destH, p.lib, p.pools = g6bDest(t, g6bFixtureEnv(t, p.dest))
	p.refH = g2Reference(t, p.ref.owner, g6bFixtureEnv(t, p.ref))
	return p
}

// g6bLogFailID is the provider_config_id forceG6bStoreFailure refuses.
const g6bLogFailID = "pc-g6b-log-500"

// forceG6bStoreFailure installs, as the scratch database owner, a BEFORE
// INSERT trigger on identity_provider_configs that raises for exactly one
// provider_config_id, so a create of that id fails inside the store and
// the library takes its own store-failure path (500 plus its error line).
// Every other row inserts normally. The raised message carries no
// request byte.
func forceG6bStoreFailure(t *testing.T, owner *sql.DB, id string) {
	t.Helper()
	mustExec(t, owner, `CREATE FUNCTION g6b_force_store_failure() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'g6b forced store failure';
END $$`)
	mustExec(t, owner, fmt.Sprintf(`CREATE TRIGGER g6b_force_store_failure BEFORE INSERT ON identity_provider_configs
FOR EACH ROW WHEN (NEW.provider_config_id = '%s') EXECUTE FUNCTION g6b_force_store_failure()`, id))
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = owner.ExecContext(ctx, "DROP TRIGGER IF EXISTS g6b_force_store_failure ON identity_provider_configs")
		_, _ = owner.ExecContext(ctx, "DROP FUNCTION IF EXISTS g6b_force_store_failure()")
	})
}
