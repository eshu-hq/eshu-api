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

// Auth-G6c fixture harness (eshu-hq/eshu-api#600). The TestFixture_AuthG6c*
// suites run only when ESHU_API_AUTH_G6C_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the auth-g6c-fixtures
// job, which fails on any skip.
//
// Each suite builds the G2 fixture (pinned core DDL, the session and audit
// roles, the G2 seed) on that cluster, adds the provider_read login role
// with the grants below, and seeds provider configs and revisions for the
// active tenant and for a second active tenant whose every identifier
// carries the marker "xtn". Every sealed_secret is an ESK1-shaped envelope
// whose ciphertext field is a canary that must never reach a response, a
// log, a span, or a metric. The dest side is the production boot over
// authwrite pools on the three roles; the reference is the core-api-shaped
// mux over the database owner (g2Reference).

// authG6cFixtureDSNEnv names the fixture cluster DSN.
const authG6cFixtureDSNEnv = "ESHU_API_AUTH_G6C_PG_DSN"

// authG6cProviderReadRole is the role name the G6/G7 ruling (section 2)
// gives the class. The fixture suffixes it per run, as the G2 fixture
// suffixes its roles, so reruns on one cluster never collide.
const authG6cProviderReadRole = "eshu_api_authlib_provider_read"

// authG6cProviderReadGrants is the provider_read role's grant set: SELECT
// only, column level, derived from the pinned SQL the three routes run
// (core: internal/storage/postgres/identity_provider_config_reads.go
// selectProviderConfigsQuery, selectProviderConfigDetailQuery,
// selectProviderConfigRevisionsQuery; docs/decisions/auth-g6c-census.md).
// The two provider-config lines are the ruling's section 2 list verbatim,
// plus display_label and brand_preset on identity_provider_configs, which
// the list and detail reads select since coreserve v0.9.22 (core #12774,
// migration 499).
// The tenants line is the one recorded deviation: the list route's
// env-only SAML synthesis runs selectActiveSAMLProviderConfigQuery
// (core: internal/storage/postgres/identity_saml_sql.go), which joins
// tenants, whenever ESHU_SAML_PROVIDERS_JSON names a provider. No write
// anywhere; nothing on governance_audit_events. %[1]s is the role.
const authG6cProviderReadGrants = `
GRANT SELECT (provider_config_id, tenant_id, provider_kind, status, active_revision_id, created_at, updated_at,
  tombstoned_at, display_label, brand_preset) ON identity_provider_configs TO %[1]s;
GRANT SELECT (provider_config_id, revision_id, status, sealed_secret, configuration, created_at, activated_at,
  superseded_at) ON identity_provider_config_revisions TO %[1]s;
GRANT SELECT (tenant_id, status, tombstoned_at) ON tenants TO %[1]s;
`

// authG6cGrantedTables are the tables the census grants touch, the set
// TestFixture_AuthG6cCannotWrite proves read-only.
var authG6cGrantedTables = []string{"identity_provider_configs", "identity_provider_config_revisions", "tenants"}

// authG6cSecretColumns are the columns of the granted tables the role must
// never read: every provider-config hash, handle, and dedup column, and the
// tenant display handle.
var authG6cSecretColumns = map[string][]string{
	"identity_provider_configs": {
		"provider_key_hash", "issuer_hash", "metadata_url_hash", "entity_id_hash", "client_id_hash",
		"credential_handle", "duplicate_of_provider_config_id",
	},
	"identity_provider_config_revisions": {"configuration_hash", "metadata_hash", "metadata_handle", "credential_handle"},
	"tenants":                            {"display_handle_hash", "policy_revision_hash"},
}

// G6c fixture credentials (test-only). The other tenant's admin cookie
// and every other-tenant identifier carry the marker authG6cOtherMarker.
const (
	g6cCookieOther     = "g6c-cookie-xtn-admin"
	authG6cOtherMarker = "xtn"
)

// g6cSealedCanary is the ciphertext field of every seeded envelope. It
// must never appear in a response body, a log line, a span, or a metric.
const g6cSealedCanary = "g6cSealedCiphertextCanary"

// g6cConfigCanary marks every seeded configuration blob. The library
// returns configuration (it is non-secret) but no log line, span, or
// metric may carry it.
const g6cConfigCanary = "g6c-config-canary"

// g6cEnvelope is an ESK1-shaped envelope ("ESK1.<key_id>.<nonce>.<ct>"),
// the shape core's envelopeKeyID splits on.
func g6cEnvelope(keyID, tag string) string {
	return "ESK1." + keyID + ".nonce-" + tag + "." + g6cSealedCanary + "-" + tag
}

// g6cFingerprint is core's secret_fingerprint: the first 8 hex characters
// of the SHA-256 of the envelope text (core: identity_provider_config_reads.go
// fingerprintCiphertext).
func g6cFingerprint(envelope string) string {
	sum := sha256.Sum256([]byte(envelope))
	return hex.EncodeToString(sum[:])[:8]
}

// g6cFixture is the G2 fixture plus the provider_read role.
type g6cFixture struct {
	*g2Fixture
	providerReadRole string
	providerReadDSN  string
	authRole         string
	authDSN          string
}

// newG6cFixture builds the G2 fixture on ESHU_API_AUTH_G6C_PG_DSN, adds the
// provider_read role with the grants, and seeds the G6c rows.
func newG6cFixture(t *testing.T) *g6cFixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG6cFixtureDSNEnv)
	f := &g6cFixture{g2Fixture: g2, providerReadRole: authG6cProviderReadRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_")}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.providerReadRole, g2FixturePassword))
	// Registered after the G2 cleanups, so it runs first, while the
	// scratch database and the owner handle still exist.
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.providerReadRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.providerReadRole)
	})
	f.providerReadDSN = dsnWith(t, f.base, f.scratch, f.providerReadRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG6cProviderReadGrants, f.providerReadRole))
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
	mustExec(t, f.owner, fmt.Sprintf(authG6cProviderReadGrants, f.authRole))
	seedG6c(t, f.owner)
	return f
}

// seedG6c adds a second active tenant (t-xtn) with its own all-scope admin
// session, and for both tenants: an active OIDC config whose active
// revision carries a sealed envelope and a configuration and whose older
// revision is superseded, a draft config with no revision, a config whose
// active revision holds a non-ESK1 envelope (no key_id), and a tombstoned
// config.
func seedG6c(t *testing.T, db *sql.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	mustExec(t, db, `INSERT INTO tenants (tenant_id, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-xtn', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	mustExec(t, db, `INSERT INTO workspaces (tenant_id, workspace_id, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-xtn', 'w-1', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	subject := g2Hash("subject-u-xtn")
	mustExec(t, db, `INSERT INTO identity_users (user_id, subject_id_hash, status, created_at, updated_at)
VALUES ('u-xtn', $2, 'active', $1, $1)`, past, subject)
	mustExec(t, db, `INSERT INTO identity_tenant_memberships (tenant_id, workspace_id, user_id, status, membership_source,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-xtn', 'w-1', 'u-xtn', 'active', 'local', 'sha256:5eed0e1a', $1, $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_roles (tenant_id, role_id, role_key_hash, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-xtn', 'r-xtn-admin', 'rk-xtn', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_membership_roles (tenant_id, workspace_id, user_id, role_id, assignment_source, status,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-xtn', 'w-1', 'u-xtn', 'r-xtn-admin', 'local', 'active', 'sha256:5eed0e1a', $1, $1, $1)`, past)
	mustExec(t, db, `INSERT INTO browser_sessions (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash,
subject_class, policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_permission_features, issued_at,
last_seen_at, idle_expires_at, absolute_expires_at, created_at, updated_at)
VALUES ($1, $2, 't-xtn', 'w-1', $3, 'local_user', 'sha256:5eed0e1a', '["r-xtn-admin"]', true, false, '[]', $4, $4, $5, $6, $4, $4)`,
		g2Hash(g6cCookieOther), g2Hash("csrf-"+g6cCookieOther), subject, past, future, future.Add(24*time.Hour))
	for _, tn := range []struct{ tenant, tag string }{{"t-active", "act"}, {"t-xtn", authG6cOtherMarker}} {
		config := func(id, status string, active any, tomb any) {
			mustExec(t, db, `INSERT INTO identity_provider_configs (provider_config_id, tenant_id, provider_kind, provider_key_hash,
status, issuer_hash, client_id_hash, credential_handle, active_revision_id, created_at, updated_at, tombstoned_at)
VALUES ($1, $2, 'oidc', $3, $4, $5, $6, $7, $8, $9, $9, $10)`,
				id, tn.tenant, "pkh-"+id, status, g2Hash("issuer-"+id), g2Hash("client-"+id), "credential-handle-"+id, active, past, tomb)
		}
		revision := func(config, id, status, sealed string, created time.Time, activated, superseded any) {
			mustExec(t, db, `INSERT INTO identity_provider_config_revisions (provider_config_id, revision_id, status, configuration_hash,
metadata_hash, credential_handle, sealed_secret, configuration, created_at, activated_at, superseded_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
				config, id, status, g2Hash("cfg-"+config+id), g2Hash("meta-"+config+id), "rev-handle-"+config+id, sealed,
				`{"issuer":"https://idp.example/`+tn.tag+`","client_id":"`+g6cConfigCanary+`-`+tn.tag+`","scopes":["openid"]}`,
				created, activated, superseded)
		}
		active, draft, nokey, tomb := "pc-"+tn.tag, "pc-"+tn.tag+"-draft", "pc-"+tn.tag+"-nokey", "pc-"+tn.tag+"-tomb"
		config(active, "active", "rev-2", nil)
		revision(active, "rev-1", "superseded", g6cEnvelope("kid-old-"+tn.tag, tn.tag+"-1"), past, past, past.Add(time.Minute))
		revision(active, "rev-2", "active", g6cEnvelope("kid-"+tn.tag, tn.tag+"-2"), past.Add(time.Minute), past.Add(time.Minute), nil)
		config(draft, "draft", nil, nil)
		config(nokey, "active", "rev-1", nil)
		revision(nokey, "rev-1", "active", "not-an-envelope-"+g6cSealedCanary+"-"+tn.tag, past, past, nil)
		config(tomb, "active", "rev-1", past)
		revision(tomb, "rev-1", "active", g6cEnvelope("kid-tomb-"+tn.tag, tn.tag+"-t"), past, past, nil)
	}
}

// g6cFixtureEnv is the shared environment both sides read: the G2
// environment plus the provider_read DSN.
func g6cFixtureEnv(t *testing.T, f *g6cFixture) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}

// g6cDest boots one dest replica the production way and returns its
// handler, its library holder, and its pools.
func g6cDest(t *testing.T, core string, env map[string]string) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	return g6cDestLog(t, core, env, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// g6cDestLog is g6cDest with the boot, library, and request logs in log.
func g6cDestLog(t *testing.T, core string, env map[string]string, log *slog.Logger) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey).WithTelemetry(api.NewTelemetry(log))
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, log)
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g6c == nil {
		t.Fatal("dest boot did not mount the G6c library")
	}
	return srv.Handler(""), lib, pools
}
