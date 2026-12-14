// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authread

// Login-runtime kind suppression (eshu-hq/eshu-api#860 item 3).
//
// The pre-auth listing must never offer a login button whose runtime this
// process does not serve: a SAML or GitHub button with no live login
// handler behind it answers 503 or 404 on every click. The core
// coreAuthProviderListStore (core internal/core/auth/adapters_authproviders.go
// at coreserve v0.9.22) declares that predicate: an external_saml row is
// skipped while samlRuntimeEnabled is false, an external_github row while
// githubRuntimeEnabled is false, and external_oidc is never filtered by
// runtime. The lane implements the same predicate, with two differences:
//
//   - The filter runs inside the SQL (provider_kind = ANY($4)), so the
//     LIMIT+1/OFFSET probe pages over eligible rows only and the
//     handler's count, truncated, next_offset, and pagination block stay
//     exact. A Go-side filter after LIMIT would return short pages and
//     could report truncated=false while more eligible rows follow.
//   - The predicate is honored. Core's wiring (wiring.go) swaps a nil SAML
//     or GitHub handler for an empty struct before it builds the store,
//     so core's runtime flags are always true and its filter never fires.
//     That is a core defect, not a contract the satellite copies.
//
// provider_kind is already granted to eshu_api_auth_read and already
// referenced by the base query, so the restriction needs no new grant.

import "slices"

// Stored provider_kind values for the three login-facing kinds.
const (
	kindOIDC   = "external_oidc"
	kindSAML   = "external_saml"
	kindGitHub = "external_github"
)

// LoginRuntime is the login-runtime posture the pre-auth listing filters
// on. SAML is true when this process serves a live SAML login handler and
// GitHub when it serves a live GitHub login handler. OIDC rows are always
// eligible, matching core's predicate.
type LoginRuntime struct {
	SAML   bool
	GitHub bool
}

// Kinds returns the stored provider_kind values the posture lists, in a
// fixed order: external_oidc first, then external_saml and external_github
// when their runtime is live. The result is never empty.
func (rt LoginRuntime) Kinds() []string {
	kinds := []string{kindOIDC}
	if rt.SAML {
		kinds = append(kinds, kindSAML)
	}
	if rt.GitHub {
		kinds = append(kinds, kindGitHub)
	}
	return kinds
}

// WithLoginRuntime returns a store over the same pool that lists only the
// kinds rt makes eligible. The receiver is left unchanged, so the boot can
// build the restricted store once and attach it before serving starts. A
// nil receiver returns nil. Closing either store closes the shared pool.
func (s *Store) WithLoginRuntime(rt LoginRuntime) *Store {
	if s == nil {
		return nil
	}
	return &Store{pool: s.pool, kinds: rt.Kinds()}
}

// listActiveProvidersByKindQuery is listActiveProvidersQuery plus one
// predicate, provider_kind = ANY($4), binding the eligible kinds as a text
// array. The test pins that it differs from the base query by that line
// only.
const listActiveProvidersByKindQuery = `SELECT
    provider_config_id,
    provider_kind,
    COALESCE(display_label, ''),
    COALESCE(brand_preset, '')
FROM identity_provider_configs
WHERE tenant_id = $1
  AND provider_kind IN ('external_oidc', 'external_saml', 'external_github')
  AND provider_kind = ANY($4)
  AND status = 'active'
  AND tombstoned_at IS NULL
ORDER BY provider_kind ASC, provider_config_id ASC
LIMIT $2 OFFSET $3
`

// listingQuery returns the listing SQL and its bind arguments for one
// page: the unrestricted three-argument query when the store carries no
// runtime posture, the kind-restricted query otherwise.
func (s *Store) listingQuery(tenantID string, probeLimit, offset int) (string, []any) {
	if s.kinds == nil {
		return listActiveProvidersQuery, []any{tenantID, probeLimit, offset}
	}
	return listActiveProvidersByKindQuery, []any{tenantID, probeLimit, offset, slices.Clone(s.kinds)}
}
