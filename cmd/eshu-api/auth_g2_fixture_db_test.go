// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localauth "github.com/eshu-hq/eshu-api/internal/auth"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver

	"github.com/eshu-hq/eshu-api/api"
)

// Auth-G2 fixture harness (eshu-hq/eshu-api#514). The TestFixture_AuthG2*
// suites run only when ESHU_API_AUTH_G2_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them a postgres:18-alpine service container in the
// auth-g2-fixtures job, which fails on any skip.
//
// Each suite builds a scratch database from the pinned core DDL (the
// migration files resolved via the isolated tools/corebootstrap module
// from the module cache, applied verbatim), two least-privilege login
// roles with the grants the census derives from the pinned SQL, and
// seed rows. The dest side is the production boot (applyAuthComputeWith
// over authwrite pools on those roles); the reference is a local
// internal/query.NewCoreServeMux wired the way core-api wires it, over
// the database owner.

// authG2FixtureDSNEnv names the fixture cluster DSN.
const authG2FixtureDSNEnv = "ESHU_API_AUTH_G2_PG_DSN"

// authG2CoreMigrations are the core migrations that create every table
// the G2 SQL touches, in core's apply order (001 is a foreign-key
// dependency of 006c and 006g). Every auth wave fixture shares this list,
// so it also carries the coreserve v0.9.22-v0.9.24 identity columns: 499
// adds identity_provider_configs.display_label and brand_preset, 500 adds
// identity_bootstrap_credentials.setup_completed_at, 500b backfills it
// from consumed_at, and 533 adds stored envelope_present (#12822/#13048).
var authG2CoreMigrations = []string{
	"001_ingestion_scopes", "006b_governance_audit_events", "006c_tenant_workspace_grants",
	"006d_scoped_api_tokens", "006e_identity_subjects", "006f_browser_sessions",
	"006g_identity_oidc_login", "050_provider_config_sealed_secret", "051_identity_bootstrap_credential",
	"052_identity_sign_in_policy", "053_identity_local_credentials_must_change_password",
	"061_identity_token_metadata_display_label", "063_identity_github_login",
	"499_identity_provider_configs_branding", "500_identity_bootstrap_setup_completed_at",
	"500b_identity_bootstrap_setup_completed_at_backfill",
	"533_identity_bootstrap_envelope_present",
}

// authG2SessionGrants is the session role's grant set, derived column by
// column from the pinned SQL the three routes run (see
// docs/decisions/auth-g2-census.md). %s is the role.
const authG2SessionGrants = `
GRANT SELECT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids,
  allowed_repository_ids, allowed_permission_features, allowed_permission_data_classes, issued_at,
  last_seen_at, idle_expires_at, absolute_expires_at, revoked_at, external_auth_validated_at,
  external_auth_stale_after) ON browser_sessions TO %[1]s;
GRANT UPDATE (last_seen_at, idle_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT SELECT (tenant_id, status, tombstoned_at) ON tenants TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, status, tombstoned_at, policy_revision_hash) ON workspaces TO %[1]s;
GRANT SELECT (token_hash, token_class, tenant_id, workspace_id, user_id, service_principal_id,
  policy_revision_hash, status, revoked_at, expires_at) ON identity_token_metadata TO %[1]s;
GRANT UPDATE (last_used_at, updated_at) ON identity_token_metadata TO %[1]s;
GRANT SELECT (user_id, subject_id_hash, status, disabled_at, tombstoned_at) ON identity_users TO %[1]s;
GRANT SELECT (service_principal_id, tenant_id, workspace_id, status, disabled_at, tombstoned_at)
  ON identity_service_principals TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, status, disabled_at, tombstoned_at, effective_at, expires_at)
  ON identity_tenant_memberships TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, role_id, policy_revision_hash, status, tombstoned_at,
  effective_at, expires_at) ON identity_membership_roles TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, service_principal_id, role_id, policy_revision_hash, status,
  tombstoned_at, effective_at, expires_at) ON identity_service_principal_roles TO %[1]s;
GRANT SELECT (tenant_id, role_id, status, tombstoned_at) ON identity_roles TO %[1]s;
GRANT SELECT (tenant_id, role_id, feature, data_class, status, tombstoned_at, effective_at, expires_at)
  ON identity_role_grants TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, role_id, scope_id, status, tombstoned_at, effective_at, expires_at)
  ON identity_role_scope_targets TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, role_id, scope_id, repo_id, status, tombstoned_at, effective_at,
  expires_at) ON identity_role_repository_targets TO %[1]s;
GRANT SELECT (user_id, factor_kind, status, revoked_at, created_at) ON identity_mfa_factors TO %[1]s;
`

// authG2AuditGrants is the audit role's grant set: append only, plus the
// conflict-target column ON CONFLICT (event_id) DO NOTHING needs.
const authG2AuditGrants = `
GRANT INSERT ON governance_audit_events TO %[1]s;
GRANT SELECT (event_id) ON governance_audit_events TO %[1]s;
`

// Fixture credentials. The shared key and the secrets are test-only.
const (
	g2FixtureKey      = "g2-fixture-shared-key"
	g2CookieValid     = "g2-cookie-valid"
	g2CookieNarrow    = "g2-cookie-narrow"
	g2CookieExpired   = "g2-cookie-expired"
	g2CookieRevoked   = "g2-cookie-revoked"
	g2CookieTomb      = "g2-cookie-tombstoned"
	g2TokenValid      = "esk_g2_token_valid"
	g2TokenExpired    = "esk_g2_token_expired"
	g2FixturePassword = "g2-fixture-pw"
)

// g2Hash is core's session and token hash (sha256: plus hex).
func g2Hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// g2Fixture is one scratch database with its two roles.
type g2Fixture struct {
	owner      *sql.DB
	ownerDSN   string
	sessionDSN string
	auditDSN   string
	sessRole   string
	auditRole  string
	// base is the cluster DSN and scratch the database name, for a later
	// wave's roles.
	base    string
	scratch string
}

// newG2Fixture builds the scratch database, applies the core DDL,
// creates the roles and grants, and seeds the rows. Cleanup drops it all.
func newG2Fixture(t *testing.T) *g2Fixture {
	t.Helper()
	return newG2FixtureOn(t, authG2FixtureDSNEnv)
}

// newG2FixtureOn is newG2Fixture on the cluster dsnEnv names, so a later
// wave's suite (auth-G3, eshu-hq/eshu-api#557) builds on the same G2
// schema, roles, and seed under its own fixture variable.
func newG2FixtureOn(t *testing.T, dsnEnv string) *g2Fixture {
	t.Helper()
	base := strings.TrimSpace(os.Getenv(dsnEnv))
	if base == "" {
		t.Skip(dsnEnv + " unset: the auth library differential needs a throwaway PostgreSQL")
	}
	ctx := context.Background()
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open fixture cluster: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	suffix := fmt.Sprintf("%d_%d", os.Getpid(), time.Now().UnixNano()%1_000_000_000)
	f := &g2Fixture{sessRole: "g2sess_" + suffix, auditRole: "g2audit_" + suffix}
	scratch := "authg2_" + suffix
	mustExec(t, admin, "CREATE DATABASE "+scratch)
	for _, role := range []string{f.sessRole, f.auditRole} {
		mustExec(t, admin, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER", role, g2FixturePassword))
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)")
		_, _ = admin.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.sessRole)
		_, _ = admin.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.auditRole)
	})
	f.base, f.scratch = base, scratch
	f.ownerDSN = dsnWith(t, base, scratch, "", "")
	f.sessionDSN = dsnWith(t, base, scratch, f.sessRole, g2FixturePassword)
	f.auditDSN = dsnWith(t, base, scratch, f.auditRole, g2FixturePassword)
	f.owner, err = sql.Open("pgx", f.ownerDSN)
	if err != nil {
		t.Fatalf("open scratch: %v", err)
	}
	t.Cleanup(func() { _ = f.owner.Close() })
	dir := coreMigrationsDir(t)
	for _, name := range authG2CoreMigrations {
		raw, err := os.ReadFile(filepath.Join(dir, name+".sql"))
		if err != nil {
			t.Fatalf("read core migration %s: %v", name, err)
		}
		mustExec(t, f.owner, string(raw))
	}
	mustExec(t, f.owner, fmt.Sprintf(authG2SessionGrants, f.sessRole))
	mustExec(t, f.owner, fmt.Sprintf(authG2AuditGrants, f.auditRole))
	seedG2(t, f.owner)
	return f
}

var (
	coreMigrationsOnce sync.Once
	coreMigrationsPath string
	coreMigrationsErr  error
)

// coreMigrationsDir locates the pinned core module's migrations in the
// module cache through the isolated tools/corebootstrap module, downloading
// the pinned module into GOMODCACHE if not yet cached, so the DDL is the
// exact bytes tools/corebootstrap/go.sum pins while root go.mod stays free
// of github.com/eshu-hq/eshu/go.
func coreMigrationsDir(t *testing.T) string {
	t.Helper()
	coreMigrationsOnce.Do(func() {
		coreMigrationsPath, coreMigrationsErr = resolveCoreMigrationsDir()
	})
	if coreMigrationsErr != nil {
		t.Fatalf("core migrations dir: %v", coreMigrationsErr)
	}
	return coreMigrationsPath
}

func resolveCoreMigrationsDir() (string, error) {
	var stderr bytes.Buffer
	cmd := exec.Command("go", "mod", "download", "-json", "github.com/eshu-hq/eshu/go") //nolint:gosec // fixed arguments
	cmd.Dir = filepath.Join("..", "..", "tools", "corebootstrap")
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=readonly")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("download pinned core module via tools/corebootstrap: %w (stderr=%q stdout=%q)",
			err, strings.TrimSpace(stderr.String()), strings.TrimSpace(string(out)))
	}
	var dl struct {
		Dir   string `json:"Dir"`
		Error string `json:"Error"`
	}
	if err := json.Unmarshal(out, &dl); err != nil {
		return "", fmt.Errorf("parse go mod download -json output: %w", err)
	}
	if dl.Error != "" {
		return "", fmt.Errorf("go mod download github.com/eshu-hq/eshu/go: %s", dl.Error)
	}
	modDir := strings.TrimSpace(dl.Dir)
	if modDir == "" || !filepath.IsAbs(modDir) {
		return "", fmt.Errorf("go mod download github.com/eshu-hq/eshu/go returned invalid Dir %q", dl.Dir)
	}
	dir := filepath.Join(modDir, "internal", "storage", "postgres", "migrations")
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("stat %s: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	return dir, nil
}

// TestCoreMigrationsDirResolvesFromCoreBootstrap verifies that coreMigrationsDir
// downloads or locates the pinned eshu/go module via tools/corebootstrap even on
// a cold GOMODCACHE and returns an absolute directory containing every pinned
// auth fixture migration file.
func TestCoreMigrationsDirResolvesFromCoreBootstrap(t *testing.T) {
	dir := coreMigrationsDir(t)
	if !filepath.IsAbs(dir) {
		t.Fatalf("coreMigrationsDir returned non-absolute path %q", dir)
	}
	for _, name := range authG2CoreMigrations {
		path := filepath.Join(dir, name+".sql")
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("expected pinned migration %s: %v", path, err)
		}
		if info.IsDir() || info.Size() == 0 {
			t.Fatalf("expected non-empty migration file %s (isDir=%v size=%d)", path, info.IsDir(), info.Size())
		}
	}
}

func dsnWith(t *testing.T, base, database, user, password string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse fixture DSN: %v", err)
	}
	u.Path = "/" + database
	if user != "" {
		u.User = url.UserPassword(user, password)
	}
	return u.String()
}

func mustExec(t *testing.T, db *sql.DB, stmt string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), stmt, args...); err != nil {
		t.Fatalf("exec %.60q: %v", stmt, err)
	}
}

// seedG2 writes the fixture identity: one active tenant and workspace,
// one tombstoned tenant, one local user with a role, a grant, an MFA
// factor, five browser sessions, and two personal API tokens.
func seedG2(t *testing.T, db *sql.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	for _, tn := range []struct {
		id   string
		tomb any
	}{{"t-active", nil}, {"t-tomb", past}} {
		mustExec(t, db, `INSERT INTO tenants (tenant_id, status, policy_revision_hash, created_at, updated_at, tombstoned_at)
VALUES ($1, 'active', 'sha256:5eed0e1a', $2, $2, $3)`, tn.id, past, tn.tomb)
		mustExec(t, db, `INSERT INTO workspaces (tenant_id, workspace_id, status, policy_revision_hash, created_at, updated_at)
VALUES ($1, 'w-1', 'active', 'sha256:5eed0e1a', $2, $2)`, tn.id, past)
	}
	// A core-shaped subject hash: an audit row carrying anything else
	// fails core's validation and is dropped on both lanes.
	subject := g2Hash("subject-u1")
	mustExec(t, db, `INSERT INTO identity_users (user_id, subject_id_hash, status, created_at, updated_at)
VALUES ('u-1', $2, 'active', $1, $1)`, past, subject)
	mustExec(t, db, `INSERT INTO identity_tenant_memberships (tenant_id, workspace_id, user_id, status, membership_source,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-active', 'w-1', 'u-1', 'active', 'local', 'sha256:5eed0e1a', $1, $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_roles (tenant_id, role_id, role_key_hash, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-active', 'r-reader', 'rk-reader', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_membership_roles (tenant_id, workspace_id, user_id, role_id, assignment_source, status,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-active', 'w-1', 'u-1', 'r-reader', 'local', 'active', 'sha256:5eed0e1a', $1, $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_role_grants (tenant_id, role_id, grant_id, action, feature, data_class, scope_class, status,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-active', 'r-reader', 'g-1', 'read', 'code', 'source', 'tenant', 'active', 'sha256:5eed0e1a', $1, $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_mfa_factors (factor_id, user_id, factor_kind, status, created_at)
VALUES ('f-1', 'u-1', 'totp', 'active', $1)`, past)
	sessions := []struct {
		secret, tenant string
		allScopes      bool
		idle           time.Time
		revoked        any
	}{
		{g2CookieValid, "t-active", true, future, nil},
		{g2CookieNarrow, "t-active", false, future, nil},
		{g2CookieExpired, "t-active", true, past, nil},
		{g2CookieRevoked, "t-active", true, future, past},
		{g2CookieTomb, "t-tomb", true, future, nil},
	}
	for i, s := range sessions {
		issued := past.Add(time.Duration(i) * time.Second)
		mustExec(t, db, `INSERT INTO browser_sessions (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash,
subject_class, policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_permission_features, issued_at,
last_seen_at, idle_expires_at, absolute_expires_at, revoked_at, created_at, updated_at)
VALUES ($1, $2, $3, 'w-1', $9, 'local_user', 'sha256:5eed0e1a', '["r-reader"]', $4, NOT $4, '["code"]', $5, $5, $6, $7, $8, $5, $5)`,
			g2Hash(s.secret), g2Hash("csrf-"+s.secret), s.tenant, s.allScopes, issued, s.idle, future.Add(24*time.Hour), s.revoked, subject)
	}
	for i, tok := range []struct {
		secret  string
		expires time.Time
	}{{g2TokenValid, future}, {g2TokenExpired, past}} {
		mustExec(t, db, `INSERT INTO identity_token_metadata (token_id, token_hash, token_class, tenant_id, workspace_id, user_id,
status, policy_revision_hash, issued_at, expires_at, created_at, updated_at)
VALUES ($1, $2, 'personal', 't-active', 'w-1', 'u-1', 'active', 'sha256:5eed0e1a', $3, $4, $3, $3)`,
			fmt.Sprintf("tok-%d", i), g2Hash(tok.secret), past, tok.expires)
	}
}

// g2FixtureEnv is the shared environment both sides read.
func g2FixtureEnv(t *testing.T, sessionDSN, auditDSN string) map[string]string {
	t.Helper()
	return map[string]string{
		"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t),
		pgpools.AuthWriteDSNEnv:    sessionDSN,
		pgpools.AuditWriteDSNEnv:   auditDSN,
	}
}

// g2Dest boots one dest replica the production way and returns its
// handler and library holder.
func g2Dest(t *testing.T, env map[string]string) (http.Handler, *libraryAuth) {
	t.Helper()
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g2 == nil {
		t.Fatal("dest boot did not mount the G2 library")
	}
	return srv.Handler(""), lib
}

// g2Reference builds the core-api-shaped reference mux over db.
func g2Reference(t *testing.T, db *sql.DB, env map[string]string) http.Handler {
	t.Helper()
	return g2ReferenceKey(t, db, env, g2FixtureKey)
}

// g2ReferenceKey is g2Reference with the shared key chosen by the caller.
func g2ReferenceKey(t *testing.T, db *sql.DB, env map[string]string, key string) http.Handler {
	t.Helper()
	getenv := bootEnv(env)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := localquery.CoreGovernanceAuditStore(db, nil, log)
	// The reference mirrors core-api's explicit unguarded host probe
	// client, plus trust of the in-process httptest TLS servers the
	// G6b/G6d fixtures seed (g6dPermissiveProbeClient, _test.go only).
	wiring, err := localauth.BuildWiring(localauth.Deps{
		Getenv: getenv, DB: db, CookieSecure: localquery.CookieSecureAuto,
		BootstrapMode: "generated", GovernanceAudit: store, Logger: log,
		ProbeHTTPClient: g6dPermissiveProbeClient(),
	})
	if err != nil {
		t.Fatalf("reference BuildAuthWiring: %v", err)
	}
	scoped, err := localauth.BuildScopedTokenChain(context.Background(), localauth.ScopedTokenDeps{
		Getenv: getenv, DB: db, Logger: log, APIKey: key,
	})
	if err != nil {
		t.Fatalf("reference BuildScopedTokenAuth: %v", err)
	}
	mux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB: db, APIKey: key, ScopedTokenResolver: scoped.Resolver,
		BrowserSessionResolver:    localauth.NewBrowserSessionResolver(db, nil),
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, key != ""),
		GovernanceAudit:           localquery.CoreGovernanceAuditAppender(store),
		CookieSecure:              localquery.CookieSecureAuto, BootstrapMode: "generated",
		Logger: log, Auth: wiring,
	})
	if err != nil {
		t.Fatalf("reference NewCoreServeMux: %v", err)
	}
	return mux
}
