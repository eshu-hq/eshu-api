// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package l2preflight checks a rendered manifest set before the auth-G2 L2
// enablement (issue eshu-hq/eshu-api#525, gate B4 of epic #69). It compares
// the environment of one core-api container with one eshu-api (dest)
// container, as the render defines them, and answers the ruling's matrix:
//
//   - resource_uri (a): ESHU_AUTH_RESOURCE_URI absent on both sides. The
//     eshu-api boot refusal sees only its own environment, so a value on
//     the core side alone would mean silent 401s on OIDC bearers.
//   - scoped_tokens_file (b): ESHU_SCOPED_TOKENS_FILE set or unset alike,
//     the same path, and the same secret, configMap or projected volume
//     source behind it.
//   - api_key (c): ESHU_API_KEY on dest as a non-empty literal or a
//     secretKeyRef.
//   - flag_dsns (d): a truthy ESHU_API_AUTH_COMPUTE ("1" or "true") needs
//     ESHU_API_AUTH_READ_DSN, ESHU_API_AUTH_SESSION_DSN,
//     ESHU_API_AUTH_AUDIT_DSN, ESHU_API_AUTH_ADMIN_READ_DSN (auth-G3),
//     ESHU_API_AUTH_SESSION_WRITE_DSN (auth-G4), ESHU_API_AUTH_IDENTITY_LOGIN_DSN
//     (auth-G5a), ESHU_API_AUTH_IDENTITY_WRITE_DSN (auth-G5b) and
//     ESHU_API_AUTH_ADMIN_WRITE_DSN (auth-G6a),
//     ESHU_API_AUTH_PROVIDER_WRITE_DSN (auth-G6b),
//     ESHU_API_AUTH_PROVIDER_READ_DSN (auth-G6c) and
//     ESHU_API_AUTH_SAML_LOGIN_DSN (auth-G7a) in the same change.
//   - local_auth (e): ESHU_LOCAL_AUTH not on beside a G2 DSN.
//   - egress_policy (g): the G6d provider_probe and G7b oauth_login
//     DSNs (eshu-hq/eshu-api#619) need a restrictive egress
//     NetworkPolicy selecting the dest workload.
//   - env_from (f): an envFrom source that is not a ConfigMap in the
//     render is UNKNOWN, never PASS, and so is any variable it could set.
//
// Variables resolve with the kubelet's precedence (env over envFrom, later
// over earlier, envFrom prefixes honored); a ConfigMap resolves only from
// the render, in the workload's namespace, and a secret's bytes are never
// read. A Row names the variable, the side, the source kind and the
// result, with a reason from a closed vocabulary: never a value, a
// namespace, an object name, an image or a host, so the report is safe to
// paste into an issue. Errors follow the same rule.
//
// The package imports only the standard library; the variable names are
// copies of the boot constants, pinned by TestPreflightNamesMatchTheBoot.
// cmd/eshu-api-l2-preflight is its command-line front.
package l2preflight
