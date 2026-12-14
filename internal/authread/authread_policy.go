// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Policy reads behind the flag-gated auth compute lanes: the
// per-tenant require_sso bit (SSO gate + public sign-in-policy
// read) and the wizard seal signal (public setup-state read).
// Each consults one SELECT-only point lookup; see the query
// comments for the mirrored core projections.
package authread

import (
	"context"
	"fmt"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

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

// GetSignInPolicy implements coreserve.SignInPolicyReadStore for the
// providers compute lane (#857): the library derives
// local_login_offered from the returned RequireSSO. Only require_sso
// is read; the other core policy fields stay zero because the
// pre-auth posture consults nothing else. A tenant with no policy
// row reads as RequireSSO=false (the core no-row default); a query
// or scan failure returns the error, which the lane closes to the
// local 503 (the library alone would fail open). It shares
// readRequireSSO (the one SQL source) with the public reader below
// and is intentionally span-silent (the policy check is not a data
// read), so the per-request P-READ evidence stays exactly-one.
func (s *Store) GetSignInPolicy(ctx context.Context, tenantID string) (coreserve.SignInPolicy, error) {
	requireSSO, err := s.readRequireSSO(ctx, tenantID)
	if err != nil {
		return coreserve.SignInPolicy{}, err
	}
	return coreserve.SignInPolicy{RequireSSO: requireSSO}, nil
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
// setup-state lane: whether the fixed bootstrap slot still has an
// identity_bootstrap_credentials row with setup_completed_at IS NULL.
// It mirrors core's selectSetupNeededQuery
// (internal/storage/postgres/identity_bootstrap_credential_sql.go)
// since the #12776 setup seal: setup_completed_at, not consumed_at, is
// the permanent seal, so a deferred step-3 seal (credential consumed,
// step 4 still pending) reads as still needed exactly as core reports
// it. The slot is fixed by the core seeding contract —
// pgstorage.BootstrapAdminTenantID / BootstrapAdminWorkspaceID (both
// "default") — so the lane binds those literals, never caller input:
// the route has no tenant param. A missing or sealed row reads as
// EXISTS-false, never an error. The query selects nothing from the
// row: no sealed_credential, key_id, or hash ever leaves it, and the
// lane holds no DEK and no keyring. One PK point query, no cache (a
// sealed seal must not be cached), no tx, no lock, no DDL, no write —
// replica-eligible like the sibling reads.
const setupNeededQuery = `SELECT EXISTS(SELECT 1 FROM identity_bootstrap_credentials WHERE tenant_id = $1 AND workspace_id = $2 AND setup_completed_at IS NULL)`

// setupNeededTenantID and setupNeededWorkspaceID are the fixed
// bootstrap slot the seal read binds: the core "default"/"default"
// slot above, never caller input.
const (
	setupNeededTenantID    = "default"
	setupNeededWorkspaceID = "default"
)

// SetupNeeded reports whether the wizard is still reachable: the
// fixed bootstrap slot exists and setup_completed_at is unset. It is the consumer-port read behind the flag-ON setup-state
// lane (satellite eshu-hq/eshu-api#195), mirroring the frozen
// SetupNeeded(ctx) (bool, error) signature so the lane's type
// assertion reads against the vendored contract. A missing or
// sealed row reads as false, never an error. Exactly one finished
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
