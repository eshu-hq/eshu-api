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
//     identity_bootstrap_credentials (the seal signal behind the
//     flag-ON setup-state read — satellite eshu-hq/eshu-api#195,
//     EXISTS-only, no credential column selected),
//     SELECT only, each scoped to a fixed slot;
//   - the only columns read are provider_config_id and
//     provider_kind for the listing, plus require_sso for the gate
//     and the public policy read — no domain, metadata URL, entity
//     ID, secret, or group name ever leaves the row, matching the
//     core listActiveLoginProviders projection the lane mirrors and
//     the core selectSignInPolicy require_sso projection both
//     readers mirror. The setup-state read selects NO column at
//     all: the EXISTS predicate names sealed_credential (the seal
//     needs the unconsumed-and-nonempty test) but the value never
//     leaves the row — no sealed_credential, key_id, or hash is
//     ever projected, and the lane holds no DEK and no keyring;
//   - the display label and kind normalization re-derive in Go
//     from provider_kind (never echoed from a stored name), so no
//     operator-chosen string reaches the pre-auth surface.
//
// Reader wiring (out-of-band, never in serving pods):
//
//	CREATE ROLE eshu_api_auth_read WITH LOGIN;
//	GRANT CONNECT ON DATABASE <core> TO eshu_api_auth_read;
//	GRANT USAGE ON SCHEMA public TO eshu_api_auth_read;
//	GRANT SELECT ON identity_provider_configs TO eshu_api_auth_read;
//	GRANT SELECT ON identity_sign_in_policies TO eshu_api_auth_read;
//	GRANT SELECT ON identity_bootstrap_credentials TO eshu_api_auth_read;
//	(The setup-state EXISTS predicate tests sealed_credential, so
//	the predicate needs the column privilege even though the value
//	is never selected — the grant stays table-level SELECT, the
//	read still projects no credential column.)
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

	"github.com/eshu-hq/eshu-api/internal/sessionstore"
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
// per-replica ceiling: the same global arithmetic sessionstore
// PoolBudget enforces, with the census-pinned inputs above.
func ReaderBudget(maxConns int) sessionstore.PoolBudget {
	return sessionstore.PoolBudget{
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
// discovery read, mirroring the core listActiveLoginProviders
// projection (identity_provider_configs, same kinds, same
// active-and-not-tombstoned filter, same kind-then-id order, same
// 200-row cap). Scoping to one tenant prevents cross-tenant
// provider enumeration by anonymous callers. Only the two auth-safe
// columns are selected: no domain, metadata URL, entity ID, or
// credential handle ever leaves the row.
const listActiveProvidersQuery = `SELECT
    provider_config_id,
    provider_kind
FROM identity_provider_configs
WHERE tenant_id = $1
  AND provider_kind IN ('external_oidc', 'external_saml', 'external_github')
  AND status = 'active'
  AND tombstoned_at IS NULL
ORDER BY provider_kind ASC, provider_config_id ASC
LIMIT 200
`

// ListLoginProviders returns the tenant's active login providers,
// projected to the auth-safe coreserve shape. An empty tenant is a
// usage error (the library never calls with one — the handler
// answers the zero default first); a nil pool is the unconfigured
// lane. Unknown provider kinds are skipped: the pre-auth surface
// only names the three login-facing protocol classes.
func (s *Store) ListLoginProviders(ctx context.Context, tenantID string) ([]coreserve.AuthProviderItem, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("authread: store is not configured")
	}
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return nil, fmt.Errorf("authread: tenant_id is required for login provider listing")
	}
	rows, err := s.pool.Query(ctx, listActiveProvidersQuery, tenantID)
	if err != nil {
		return nil, fmt.Errorf("authread: list active login providers: %w", err)
	}
	defer rows.Close()
	items, err := scanProviderRows(rows)
	if err != nil {
		return nil, err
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
	if items == nil {
		items = []coreserve.AuthProviderItem{}
	}
	return items, nil
}

// requireSSOQuery reads the tenant's require_sso flag for the
// per-tenant SSO gate: one SELECT-only point lookup, mirroring the
// core selectSignInPolicyQuery require_sso projection
// (identity_sign_in_policy_sql.go: SELECT require_sso ... FROM
// identity_sign_in_policies WHERE tenant_id = $1). A tenant with no
// sign-in-policy row yet has no row to read; the caller maps that
// to the core default (require_sso=false), matching
// defaultSignInPolicy.
const requireSSOQuery = `SELECT require_sso FROM identity_sign_in_policies WHERE tenant_id = $1`

// readRequireSSO is the single SQL source behind both require_sso
// readers: one SELECT-only point lookup of the core require_sso
// column scoped to one tenant_id (requireSSOQuery). A tenant with
// no sign-in-policy row reads as false (the core no-row default),
// never an error; an empty tenant or an unconfigured store is a
// usage error, and any query or scan failure surfaces as an error
// so the consumer can fail closed to the local 503. The helper
// itself emits no span: the gate caller stays silent while the
// public caller files the P-READ evidence on success.
func (s *Store) readRequireSSO(ctx context.Context, tenantID string) (bool, error) {
	if s == nil || s.pool == nil {
		return false, fmt.Errorf("authread: store is not configured")
	}
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return false, fmt.Errorf("authread: tenant_id is required for sign-in policy gating")
	}
	rows, err := s.pool.Query(ctx, requireSSOQuery, tenantID)
	if err != nil {
		return false, fmt.Errorf("authread: read require_sso: %w", err)
	}
	defer rows.Close()
	var requireSSO bool
	if rows.Next() {
		if err := rows.Scan(&requireSSO); err != nil {
			return false, fmt.Errorf("authread: scan require_sso: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("authread: read require_sso: %w", err)
	}
	return requireSSO, nil
}

// GetRequireSSO reports the tenant's require_sso flag for the
// per-tenant SSO gate the providers compute lane consults. It
// shares readRequireSSO (the one SQL source) with the public
// reader below. The read is intentionally span-silent (the policy
// check is not a data read), so the per-request P-READ evidence
// stays exactly-one.
func (s *Store) GetRequireSSO(ctx context.Context, tenantID string) (bool, error) {
	return s.readRequireSSO(ctx, tenantID)
}

// GetPublicRequireSSO reports the tenant's require_sso flag for
// the flag-ON public sign-in-policy lane (the consumer-port read
// behind api/publicSignInPolicyReader): the same single-column
// point lookup the gate runs, over the same requireSSOQuery
// constant. A tenant with no sign-in-policy row reads as false
// (the core no-row default), never an error. Exactly one finished
// postgresql/read span named "auth sign-in policy read" is
// recorded per successful read; every failure path stays
// span-silent so a failed read never files success evidence.
func (s *Store) GetPublicRequireSSO(ctx context.Context, tenantID string) (bool, error) {
	requireSSO, err := s.readRequireSSO(ctx, tenantID)
	if err != nil {
		return false, err
	}
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      "auth sign-in policy read",
	})
	return requireSSO, nil
}

// setupNeededQuery reads the wizard seal signal for the flag-ON
// setup-state lane: whether a retrievable (unconsumed, non-empty)
// bootstrap credential exists in the fixed bootstrap slot. The
// slot is fixed by the core seeding contract —
// pgstorage.BootstrapAdminTenantID / BootstrapAdminWorkspaceID
// (internal/storage/postgres/identity_bootstrap_credential.go, both
// "default") — so the lane binds those literals, never caller
// input: the route has no tenant param. A missing, consumed, or
// cleared row reads as EXISTS-false, never an error. The predicate
// names sealed_credential (unconsumed AND non-empty is the seal)
// but selects nothing: no sealed_credential, key_id, or hash ever
// leaves the row, and the lane holds no DEK and no keyring. One
// PK point query, no cache (a sealed seal must not be cached), no
// tx, no lock, no DDL, no write — replica-eligible like the sibling
// reads.
const setupNeededQuery = `SELECT EXISTS(SELECT 1 FROM identity_bootstrap_credentials WHERE tenant_id = $1 AND workspace_id = $2 AND consumed_at IS NULL AND sealed_credential <> '')`

// setupNeededTenantID and setupNeededWorkspaceID are the fixed
// bootstrap slot the seal read binds: the core "default"/"default"
// slot above, never caller input.
const (
	setupNeededTenantID    = "default"
	setupNeededWorkspaceID = "default"
)

// SetupNeeded reports whether the wizard is still reachable: a
// retrievable (unconsumed) bootstrap credential exists in the fixed
// slot. It is the consumer-port read behind the flag-ON setup-state
// lane (satellite eshu-hq/eshu-api#195), mirroring the frozen
// SetupNeeded(ctx) (bool, error) signature so the lane's type
// assertion reads against the vendored contract. A missing,
// consumed, or cleared row reads as false (no retrievable
// credential), never an error. Exactly one finished
// postgresql/read span named "auth setup state read" is recorded
// per successful read; every failure path stays span-silent so a
// failed read never files success evidence.
func (s *Store) SetupNeeded(ctx context.Context) (bool, error) {
	if s == nil || s.pool == nil {
		return false, fmt.Errorf("authread: store is not configured")
	}
	rows, err := s.pool.Query(ctx, setupNeededQuery, setupNeededTenantID, setupNeededWorkspaceID)
	if err != nil {
		return false, fmt.Errorf("authread: read setup needed: %w", err)
	}
	defer rows.Close()
	var needed bool
	if rows.Next() {
		if err := rows.Scan(&needed); err != nil {
			return false, fmt.Errorf("authread: scan setup needed: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("authread: read setup needed: %w", err)
	}
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      "auth setup state read",
	})
	return needed, nil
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
// skipping unknown provider kinds. Display labels and kind
// normalizations re-derive from provider_kind in Go (mirroring the
// core adapter): no stored name, domain, or IdP identifier echoes.
func scanProviderRows(rows providerRows) ([]coreserve.AuthProviderItem, error) {
	var items []coreserve.AuthProviderItem
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, fmt.Errorf("authread: scan active login provider item: %w", err)
		}
		item, ok := projectProviderItem(id, kind)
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

// projectProviderItem maps one (id, core provider_kind) row to the
// auth-safe item. Only the three login-facing kinds project; every
// other kind reports false and stays off the pre-auth surface. The
// labels are generic protocol-class strings: no domain, org, or IdP
// brand ever appears.
func projectProviderItem(id, kind string) (coreserve.AuthProviderItem, bool) {
	switch kind {
	case "external_oidc", "oidc":
		return coreserve.AuthProviderItem{
			ProviderConfigID: id,
			DisplayLabel:     "Single sign-on (OIDC)",
			ProviderKind:     "oidc",
			IconHint:         "oidc",
		}, true
	case "external_saml", "saml":
		return coreserve.AuthProviderItem{
			ProviderConfigID: id,
			DisplayLabel:     "Single sign-on (SAML)",
			ProviderKind:     "saml",
			IconHint:         "saml",
		}, true
	case "external_github", "github":
		return coreserve.AuthProviderItem{
			ProviderConfigID: id,
			DisplayLabel:     "GitHub",
			ProviderKind:     "github",
			IconHint:         "github",
		}, true
	default:
		return coreserve.AuthProviderItem{}, false
	}
}
