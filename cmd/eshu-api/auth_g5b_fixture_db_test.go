// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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

// Auth-G5b fixture harness (eshu-hq/eshu-api#582). The TestFixture_AuthG5b*
// suites run only when ESHU_API_AUTH_G5B_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the auth-g5b-fixtures
// job, which fails on any skip.
//
// Each fixture builds the G2 fixture (pinned core DDL, the session and
// audit roles, the G2 seed) on that cluster, adds the G3 seed (a second
// tenant and a sign-in policy per tenant), the G5b rows below (target
// users, invitations, and a sealed first-run bootstrap envelope), and the
// identity_write login role with the census grants. The G5b routes write,
// so a differential pairs two such fixtures: the dest boot runs on one
// database over the real roles, the owner-backed reference mux
// (g2Reference) on the other, both reading the same DEK, and every request
// runs once on each side in the same order.

// authG5bFixtureDSNEnv names the fixture cluster DSN.
const authG5bFixtureDSNEnv = "ESHU_API_AUTH_G5B_PG_DSN"

// authG5bIdentityWriteRole is the census role name (ROLE in the deploy
// repo census script auth_g5b_identity_write_census.py). The fixture
// suffixes it per run so reruns and a crashed run's leftover never collide.
const authG5bIdentityWriteRole = "eshu_api_authlib_identity_write"

// G5b fixture identities and secrets (test-only, never production values).
const (
	// g5bTarget is the user the admin lifecycle legs reset and disable;
	// never the subject of an admin cookie, so a disable never revokes the
	// caller's own session.
	g5bTarget = "u-g5b-target"
	// g5bRaceMFA, g5bRaceDisable and g5bRaceReset are the contention
	// targets.
	g5bRaceMFA     = "u-g5b-race-mfa"
	g5bRaceDisable = "u-g5b-race-disable"
	g5bRaceReset   = "u-g5b-race-reset"
	// g5bInviteDiff and g5bInviteRace are seeded invitation codes in
	// t-active/w-1 for role r-reader.
	g5bInviteDiff = "g5b-invite-diff"
	g5bInviteRace = "g5b-invite-race"
	// g5bSetupUser and g5bSetupPassword are the sealed first-run bootstrap
	// credential, the shape core's generated seed writes.
	g5bSetupUser     = "admin"
	g5bSetupPassword = "g5b-setup-bootstrap-pw"
	// g5bSetupNewPassword is the wizard's new administrator password.
	g5bSetupNewPassword = "g5b-setup-new-admin-pw"
	// g5bPolicyTenant has a sign-in policy that forbids local user creation
	// and requires MFA for all users; g5bInvitePolicy is its invitation.
	g5bPolicyTenant = "t-g5b-policy"
	g5bInvitePolicy = "g5b-invite-policy"
)

// g5bHash is core's unsalted identity hash (sha256: plus hex of the
// trimmed value), the same as g2Hash for trimmed input.
func g5bHash(v string) string { return g2Hash(strings.TrimSpace(v)) }

// g5bFixture is the G2 fixture plus the G3 seed, the G5b rows, and the
// identity_write role.
type g5bFixture struct {
	*g2Fixture
	iwRole   string
	iwDSN    string
	dek      string
	authRole string
	authDSN  string
}

// newG5bFixture builds one G5b fixture database on ESHU_API_AUTH_G5B_PG_DSN
// whose bootstrap envelope is sealed with dek (standard base64, 32 bytes).
func newG5bFixture(t *testing.T, dek string) *g5bFixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG5bFixtureDSNEnv)
	f := &g5bFixture{
		g2Fixture: g2, dek: dek,
		iwRole: authG5bIdentityWriteRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_"),
	}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.iwRole, g2FixturePassword))
	// Registered after the G2 cleanups, so it runs first, while the
	// scratch database and the owner handle still exist.
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.iwRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.iwRole)
	})
	f.iwDSN = dsnWith(t, f.base, f.scratch, f.iwRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG5bIdentityWriteGrants, f.iwRole))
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
	seedG3(t, f.owner)
	seedG5b(t, f.owner, dek)
	return f
}

// seedG5b adds the G5b rows: the lifecycle and contention target users
// (no local credential, so the bootstrap still sees an empty instance),
// two invitations, and the first-run bootstrap slot (tenant and workspace
// "default", the owner user, and the envelope sealed with dek).
func seedG5b(t *testing.T, db *sql.DB, dek string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	past, future := now.Add(-time.Hour), now.Add(72*time.Hour)
	for _, u := range []string{g5bTarget, g5bRaceMFA, g5bRaceDisable, g5bRaceReset} {
		mustExec(t, db, `INSERT INTO identity_users (user_id, subject_id_hash, status, created_at, updated_at)
VALUES ($1, $2, 'active', $3, $3)`, u, g5bHash("subject-"+u), past)
	}
	for _, code := range []string{g5bInviteDiff, g5bInviteRace} {
		mustExec(t, db, `INSERT INTO identity_invitations (invite_id, tenant_id, workspace_id, invite_code_hash, invitee_handle_hash,
role_id, status, policy_revision_hash, expires_at, created_at, updated_at)
VALUES ($1, 't-active', 'w-1', $2, $3, 'r-reader', 'active', 'sha256:5eed0e1a', $4, $5, $5)`,
			"inv-"+code, g5bHash(code), g5bHash("invitee-"+code), future, past)
	}
	mustExec(t, db, `INSERT INTO tenants (tenant_id, status, policy_revision_hash, created_at, updated_at)
VALUES ('default', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	mustExec(t, db, `INSERT INTO workspaces (tenant_id, workspace_id, status, policy_revision_hash, created_at, updated_at)
VALUES ('default', 'default', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	subject := g5bHash(g5bSetupUser)
	mustExec(t, db, `INSERT INTO identity_users (user_id, subject_id_hash, status, created_at, updated_at)
VALUES ('u-g5b-admin', $2, 'active', $1, $1)`, past, subject)
	mustExec(t, db, `INSERT INTO identity_tenant_memberships (tenant_id, workspace_id, user_id, status, membership_source,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('default', 'default', 'u-g5b-admin', 'active', 'local', 'sha256:5eed0e1a', $1, $1, $1)`, past)
	payload, err := json.Marshal(map[string]string{"username": g5bSetupUser, "password": g5bSetupPassword, "recovery_code": "g5b-seed-rc"})
	if err != nil {
		t.Fatalf("encode envelope payload: %v", err)
	}
	sealed, keyID := g5bSeal(t, dek, payload, []byte("eshu:onetime-admin:v1|default|default"))
	mustExec(t, db, `INSERT INTO identity_bootstrap_credentials (tenant_id, workspace_id, subject_id_hash, username_hash,
sealed_credential, key_id, generated_at) VALUES ('default', 'default', $1, $2, $3, $4, $5)`, subject, g5bHash(g5bSetupUser), sealed, keyID, past)
	seedG5bPolicyTenant(t, db, past, future)
}

// seedG5bPolicyTenant adds g5bPolicyTenant, whose sign-in policy forbids
// local user creation and requires MFA for every user, with one role and
// one invitation (g5bInvitePolicy). The invitation-create gate fails open
// on a policy read error (core internal/query/local/sign_in_policy_gate.go
// allowLocalUserCreation), so only a seeded denial shows that the
// identity_write role really reads identity_sign_in_policies.
func seedG5bPolicyTenant(t *testing.T, db *sql.DB, past, future time.Time) {
	t.Helper()
	mustExec(t, db, `INSERT INTO tenants (tenant_id, status, policy_revision_hash, created_at, updated_at)
VALUES ($1, 'active', 'sha256:5eed0e1a', $2, $2)`, g5bPolicyTenant, past)
	mustExec(t, db, `INSERT INTO workspaces (tenant_id, workspace_id, status, policy_revision_hash, created_at, updated_at)
VALUES ($1, 'w-1', 'active', 'sha256:5eed0e1a', $2, $2)`, g5bPolicyTenant, past)
	mustExec(t, db, `INSERT INTO identity_roles (tenant_id, role_id, role_key_hash, status, policy_revision_hash, created_at, updated_at)
VALUES ($1, 'r-g5b-policy', 'rk-g5b-policy', 'active', 'sha256:5eed0e1a', $2, $2)`, g5bPolicyTenant, past)
	mustExec(t, db, `INSERT INTO identity_sign_in_policies (tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users,
idle_timeout_seconds, absolute_timeout_seconds, policy_revision_hash, updated_at) VALUES ($1, false, false, true, 3600, 86400, 'sha256:policy-g5b', $2)`,
		g5bPolicyTenant, past)
	mustExec(t, db, `INSERT INTO identity_invitations (invite_id, tenant_id, workspace_id, invite_code_hash, invitee_handle_hash,
role_id, status, policy_revision_hash, expires_at, created_at, updated_at)
VALUES ('inv-g5b-policy', $1, 'w-1', $2, $3, 'r-g5b-policy', 'active', 'sha256:5eed0e1a', $4, $5, $5)`,
		g5bPolicyTenant, g5bHash(g5bInvitePolicy), g5bHash("invitee-"+g5bInvitePolicy), future, past)
}

// g5bSeal seals plaintext the way core's keyring does (core:
// internal/secretcrypto/keyring.go Seal): AES-256-GCM under the DEK with
// a fresh 12-byte nonce, as "ESK1.<key_id>.<nonce>.<ciphertext>" in raw
// URL base64, key_id the first 8 hex of sha256(key) (env.go fingerprint)
// when ESHU_AUTH_SECRET_ENC_KEY_ID is unset, as it is on both sides.
func g5bSeal(t *testing.T, dek string, plaintext, aad []byte) (sealed, keyID string) {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(dek)
	if err != nil || len(key) != 32 {
		t.Fatalf("fixture DEK is not 32 base64 bytes (err %v)", err)
	}
	sum := sha256.Sum256(key)
	keyID = hex.EncodeToString(sum[:])[:8]
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("gcm: %v", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		t.Fatalf("nonce: %v", err)
	}
	ct := gcm.Seal(nil, nonce, plaintext, aad)
	return "ESK1." + keyID + "." + base64.RawURLEncoding.EncodeToString(nonce) + "." + base64.RawURLEncoding.EncodeToString(ct), keyID
}

// g5bFixtureEnv is the dest environment: the G2 environment with the
// fixture's DEK plus the identity_write DSN.
func g5bFixtureEnv(t *testing.T, f *g5bFixture) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	env["ESHU_AUTH_SECRET_ENC_KEY"] = f.dek
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}

// g5bDest boots one dest replica the production way and returns its
// handler, its library holder, and its pools.
func g5bDest(t *testing.T, env map[string]string) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g5b == nil {
		t.Fatal("dest boot did not mount the G5b library")
	}
	return srv.Handler(""), lib, pools
}

// g5bPair is one differential: the dest boot over fixture dest and the
// owner-backed reference mux over fixture ref, both on one DEK.
type g5bPair struct {
	dest, ref   *g5bFixture
	destH, refH http.Handler
	lib         *libraryAuth
	pools       *authPools
}

// newG5bPair builds two identical fixtures and both sides.
func newG5bPair(t *testing.T) *g5bPair {
	t.Helper()
	dek := testDEK(t)
	p := &g5bPair{dest: newG5bFixture(t, dek), ref: newG5bFixture(t, dek)}
	p.destH, p.lib, p.pools = g5bDest(t, g5bFixtureEnv(t, p.dest))
	p.refH = g2Reference(t, p.ref.owner, g5bFixtureEnv(t, p.ref))
	return p
}
