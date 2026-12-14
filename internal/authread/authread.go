// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package authread is the SELECT-only reader-role PG store behind
// the flag-gated G1 providers compute lane (satellite
// eshu-hq/eshu-api#191). It implements the pinned coreserve
// AuthProviderStore port over one bounded SELECT, issuing no
// writes, no DDL, and no lock or advisory calls — every query is
// grantable to a read-only role, which is the constraint this
// package exists to hold:
//
//   - the tables touched are identity_provider_configs (provider
//     rows), identity_sign_in_policies (the single require_sso
//     flag behind the per-tenant SSO gate AND the flag-ON public
//     sign-in-policy read — satellite eshu-hq/eshu-api#196, same
//     column, same single-column point lookup, no new grant), and
//     identity_bootstrap_credentials (the setup_completed_at seal
//     behind the flag-ON setup-state read — satellite
//     eshu-hq/eshu-api#195, core #12776 — EXISTS-only, no credential
//     column selected),
//     SELECT only, each scoped to a fixed slot;
//   - the only columns read are provider_config_id, provider_kind,
//     and the operator-chosen login-button branding (display_label,
//     brand_preset; core #12774, migration 499) for the listing,
//     plus require_sso for the gate and the public policy read — no
//     domain, metadata URL, entity ID, secret, or group name ever
//     leaves the row, matching the core listActiveLoginProviders
//     projection the lane mirrors and the core selectSignInPolicy
//     require_sso projection both readers mirror. The setup-state
//     read selects NO column at all: the EXISTS predicate names
//     setup_completed_at (the seal) but the value never leaves the
//     row — no sealed_credential, key_id, or hash is ever projected,
//     and the lane holds no DEK and no keyring;
//   - the display label and icon hint derive in Go through
//     internal/authbrand (a byte-identical copy of the core package):
//     a stored display_label or brand_preset reaches the pre-auth
//     surface only when it still passes the authbrand rules (at most
//     64 printable characters, no angle brackets or control or
//     format characters; a preset that fits the kind), and otherwise
//     the generic protocol label and icon serve, exactly as the core
//     adapter's coreLoginProviderItem does. The listing pages with the
//     core LIMIT limit+1 / OFFSET probe (ListLoginProvidersPage), so
//     the pinned handler serves the core lower-bound page shape;
//   - a store built with WithLoginRuntime (authread_kinds.go,
//     eshu-hq/eshu-api#860) lists only the login kinds whose runtime
//     the process serves: external_oidc always, external_saml and
//     external_github only when their login runtime is live. The
//     filter is one extra predicate on the already-granted
//     provider_kind column, inside the SQL, so paging stays exact.
//
// Reader wiring (out-of-band, never in serving pods):
//
//	CREATE ROLE eshu_api_auth_read WITH LOGIN;
//	GRANT CONNECT ON DATABASE <core> TO eshu_api_auth_read;
//	GRANT USAGE ON SCHEMA public TO eshu_api_auth_read;
//	GRANT SELECT (provider_config_id, provider_kind, tenant_id, status, tombstoned_at,
//	    display_label, brand_preset)
//	    ON identity_provider_configs TO eshu_api_auth_read;
//	GRANT SELECT (tenant_id, require_sso)
//	    ON identity_sign_in_policies TO eshu_api_auth_read;
//	GRANT SELECT (tenant_id, workspace_id, setup_completed_at)
//	    ON identity_bootstrap_credentials TO eshu_api_auth_read;
//
// The grants are column-level, scoped to the columns the queries
// reference. PostgreSQL requires SELECT privilege on every column a
// query references, WHERE clause included, not only on projected
// ones: the setup-state predicate tests setup_completed_at (core
// migration 500), so the role needs SELECT on that column even though
// the value is never projected. Since coreserve v0.9.22 the listing
// also projects display_label and brand_preset (core migration 499),
// so a role provisioned before that pin needs
// GRANT SELECT (display_label, brand_preset) ON identity_provider_configs
// before the binary rolls out, or the providers lane answers the local
// 503. The setup-state query no longer references
// consumed_at or sealed_credential; a role granted those for the
// earlier seal predicate keeps working and can drop them. The key_id
// and hash columns of identity_bootstrap_credentials are never
// granted, so the role cannot read them through any query.
//
// The serving pods authenticate AS that role with a per-role
// password granted via the secret store; the DSN travels by
// environment only (ESHU_API_AUTH_READ_DSN), never by flag. Any
// future column that needs more than SELECT stops here and
// escalates — this package never takes writer credentials.
//
// Pool sizing shares the replica-line budget with the admin reader
// (see internal/adminread): PerReplicaMaxConns (default 5) x
// (MaxReplicas 1 + SurgeReplicas 1) + CoreAPIBudget 0 + Headroom 10
// <= ServerMaxConnections 100. NewStore validates that arithmetic
// and fails closed on any violation, so an oversized
// ESHU_API_AUTH_READ_MAX_CONNS refuses to start instead of
// overrunning the server ceiling. The two reader pools (admin +
// auth) are separately pooled, jointly budgeted: anonymous pre-auth
// traffic must never borrow the admin lane's connections, and the
// boot refuses a combined ceiling that overflows the server budget
// (see cmd/eshu-api).
package authread

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/authbrand"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Environment inputs for the reader-role DSN config. The DSN
// travels by environment only (secretKeyRef-mounted, never a flag or
// a default); an empty value fails closed and the lane answers the
// local 503 until the operator mounts it.
const (
	// AuthReadDSNEnv names the reader-role DSN variable.
	AuthReadDSNEnv = "ESHU_API_AUTH_READ_DSN"
	// AuthReadMaxConnsEnv optionally overrides the per-replica pool
	// ceiling. Empty keeps DefaultMaxConns; any other value must
	// parse to a positive integer inside the census budget.
	AuthReadMaxConnsEnv = "ESHU_API_AUTH_READ_MAX_CONNS"
)

// DefaultMaxConns is the per-replica reader-pool ceiling, sized
// with the admin reader (see the package doc): 5 x (1 + 1) + 0 + 10
// = 20 <= 100 at ops-qa scale.
const DefaultMaxConns = 5

// Census-pinned replica-line budget inputs (ops-qa scale, carried
// from the adminread lane): replicas=1, surge=1, no HPA; the lane
// rides the read replica and keeps the same ops headroom of 10.
const (
	budgetServerMaxConns = 100
	budgetCoreAPIBudget  = 0
	budgetHeadroom       = 10
	budgetMaxReplicas    = 1
	budgetSurgeReplicas  = 1
)

// openTimeout bounds pool establishment at startup: a hanging
// database must fail the boot fast, not stall the serving pod.
const openTimeout = 5 * time.Second

// Config is the bounded reader-role DSN config. DSN authenticates
// as the SELECT-only role; MaxConns of 0 keeps DefaultMaxConns.
type Config struct {
	DSN      string
	MaxConns int32
}

// LoadConfigFromEnv reads the reader-role DSN config from the
// environment. An empty DSN fails closed; an explicit MaxConns must
// parse to a positive integer inside the census budget — anything
// else fails closed instead of starting an unbounded or oversized
// pool.
func LoadConfigFromEnv(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	dsn := strings.TrimSpace(getenv(AuthReadDSNEnv))
	if dsn == "" {
		return Config{}, fmt.Errorf("authread: credential %s unset, refusing to start", AuthReadDSNEnv)
	}
	maxConns := int32(DefaultMaxConns)
	if raw := strings.TrimSpace(getenv(AuthReadMaxConnsEnv)); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			return Config{}, fmt.Errorf("authread: %s = %q is not a positive integer, refusing to start", AuthReadMaxConnsEnv, raw)
		}
		maxConns = int32(parsed)
	}
	cfg := Config{DSN: dsn, MaxConns: maxConns}
	if err := ReaderBudget(int(maxConns)).Validate(); err != nil {
		return Config{}, fmt.Errorf("authread: %w", err)
	}
	return cfg, nil
}

// ReaderBudget builds the census-recorded replica-line budget for a
// per-replica ceiling: the same global arithmetic poolbudget
// Budget enforces, with the census-pinned inputs above.
func ReaderBudget(maxConns int) poolbudget.Budget {
	return poolbudget.Budget{
		ServerMaxConnections: budgetServerMaxConns,
		CoreAPIBudget:        budgetCoreAPIBudget,
		Headroom:             budgetHeadroom,
		MaxReplicas:          budgetMaxReplicas,
		SurgeReplicas:        budgetSurgeReplicas,
		PerReplicaMaxConns:   maxConns,
	}
}

// Pool is the query surface Store reads through: *pgxpool.Pool in
// production, fakes in unit tests. It mirrors the core reader seam:
// the store owns the SQL, the pool owns the wire. It is exported so
// the zero-core proof can drive the real store read path over a
// fake pool without a live database.
type Pool interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Close()
}

// Store is the reader-role PG AuthProviderStore: one pool
// authenticated as the SELECT-only role, serving the bounded
// active-providers listing. It satisfies
// coreserve.AuthProviderStore.
type Store struct {
	pool Pool
	// kinds is the eligible provider_kind set from WithLoginRuntime
	// (authread_kinds.go), or nil for the unrestricted listing.
	kinds []string
}

// newStore binds an open pool. Production opens its pool through
// NewStore; the zero-core proof binds a fake pool through
// NewStoreFromPool to prove the real read path without a live
// database.
func newStore(p Pool) *Store {
	return &Store{pool: p}
}

// NewStoreFromPool binds an already-open pool. Production opens its
// pool through NewStore; the proof harness binds a fake pool here
// so the P-READ span evidence can only come from the real store
// read path, never from a fake AuthProviderStore.
func NewStoreFromPool(p Pool) *Store {
	return newStore(p)
}

// NewStore opens the reader pool and fails closed on any sizing,
// parse, dial, or ping failure. The pool authenticates as the
// SELECT-only role from cfg; MaxConns of 0 keeps DefaultMaxConns.
func NewStore(ctx context.Context, cfg Config) (*Store, error) {
	if strings.TrimSpace(cfg.DSN) == "" {
		return nil, fmt.Errorf("authread: reader DSN is unset, refusing to start (set %s)", AuthReadDSNEnv)
	}
	maxConns := cfg.MaxConns
	if maxConns == 0 {
		maxConns = DefaultMaxConns
	}
	if err := ReaderBudget(int(maxConns)).Validate(); err != nil {
		return nil, fmt.Errorf("authread: %w", err)
	}
	poolCfg, err := pgxpool.ParseConfig(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("authread: parse reader DSN: %w", err)
	}
	poolCfg.MaxConns = maxConns
	opened, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("authread: open reader pool: %w", err)
	}
	openCtx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	if err := opened.Ping(openCtx); err != nil {
		opened.Close()
		return nil, fmt.Errorf("authread: ping reader pool: %w", err)
	}
	return newStore(opened), nil
}

// Close drains the reader pool. The binary holds the store for the
// process lifetime, so this runs at shutdown only.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// listActiveProvidersQuery selects the active OIDC, SAML, and GitHub
// provider rows scoped to a single tenant for the pre-auth
// discovery read, mirroring the core listActiveLoginProvidersQuery
// (core storage/postgres/identity_admin_reads_providers.go at
// coreserve v0.9.22: identity_provider_configs, same kinds, same
// active-and-not-tombstoned filter, same kind-then-id order, same
// LIMIT/OFFSET page). Scoping to one tenant prevents cross-tenant
// provider enumeration by anonymous callers. Only the two
// identifiers and the operator-chosen login-button branding
// (display_label, brand_preset; core #12774) are selected: no
// domain, metadata URL, entity ID, or credential handle ever leaves
// the row, and the branding is re-validated through authbrand
// before it reaches the item.
const listActiveProvidersQuery = `SELECT
    provider_config_id,
    provider_kind,
    COALESCE(display_label, ''),
    COALESCE(brand_preset, '')
FROM identity_provider_configs
WHERE tenant_id = $1
  AND provider_kind IN ('external_oidc', 'external_saml', 'external_github')
  AND status = 'active'
  AND tombstoned_at IS NULL
ORDER BY provider_kind ASC, provider_config_id ASC
LIMIT $2 OFFSET $3
`

// Page bounds mirroring the core coreAuthProviderListStore
// ListLoginProvidersPage (core internal/core/auth/adapters_authproviders.go
// at coreserve v0.9.22): a non-positive limit is 100, a larger one is
// held to 500, and the offset is held to [0, 10000]. The unpaged
// ListLoginProviders reads the core 500-row first page.
const (
	defaultProviderPageLimit = 100
	maxProviderPageLimit     = 500
	maxProviderPageOffset    = 10000
)

// ListLoginProviders returns the tenant's first page of active login
// providers (at most 500), projected to the auth-safe coreserve
// shape, the way the core adapter's unpaged read does. The pinned
// handler prefers ListLoginProvidersPage; this method keeps the
// coreserve.AuthProviderStore port satisfied.
func (s *Store) ListLoginProviders(ctx context.Context, tenantID string) ([]coreserve.AuthProviderItem, error) {
	items, _, err := s.ListLoginProvidersPage(ctx, tenantID, maxProviderPageLimit, 0)
	return items, err
}

// ListLoginProvidersPage returns one bounded offset page of the
// tenant's active login providers and whether more rows follow. It
// probes with LIMIT limit+1 like the core adapter, so a tenant with
// more providers than one page paginates instead of truncating
// silently, and the pinned coreserve handler serves the same
// lower-bound page shape core serves. An empty tenant is a usage
// error (the library never calls with one: the handler resolves the
// default tenant first); a nil pool is the unconfigured lane.
// Unknown provider kinds are skipped. A store from WithLoginRuntime
// binds the eligible kinds into the query, so the probe pages over
// eligible rows only.
func (s *Store) ListLoginProvidersPage(
	ctx context.Context,
	tenantID string,
	limit, offset int,
) ([]coreserve.AuthProviderItem, bool, error) {
	if s == nil || s.pool == nil {
		return nil, false, fmt.Errorf("authread: store is not configured")
	}
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return nil, false, fmt.Errorf("authread: tenant_id is required for login provider listing")
	}
	if limit <= 0 {
		limit = defaultProviderPageLimit
	} else if limit > maxProviderPageLimit {
		limit = maxProviderPageLimit
	}
	offset = min(max(offset, 0), maxProviderPageOffset)
	query, args := s.listingQuery(tenantID, limit+1, offset)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("authread: list active login providers: %w", err)
	}
	defer rows.Close()
	items, err := scanProviderRows(rows)
	if err != nil {
		return nil, false, err
	}
	// The P-READ span evidence (satellite eshu-hq/eshu-api#191): one
	// finished postgresql/read span per successful reader query,
	// recorded through the request context. Outside an instrumented
	// chain the emit is a no-op, so the serving path stays safe with
	// no recorder attached.
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      "auth providers list",
	})
	truncated := len(items) > limit
	if truncated {
		items = items[:limit]
	}
	if items == nil {
		items = []coreserve.AuthProviderItem{}
	}
	return items, truncated, nil
}

// providerRows is the minimal row cursor scanProviderRows reads:
// real pgx rows satisfy it, and tests drive the scan without a live
// database through it.
type providerRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// scanProviderRows folds queried rows into the auth-safe shape,
// skipping unknown provider kinds. Labels and icon hints derive
// through authbrand exactly as the core adapter's
// coreLoginProviderItem does: a stored display_label or brand_preset
// that passes today's rules is kept, anything else falls back to the
// generic protocol label and icon, so a row edited outside the admin
// API cannot push unsafe text onto the anonymous login page.
func scanProviderRows(rows providerRows) ([]coreserve.AuthProviderItem, error) {
	var items []coreserve.AuthProviderItem
	for rows.Next() {
		var id, kind, label, preset string
		if err := rows.Scan(&id, &kind, &label, &preset); err != nil {
			return nil, fmt.Errorf("authread: scan active login provider item: %w", err)
		}
		item, ok := projectProviderItem(id, kind, label, preset)
		if !ok {
			continue
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("authread: list active login providers: %w", err)
	}
	return items, nil
}

// projectProviderItem maps one (id, core provider_kind, display_label,
// brand_preset) row to the auth-safe item. Only the three
// login-facing kinds project; every other kind reports false and
// stays off the pre-auth surface.
func projectProviderItem(id, kind, label, preset string) (coreserve.AuthProviderItem, bool) {
	displayLabel := authbrand.DisplayLabel(kind, label)
	if displayLabel == "" {
		return coreserve.AuthProviderItem{}, false
	}
	return coreserve.AuthProviderItem{
		ProviderConfigID: id,
		DisplayLabel:     displayLabel,
		ProviderKind:     strings.TrimPrefix(canonicalProviderKind(kind), "external_"),
		IconHint:         authbrand.IconHint(kind, preset),
	}, true
}

// canonicalProviderKind maps the short API spelling of a login-facing
// kind to the stored long form; any other value passes through.
func canonicalProviderKind(kind string) string {
	switch kind {
	case "oidc", "saml", "github":
		return "external_" + kind
	default:
		return kind
	}
}
