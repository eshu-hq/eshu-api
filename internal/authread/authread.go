// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authread

import (
	"context"
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/authbrand"
	"github.com/eshu-hq/eshu-api/internal/authhttp"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Pool is the query surface Store reads through: the shared
// cohesive read pool (NewStoreFromSQLDB, #889) in production, fakes in unit tests. It mirrors the core reader seam:
// the store owns the SQL, the pool owns the wire. It is exported so
// the zero-core proof can drive the real store read path over a
// fake pool without a live database.
type Pool interface {
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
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

// newStore binds an open pool. Production binds the shared read
// pool through NewStoreFromSQLDB; the zero-core proof binds a fake pool through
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
func (s *Store) ListLoginProviders(ctx context.Context, tenantID string) ([]authhttp.AuthProviderItem, error) {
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
) ([]authhttp.AuthProviderItem, bool, error) {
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
		items = []authhttp.AuthProviderItem{}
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
func scanProviderRows(rows providerRows) ([]authhttp.AuthProviderItem, error) {
	var items []authhttp.AuthProviderItem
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
func projectProviderItem(id, kind, label, preset string) (authhttp.AuthProviderItem, bool) {
	displayLabel := authbrand.DisplayLabel(kind, label)
	if displayLabel == "" {
		return authhttp.AuthProviderItem{}, false
	}
	return authhttp.AuthProviderItem{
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
