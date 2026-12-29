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
//	CREATE ROLE eshu_api_read WITH LOGIN;
//	GRANT CONNECT ON DATABASE <core> TO eshu_api_read;
//	GRANT USAGE ON SCHEMA public TO eshu_api_read;
//	GRANT SELECT (provider_config_id, provider_kind, tenant_id, status, tombstoned_at,
//	    display_label, brand_preset)
//	    ON identity_provider_configs TO eshu_api_read;
//	GRANT SELECT (tenant_id, require_sso)
//	    ON identity_sign_in_policies TO eshu_api_read;
//	GRANT SELECT (tenant_id, workspace_id, setup_completed_at)
//	    ON identity_bootstrap_credentials TO eshu_api_read;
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
// environment only (ESHU_API_READ_DSN (internal/pgpools, role eshu_api_read)), never by flag. Any
// future column that needs more than SELECT stops here and
// escalates — this package never takes writer credentials.
//
// Pool sizing shares the replica-line budget with the admin reader
// (see internal/adminread): PerReplicaMaxConns (default 5) x
// (MaxReplicas 1 + SurgeReplicas 1) + CoreAPIBudget 0 + Headroom 10
// <= ServerMaxConnections 100. NewStore validates that arithmetic
// and fails closed on any violation, so an oversized
// ESHU_API_READ_MAX_CONNS refuses to start instead of
// overrunning the server ceiling. The two reader pools (admin +
// auth) are separately pooled, jointly budgeted: anonymous pre-auth
// traffic must never borrow the admin lane's connections, and the
// boot refuses a combined ceiling that overflows the server budget
// (see cmd/eshu-api).
package authread
