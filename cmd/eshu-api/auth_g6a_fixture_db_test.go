// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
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

// Auth-G6a fixture harness (eshu-hq/eshu-api#594). The TestFixture_AuthG6a*
// suites run only when ESHU_API_AUTH_G6A_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the auth-g6a-fixtures
// job, which fails on any skip.
//
// Each fixture builds the G2 fixture (pinned core DDL, the session and
// audit roles, the G2 seed) on that cluster, adds the G3 seed (a second
// tenant, an invitation, a provider config with a group mapping, and a
// sign-in policy per tenant), the G6a rows below, and the admin_write
// login role with the census grants. The G6a routes write, so a
// differential pairs two such fixtures: the dest boot runs on one database
// over the real roles, the owner-backed reference mux (g2Reference) on the
// other, and every request runs once on each side in the same order.

// authG6aFixtureDSNEnv names the fixture cluster DSN.
const authG6aFixtureDSNEnv = "ESHU_API_AUTH_G6A_PG_DSN"

// authG6aAdminWriteRole is the census role name
// (docs/decisions/auth-g6a-census.md). The fixture suffixes it per run so
// reruns and a crashed run's leftover never collide.
const authG6aAdminWriteRole = "eshu_api_authlib_admin_write"

// G6a fixture identities (test-only, never production values).
const (
	// g6aMember is an active t-active/w-1 member with no role, the
	// differential grant and revoke target.
	g6aMember = "u-g6a-member"
	// g6aRaceUser is the contention grant and revoke target.
	g6aRaceUser = "u-g6a-race"
	// g6aRaceRole is a second active t-active role for the contention legs.
	g6aRaceRole = "r-g6a-race"
	// g6aInviteRace and g6aInviteAccept are seeded t-active/w-1
	// invitations: the first for the revoke burst, the second (its code
	// g6aInviteAcceptCode) for revoke against accept.
	g6aInviteRace       = "inv-g6a-race"
	g6aInviteAccept     = "inv-g6a-accept"
	g6aInviteAcceptCode = "g6a-invite-accept-code"
	// g6aRaceGroup is the seeded external group of the contention mapping
	// delete leg.
	g6aRaceGroup = "group-g6a-race"
)

// g6aMappingRef is core's opaque mapping_ref: lowercase hex sha256 over
// provider:tenant:workspace:role:group_hash (core:
// storage/postgres/identity_admin_mutations_sql.go:174).
func g6aMappingRef(provider, tenant, workspace, role, groupHash string) string {
	sum := sha256.Sum256([]byte(provider + ":" + tenant + ":" + workspace + ":" + role + ":" + groupHash))
	return hex.EncodeToString(sum[:])
}

// g6aFixture is the G2 fixture plus the G3 seed, the G6a rows, and the
// admin_write role.
type g6aFixture struct {
	*g2Fixture
	awRole   string
	awDSN    string
	authRole string
	authDSN  string
}

// newG6aFixture builds one G6a fixture database on ESHU_API_AUTH_G6A_PG_DSN.
func newG6aFixture(t *testing.T) *g6aFixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG6aFixtureDSNEnv)
	f := &g6aFixture{
		g2Fixture: g2,
		awRole:    authG6aAdminWriteRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_"),
	}
	f.awDSN = g6aCreateRole(t, g2, f.awRole, authG6aAdminWriteGrants)
	// The cohesive AuthWrite login (#889): cumulative grant sets;
	// awRole above stays the pure census role.
	f.authRole = "eshu_api_auth_" + strings.TrimPrefix(g2.sessRole, "g2sess_")
	f.authDSN = g6aCreateRole(t, g2, f.authRole, authG2SessionGrants+authG3AdminReadGrants+authG4SessionWriteGrants+authG5aIdentityLoginGrants+authG5bIdentityWriteGrants+authG6aAdminWriteGrants)
	seedG3(t, f.owner)
	seedG6a(t, f.owner)
	return f
}

// g6aCreateRole creates a NOINHERIT login role on f's scratch database,
// applies grants (a %[1]s template) to it, registers its drop, and returns
// its DSN.
func g6aCreateRole(t *testing.T, f *g2Fixture, role, grants string) string {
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

// seedG6a adds the G6a rows: two active t-active/w-1 members with no role,
// a second t-active role, two invitations, and a second group mapping on
// the t-active provider.
func seedG6a(t *testing.T, db *sql.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	past, future := now.Add(-time.Hour), now.Add(72*time.Hour)
	for _, u := range []string{g6aMember, g6aRaceUser} {
		mustExec(t, db, `INSERT INTO identity_users (user_id, subject_id_hash, status, created_at, updated_at)
VALUES ($1, $2, 'active', $3, $3)`, u, g2Hash("subject-"+u), past)
		mustExec(t, db, `INSERT INTO identity_tenant_memberships (tenant_id, workspace_id, user_id, status, membership_source,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-active', 'w-1', $1, 'active', 'local', 'sha256:5eed0e1a', $2, $2, $2)`, u, past)
	}
	mustExec(t, db, `INSERT INTO identity_roles (tenant_id, role_id, role_key_hash, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-active', $1, 'rk-g6a-race', 'active', 'sha256:5eed0e1a', $2, $2)`, g6aRaceRole, past)
	for _, inv := range []struct{ id, code string }{{g6aInviteRace, "g6a-invite-race-code"}, {g6aInviteAccept, g6aInviteAcceptCode}} {
		mustExec(t, db, `INSERT INTO identity_invitations (invite_id, tenant_id, workspace_id, invite_code_hash, invitee_handle_hash,
role_id, status, policy_revision_hash, expires_at, created_at, updated_at)
VALUES ($1, 't-active', 'w-1', $2, $3, 'r-reader', 'active', 'sha256:5eed0e1a', $4, $5, $5)`,
			inv.id, g2Hash(inv.code), g2Hash("invitee-"+inv.id), future, past)
	}
	mustExec(t, db, `INSERT INTO identity_provider_group_role_mappings (provider_config_id, external_group_hash, tenant_id, workspace_id,
role_id, status, mapping_source, policy_revision_hash, effective_at, created_at, updated_at)
VALUES ('pc-act', $1, 't-active', 'w-1', 'r-reader', 'active', 'oidc', 'sha256:5eed0e1a', $2, $2, $2)`, g2Hash(g6aRaceGroup), past)
}

// g6aFixtureEnv is the dest environment: the G2 environment plus the
// admin_write DSN.
func g6aFixtureEnv(t *testing.T, f *g6aFixture) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}

// g6aDest boots one dest replica the production way and returns its
// handler, its library holder, and its pools.
func g6aDest(t *testing.T, core string, env map[string]string) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g6a == nil {
		t.Fatal("dest boot did not mount the G6a library")
	}
	return srv.Handler(""), lib, pools
}

// g6aPair is one differential: the dest boot over fixture dest and the
// owner-backed reference mux over fixture ref.
type g6aPair struct {
	dest, ref   *g6aFixture
	destH, refH http.Handler
	lib         *libraryAuth
	pools       *authPools
}

// newG6aPair builds two identical fixtures and both sides.
func newG6aPair(t *testing.T, core string) *g6aPair {
	t.Helper()
	p := &g6aPair{dest: newG6aFixture(t), ref: newG6aFixture(t)}
	p.destH, p.lib, p.pools = g6aDest(t, core, g6aFixtureEnv(t, p.dest))
	p.refH = g2Reference(t, p.ref.owner, g6aFixtureEnv(t, p.ref))
	return p
}
