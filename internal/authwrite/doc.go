// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package authwrite holds the configuration and the lazily opened,
// primary-pinned connection pools the coreserve auth library needs for
// the auth-G2 routes (issue eshu-hq/eshu-api#512, the auth-G2 L0b leaf
// of epic eshu-hq/eshu-api#69). It is a sibling of internal/authread
// (the G1 reader) and internal/adminwrite (the admin writer pools). It
// does not execute statements: the library's stores take the *sql.DB
// this package hands out.
//
// The boot (cmd/eshu-api/auth_pools_boot.go) loads and opens them only
// with ESHU_API_AUTH_COMPUTE on; with the flag off it reads nothing.
// With both pools open, the auth-G2 library mux (issue
// eshu-hq/eshu-api#514, cmd/eshu-api/auth_g2_boot.go) runs its session
// resolver, scoped-token chain, and auth handlers on Session and its
// governance audit appends on Audit. AdminRead (issue
// eshu-hq/eshu-api#556, the auth-G3 L0b leaf) opens the same way; the
// auth-G3 mux (issue eshu-hq/eshu-api#557) runs the nine admin reads on
// it. SessionWrite (issue eshu-hq/eshu-api#568, the auth-G4 L0b leaf)
// opens the same way; the auth-G4 mux (issue eshu-hq/eshu-api#569) runs
// the seven session and token lifecycle routes on it. IdentityLogin and
// IdentityWrite (issue eshu-hq/eshu-api#579, the auth-G5 L0b leaf) open
// the same way; the auth-G5a mux (issue eshu-hq/eshu-api#581) runs the
// five local credential routes (login, password rotate, break-glass
// session, TOTP begin and confirm) on IdentityLogin, and the auth-G5b
// mux (issue eshu-hq/eshu-api#582) the ten identity lifecycle and
// first-run setup routes on IdentityWrite. AdminWrite, ProviderWrite,
// ProviderRead, ProviderProbe, SAMLLogin, and OAuthLogin (issue
// eshu-hq/eshu-api#592, the auth-G6 and auth-G7 L0b leaf) open the same
// way; no route uses them yet. The auth-G6a mux will run the six admin
// identity mutations on AdminWrite, auth-G6b the four provider config
// writes on ProviderWrite, auth-G6c the three provider config reads on
// ProviderRead, auth-G6d provider enable and test-connection on
// ProviderProbe, auth-G7a the three SAML routes on SAMLLogin, and
// auth-G7b the four OIDC and GitHub login routes on OAuthLogin.
//
// # Pools and roles
//
//   - Session: ESHU_API_AUTH_SESSION_DSN, ceiling
//     ESHU_API_AUTH_SESSION_MAX_CONNS (default 4), role
//     eshu_api_authlib_session.
//   - Audit: ESHU_API_AUTH_AUDIT_DSN, ceiling
//     ESHU_API_AUTH_AUDIT_MAX_CONNS (default 2), role
//     eshu_api_authlib_audit.
//   - AdminRead: ESHU_API_AUTH_ADMIN_READ_DSN, ceiling
//     ESHU_API_AUTH_ADMIN_READ_MAX_CONNS (default 2), role
//     eshu_api_authlib_admin_read (SELECT-only).
//   - SessionWrite: ESHU_API_AUTH_SESSION_WRITE_DSN, ceiling
//     ESHU_API_AUTH_SESSION_WRITE_MAX_CONNS (default 2), role
//     eshu_api_authlib_session_write (column-level grants, no DELETE).
//   - IdentityLogin: ESHU_API_AUTH_IDENTITY_LOGIN_DSN, ceiling
//     ESHU_API_AUTH_IDENTITY_LOGIN_MAX_CONNS (default 2), role
//     eshu_api_authlib_identity_login (column-level grants).
//   - IdentityWrite: ESHU_API_AUTH_IDENTITY_WRITE_DSN, ceiling
//     ESHU_API_AUTH_IDENTITY_WRITE_MAX_CONNS (default 2), role
//     eshu_api_authlib_identity_write (column-level grants).
//   - AdminWrite: ESHU_API_AUTH_ADMIN_WRITE_DSN, ceiling
//     ESHU_API_AUTH_ADMIN_WRITE_MAX_CONNS (default 2), role
//     eshu_api_authlib_admin_write (column-level grants).
//   - ProviderWrite: ESHU_API_AUTH_PROVIDER_WRITE_DSN, ceiling
//     ESHU_API_AUTH_PROVIDER_WRITE_MAX_CONNS (default 2), role
//     eshu_api_authlib_provider_write (column-level grants, no SELECT on
//     sealed_secret).
//   - ProviderRead: ESHU_API_AUTH_PROVIDER_READ_DSN, ceiling
//     ESHU_API_AUTH_PROVIDER_READ_MAX_CONNS (default 2), role
//     eshu_api_authlib_provider_read (SELECT-only).
//   - ProviderProbe: ESHU_API_AUTH_PROVIDER_PROBE_DSN, ceiling
//     ESHU_API_AUTH_PROVIDER_PROBE_MAX_CONNS (default 2), role
//     eshu_api_authlib_provider_probe (column-level grants).
//   - SAMLLogin: ESHU_API_AUTH_SAML_LOGIN_DSN, ceiling
//     ESHU_API_AUTH_SAML_LOGIN_MAX_CONNS (default 2), role
//     eshu_api_authlib_saml_login (column-level grants).
//   - OAuthLogin: ESHU_API_AUTH_OAUTH_LOGIN_DSN, ceiling
//     ESHU_API_AUTH_OAUTH_LOGIN_MAX_CONNS (default 2), role
//     eshu_api_authlib_oauth_login (column-level grants).
//
// No DSN may reuse eshu_api_session_rw (its migration grants it
// table-wide), the G1 reader, or the owner login. The loader refuses
// any two pools on one login identity (parsed user plus the role runtime
// parameter). An unset DSN leaves that pool absent: Config.Absent lists
// it and the boot does not refuse.
//
// # Primary pin and redaction
//
// Every pool opens through adminwrite.OpenPinned, so the superuser,
// standby, and read-only refusals have one implementation and the
// adminwrite connector-building function stays the single swap point
// for both pool families. The same seam forces search_path=public on
// every session; a search_path in the DSN, under any key case, does not
// change it. Connect errors become this package's ConnectError, labeled
// with adminwrite.ConnectReason. Config, Pools,
// and their entries render without any DSN text under every fmt verb,
// JSON, and slog; loader errors name variables, never values, and never
// wrap pgx parse text.
//
// # Budget
//
// LoadConfig validates this package's demand on the live primary line
// (poolbudget.PrimaryLine): with all twelve pools set, 4 plus eleven
// pools at 2 is 26 per replica, 26 x (1 + 1) = 52 at the defaults,
// against the 124-per-replica share (poolbudget.PrimaryPerReplicaShare).
// Only configured pools count, so an unset DSN adds nothing. The boot
// re-validates it summed with the adminwrite demand.
//
// # Telemetry hooks
//
// Pools.Configured, MaxConns, and Stats are nil-receiver safe, and the
// pool label set is closed (All), so the telemetry leaf
// (eshu-hq/eshu-api#513) can emit sql.DBStats gauges without this
// package importing OTEL.
//
// Pools.SetConnectObserver late-binds one callback per failed connect,
// with the pool and the closed adminwrite reason
// (eshu-hq/eshu-api#523). It runs from the connector wrap, the one seam
// every failed dial crosses, so the boot counts connect failures without
// this package importing OTEL either.
package authwrite
