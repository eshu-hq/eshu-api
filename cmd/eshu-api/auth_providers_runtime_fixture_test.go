// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/authread"
)

// TestFixture_AuthG2LoginKindsUnderReaderGrants runs both providers
// listings (unrestricted and kind-restricted, eshu-hq/eshu-api#860) on a
// throwaway PostgreSQL as a role holding exactly the documented
// eshu_api_auth_read column grants on identity_provider_configs, over the
// pinned core DDL. It proves the provider_kind = ANY($4) predicate binds a
// Go []string, needs no new grant, and pages exactly. It skips unless
// ESHU_API_AUTH_G2_PG_DSN names the fixture cluster.
func TestFixture_AuthG2LoginKindsUnderReaderGrants(t *testing.T) {
	f := newG2Fixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, row := range []struct {
		id, kind string
		tomb     any
	}{
		{"gh-1", "external_github", nil},
		{"oidc-1", "external_oidc", nil},
		{"oidc-2", "external_oidc", nil},
		{"oidc-3", "external_oidc", nil},
		{"saml-1", "external_saml", nil},
		{"saml-tomb", "external_saml", now},
	} {
		mustExec(t, f.owner, `INSERT INTO identity_provider_configs (provider_config_id, tenant_id, provider_kind, provider_key_hash,
status, created_at, updated_at, tombstoned_at) VALUES ($1, 't-active', $2, $3, 'active', $4, $4, $5)`,
			row.id, row.kind, "pkh-"+row.id, now, row.tomb)
	}

	role := fmt.Sprintf("authread_%d_%d", os.Getpid(), now.UnixNano()%1_000_000_000)
	admin, err := sql.Open("pgx", f.base)
	if err != nil {
		t.Fatalf("open fixture cluster: %v", err)
	}
	var store *authread.Store
	var readerDB *sql.DB
	t.Cleanup(func() {
		store.Close()
		if readerDB != nil {
			_ = readerDB.Close()
		}
		_, _ = f.owner.ExecContext(context.Background(), "REVOKE ALL ON identity_provider_configs FROM "+role)
		_, _ = admin.ExecContext(context.Background(), "DROP ROLE IF EXISTS "+role)
		_ = admin.Close()
	})
	mustExec(t, admin, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER", role, g2FixturePassword))
	mustExec(t, f.owner, fmt.Sprintf(`GRANT SELECT (provider_config_id, provider_kind, tenant_id, status, tombstoned_at,
    display_label, brand_preset) ON identity_provider_configs TO %s`, role))
	readerDB, err = sql.Open("pgx", dsnWith(t, f.base, f.scratch, role, g2FixturePassword))
	if err != nil {
		t.Fatalf("open reader role DB: %v", err)
	}
	readerDB.SetMaxOpenConns(1)
	store = authread.NewStoreFromSQLDB(readerDB)
	if store == nil {
		t.Fatal("authread.NewStoreFromSQLDB as the reader role: nil store")
	}

	for _, tc := range []struct {
		name  string
		store *authread.Store
		want  [][]string
	}{
		{"unrestricted", store, [][]string{{"gh-1", "oidc-1"}, {"oidc-2", "oidc-3"}, {"saml-1"}}},
		{"saml and github unmounted", store.WithLoginRuntime(authread.LoginRuntime{}), [][]string{{"oidc-1", "oidc-2"}, {"oidc-3"}}},
		{"saml live", store.WithLoginRuntime(authread.LoginRuntime{SAML: true}), [][]string{{"oidc-1", "oidc-2"}, {"oidc-3", "saml-1"}}},
		{"github live", store.WithLoginRuntime(authread.LoginRuntime{GitHub: true}), [][]string{{"gh-1", "oidc-1"}, {"oidc-2", "oidc-3"}}},
		{"both live", store.WithLoginRuntime(authread.LoginRuntime{SAML: true, GitHub: true}), [][]string{{"gh-1", "oidc-1"}, {"oidc-2", "oidc-3"}, {"saml-1"}}},
	} {
		var got [][]string
		for offset := 0; ; offset += 2 {
			items, truncated, err := tc.store.ListLoginProvidersPage(context.Background(), "t-active", 2, offset)
			if err != nil {
				t.Fatalf("%s: page at %d: %v", tc.name, offset, err)
			}
			var ids []string
			for _, item := range items {
				ids = append(ids, item.ProviderConfigID)
			}
			got = append(got, ids)
			if !truncated || len(got) > 5 {
				break
			}
		}
		if !slices.EqualFunc(got, tc.want, slices.Equal[[]string]) {
			t.Errorf("%s: pages = %v, want %v", tc.name, got, tc.want)
		}
	}
}
