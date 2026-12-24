// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authread

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// fakeAuthRows is one canned result page behind the Pool seam: the
// P-READ proof runs the real production store over this pool. The
// proof drives Next/Scan/Err/Close only; the pgx.Rows remainder
// stays inert (TypeMap included for the pgx v5.11 Rows shape). The
// require_sso gate read scans a single bool instead of the
// (id, kind) pair: ssoMode switches Scan to that shape and ssoVal
// is the canned flag.
type fakeAuthRows struct {
	ids   []string
	kinds []string
	// labels and presets are the optional display_label and
	// brand_preset columns (core #12774); a missing entry scans as the
	// COALESCE'd empty string.
	labels  []string
	presets []string
	pos     int
	scanErr error
	rowsErr error
	ssoMode bool
	ssoVal  bool
}

func (r *fakeAuthRows) Next() bool {
	if r.pos < len(r.ids) {
		r.pos++
		return true
	}
	return false
}

func (r *fakeAuthRows) Scan(dest ...any) error {
	if r.scanErr != nil {
		return r.scanErr
	}
	if r.pos == 0 || r.pos > len(r.ids) {
		return errors.New("authread: fake scan with no row")
	}
	if r.ssoMode {
		flag, ok := dest[0].(*bool)
		if !ok {
			return errors.New("authread: fake scan wants (*bool) in sso mode")
		}
		*flag = r.ssoVal
		return nil
	}
	if len(dest) != 4 {
		return errors.New("authread: fake scan wants (id, kind, display_label, brand_preset)")
	}
	cols := make([]*string, len(dest))
	for i, d := range dest {
		col, ok := d.(*string)
		if !ok {
			return errors.New("authread: fake scan wants four *string columns")
		}
		cols[i] = col
	}
	*cols[0] = r.ids[r.pos-1]
	*cols[1] = r.kinds[r.pos-1]
	*cols[2] = fakeColumn(r.labels, r.pos-1)
	*cols[3] = fakeColumn(r.presets, r.pos-1)
	return nil
}

// fakeColumn returns values[i], or "" (the COALESCE'd NULL) past its end.
func fakeColumn(values []string, i int) string {
	if i < len(values) {
		return values[i]
	}
	return ""
}

func (r *fakeAuthRows) Err() error { return r.rowsErr }

func (r *fakeAuthRows) Close() {}

// The pgx.Rows remainder: inert, like the admin lanes' fakes.
func (r *fakeAuthRows) CommandTag() pgconn.CommandTag { return pgconn.CommandTag{} }

func (r *fakeAuthRows) FieldDescriptions() []pgconn.FieldDescription { return nil }

func (r *fakeAuthRows) Values() ([]any, error) { return nil, nil }

func (r *fakeAuthRows) RawValues() [][]byte { return nil }

func (r *fakeAuthRows) Conn() *pgx.Conn { return nil }

func (r *fakeAuthRows) TypeMap() *pgtype.Map { return nil }

// fakeAuthPool binds canned rows (or a canned query error) behind
// the Pool seam and records the query text and args it was called
// with.
type fakeAuthPool struct {
	rows  *fakeAuthRows
	err   error
	query string
	args  []any
}

func (p *fakeAuthPool) Query(_ context.Context, sql string, args ...any) (Rows, error) {
	p.query = sql
	p.args = args
	if p.err != nil {
		return nil, p.err
	}
	return p.rows, nil
}

func (p *fakeAuthPool) Close() {}

// TestStore_ProjectsThreeKindsSkipsUnknown pins the projection: the
// three login-facing kinds project with the core-identical labels,
// an unknown kind stays off the pre-auth surface, and the tenant
// travels as the only bind arg.
func TestStore_ProjectsThreeKindsSkipsUnknown(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{
		ids:   []string{"p-oidc", "p-saml", "p-gh", "p-weird"},
		kinds: []string{"external_oidc", "external_saml", "external_github", "external_ldap"},
	}}
	store := NewStoreFromPool(pool)

	rec := &storespans.RecordingStoreSpans{}
	ctx := storespans.WithStoreSpanRecorder(context.Background(), rec)
	items, err := store.ListLoginProviders(ctx, "tenant_a")
	if err != nil {
		t.Fatalf("ListLoginProviders error = %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("providers = %v, want the 3 known kinds (unknown skipped)", items)
	}
	want := map[string][3]string{
		"p-oidc": {"Single sign-on (OIDC)", "oidc", "oidc"},
		"p-saml": {"Single sign-on (SAML)", "saml", "saml"},
		"p-gh":   {"GitHub", "github", "github"},
	}
	for _, item := range items {
		exp, known := want[item.ProviderConfigID]
		if !known {
			t.Fatalf("unexpected provider id %q in %v", item.ProviderConfigID, items)
		}
		if item.DisplayLabel != exp[0] || item.ProviderKind != exp[1] || item.IconHint != exp[2] {
			t.Fatalf("provider %q = %+v, want label/kind/hint %v", item.ProviderConfigID, item, exp)
		}
	}
	if len(pool.args) != 3 || pool.args[0] != "tenant_a" || pool.args[1] != 501 || pool.args[2] != 0 {
		t.Fatalf("query args = %v, want exactly [tenant_a 501 0] (tenant-scoped core first page)", pool.args)
	}
	spans := rec.Snapshot()
	if len(spans) != 1 || spans[0].System != storespans.StoreSystemPostgreSQL || spans[0].Operation != storespans.StoreOpRead {
		t.Fatalf("store spans = %v, want exactly one postgresql/read span", spans)
	}
}

// TestStore_QueryShapePinsGuardrails pins the SQL guardrails: the
// tenant as the first of exactly three bind markers (tenant, page
// limit, page offset), the active-and-not-tombstoned filter, and the
// core v0.9.22 LIMIT/OFFSET page.
func TestStore_QueryShapePinsGuardrails(t *testing.T) {
	t.Parallel()

	for _, clause := range []string{
		"FROM identity_provider_configs",
		"tenant_id = $1",
		"status = 'active'",
		"tombstoned_at IS NULL",
		"LIMIT $2 OFFSET $3",
	} {
		if !strings.Contains(listActiveProvidersQuery, clause) {
			t.Fatalf("store SQL missing %q:\n%s", clause, listActiveProvidersQuery)
		}
	}
	if got := strings.Count(listActiveProvidersQuery, "$"); got != 3 {
		t.Fatalf("store SQL has %d bind markers, want exactly 3 (tenant, limit, offset)", got)
	}
}

// TestStore_EmptyTenantFailsClosed pins that an empty tenant never
// reaches the pool: the call fails before any query.
func TestStore_EmptyTenantFailsClosed(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{}}
	store := NewStoreFromPool(pool)
	if _, err := store.ListLoginProviders(context.Background(), "  "); err == nil {
		t.Fatal("ListLoginProviders with blank tenant = nil, want a usage error")
	}
	if pool.query != "" {
		t.Fatalf("pool queried %q on blank tenant, want zero contact", pool.query)
	}
}

// TestStore_QueryErrorFailsClosedNoSpan pins that a pool failure
// surfaces as an error with no span: the lane fails closed and the
// harness error legs stay span-silent.
func TestStore_QueryErrorFailsClosedNoSpan(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{err: errors.New("pool: connection refused")}
	store := NewStoreFromPool(pool)
	rec := &storespans.RecordingStoreSpans{}
	ctx := storespans.WithStoreSpanRecorder(context.Background(), rec)
	if _, err := store.ListLoginProviders(ctx, "tenant_a"); err == nil {
		t.Fatal("ListLoginProviders on pool failure = nil, want an error")
	}
	if got := len(rec.Snapshot()); got != 0 {
		t.Fatalf("store spans = %d, want 0 on the failure path", got)
	}
}

// TestStore_NilPoolFailsClosed pins the unconfigured lane: a Store
// with no pool answers an error, never a nil dereference.
func TestStore_NilPoolFailsClosed(t *testing.T) {
	t.Parallel()

	var store *Store
	if _, err := store.ListLoginProviders(context.Background(), "tenant_a"); err == nil {
		t.Fatal("nil Store ListLoginProviders = nil, want the not-configured error")
	}
	if _, err := NewStoreFromPool(nil).ListLoginProviders(context.Background(), "tenant_a"); err == nil {
		t.Fatal("nil-pool Store ListLoginProviders = nil, want the not-configured error")
	}
}

// TestStore_LiveScratchProvesReadPath is the env-gated binary proof:
// with a scratch-database DSN mounted, the real store reads live
// rows through a real pool with the exact production SQL. It runs
// only when the fixture environment sets ESHU_TEST_PG_DSN;
// otherwise it skips, per the adminread binary convention. The
// scratch database carries a faithful identity_provider_configs
// shape (the queried columns only), and the test drops it.
func TestStore_LiveScratchProvesReadPath(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: binary reader proof needs a live database")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer admin.Close()

	scratch := fmt.Sprintf("authread_binary_proof_%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)")
	}()
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("fixture DSN is not a URL DSN: %v", err)
	}
	u.Path = "/" + scratch
	dsn := u.String()
	scratchPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	defer scratchPool.Close()
	if _, err := scratchPool.Exec(ctx, `CREATE TABLE identity_provider_configs (
    provider_config_id TEXT PRIMARY KEY, provider_kind TEXT NOT NULL,
    tenant_id TEXT NOT NULL, status TEXT NOT NULL,
    tombstoned_at TIMESTAMPTZ NULL, display_label TEXT NULL,
    brand_preset TEXT NULL)`); err != nil {
		t.Fatalf("create identity_provider_configs: %v", err)
	}
	if _, err := scratchPool.Exec(ctx, `INSERT INTO identity_provider_configs
    (provider_config_id, provider_kind, tenant_id, status, tombstoned_at, display_label, brand_preset)
    VALUES
    ('live-oidc', 'external_oidc', 'live_t', 'active', NULL, 'Acme SSO', 'okta'),
    ('live-saml', 'external_saml', 'live_t', 'active', NULL, NULL, NULL),
    ('live-off', 'external_oidc', 'live_t', 'disabled', NULL, NULL, NULL),
    ('live-tomb', 'external_oidc', 'live_t', 'active', now(), NULL, NULL),
    ('live-other', 'external_oidc', 'other_t', 'active', NULL, NULL, NULL)`); err != nil {
		t.Fatalf("seed identity_provider_configs: %v", err)
	}

	store, closeStore := newLiveStore(t, dsn)
	defer closeStore()
	items, err := store.ListLoginProviders(ctx, "live_t")
	if err != nil {
		t.Fatalf("ListLoginProviders on scratch: %v", err)
	}
	if len(items) != 2 || items[0].ProviderConfigID != "live-oidc" || items[1].ProviderConfigID != "live-saml" {
		t.Fatalf("live providers = %+v, want [live-oidc live-saml] in kind order", items)
	}
	if items[0].DisplayLabel != "Acme SSO" || items[0].IconHint != "okta" ||
		items[1].DisplayLabel != "Single sign-on (SAML)" || items[1].IconHint != "saml" {
		t.Fatalf("live branding = %+v, want the stored OIDC branding and the generic SAML defaults", items)
	}
	page, truncated, err := store.ListLoginProvidersPage(ctx, "live_t", 1, 0)
	if err != nil || len(page) != 1 || !truncated || page[0].ProviderConfigID != "live-oidc" {
		t.Fatalf("live page(1, 0) = %+v truncated %v err %v, want [live-oidc] truncated", page, truncated, err)
	}
}

// newLiveStore opens the cohesive read pool (#889) over dsn through
// internal/pgpools and binds the store to it, mirroring production.
// The returned close func closes the pools.
func newLiveStore(t *testing.T, dsn string) (*Store, func()) {
	t.Helper()
	dsn = liveReaderDSN(t, dsn)
	cfg, err := pgpools.LoadConfig(func(key string) string {
		switch key {
		case pgpools.ReadDSNEnv:
			return dsn
		case pgpools.ReadMaxConnsEnv:
			return "4"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("pgpools.LoadConfig: %v", err)
	}
	pools, err := pgpools.Open(cfg, pgpools.OpenOptions{})
	if err != nil {
		t.Fatalf("pgpools.Open: %v", err)
	}
	db, ok := pools.DB(pgpools.Read)
	if !ok {
		t.Fatal("pgpools: read pool not configured")
	}
	return NewStoreFromSQLDB(db), func() { _ = pools.Close() }
}

// liveReaderDSN creates a least-privilege login role in the
// scratch database dsn names (SELECT on its tables, nothing else)
// and returns that role's DSN: the pinned pgpools pool refuses the
// scratch owner, who is the fixture superuser (#889 Phase 3).
func liveReaderDSN(t *testing.T, dsn string) string {
	t.Helper()
	ctx := context.Background()
	owner, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open scratch owner pool: %v", err)
	}
	defer owner.Close()
	role := fmt.Sprintf("live_reader_%d", time.Now().UTC().UnixNano())
	password := fmt.Sprintf("pw_%d", time.Now().UTC().UnixNano())
	var dbName string
	if err := owner.QueryRow(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
		t.Fatalf("current_database: %v", err)
	}
	for _, stmt := range []string{
		fmt.Sprintf("CREATE ROLE %s LOGIN NOSUPERUSER PASSWORD '%s'", role, password),
		"GRANT CONNECT ON DATABASE " + dbName + " TO " + role,
		"GRANT USAGE ON SCHEMA public TO " + role,
		"GRANT SELECT ON ALL TABLES IN SCHEMA public TO " + role,
	} {
		if _, err := owner.Exec(ctx, stmt); err != nil {
			t.Fatalf("reader role setup %q: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		clean, err := pgxpool.New(ctx, dsn)
		if err != nil {
			t.Errorf("cleanup owner pool: %v", err)
			return
		}
		defer clean.Close()
		_, _ = clean.Exec(ctx, "DROP OWNED BY "+role)
		_, _ = clean.Exec(ctx, "DROP ROLE IF EXISTS "+role)
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse scratch DSN: %v", err)
	}
	u.User = url.UserPassword(role, password)
	return u.String()
}
