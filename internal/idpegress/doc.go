// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package idpegress builds the guarded HTTP clients the auth library
// uses for its outbound IdP calls: the auth-G6d provider-config
// connection-test probe (OIDC discovery, the SAML metadata_url fetch, the
// GitHub API-root GET), the auth-G7b OIDC and GitHub login fetch
// (discovery, token exchange, JWKS, the GitHub API calls), and the OIDC
// bearer discovery/JWKS fetch (ScopedTokenDeps.HTTPClient, eshu#11945).
// It is the eshu-api half of the #603 and #609 arbiter rulings' fail-closed
// two-layer SSRF guard: the upstream injectable HTTP client seams (core
// auth wiring Deps.ProbeHTTPClient, eshu-hq/eshu#11862,
// Deps.LoginHTTPClient, pinned go/coreserve v0.6.0, and
// ScopedTokenDeps.HTTPClient, pinned go/coreserve v0.9.5) carry these
// clients, and the merged eshu-hq/eshu-api#619 egress gate is the second
// layer. Neither layer alone passes. The probe, login, and bearer clients
// share one guarded builder but keep separate timeouts, redirect caps,
// and error names, so each policy stays independently tunable.
//
// The guard, in request order:
//
//   - The RoundTripper refuses any URL whose scheme is not https, and any
//     URL carrying userinfo, before any dial.
//   - The DialContext resolves the host's ALL A and AAAA records and
//     refuses the dial when ANY resolved address is non-global: loopback,
//     RFC 1918, 169.254.0.0/16 (link-local, the cloud metadata range),
//     100.64.0.0/10 (CGNAT shared space), 0.0.0.0/8, multicast,
//     unspecified, ::1, fe80::/10, fc00::/7, and the reserved 240.0.0.0/4
//     range, enumerated as CIDRs with !IsGlobalUnicast as the backstop.
//     A literal-IP host is validated the same way with no resolution.
//     This defeats DNS rebinding and TOCTOU renames: every connection the
//     client opens goes through this check.
//   - The dial goes to the validated resolved IP, never back to the
//     hostname, while TLS keeps ServerName on the original hostname, so
//     the certificate still authenticates the IdP.
//   - The transport sets no Proxy: ProxyFromEnvironment is never
//     consulted.
//   - CheckRedirect caps the chain at each client's redirect cap and re-checks the
//     scheme on every hop; the dial guard re-validates every hop's host
//     when its connection opens.
//
// Response body bounds stay library-side (the SAML tester caps the
// metadata document, the OIDC and GitHub testers read their small JSON
// documents), and the request context (the write lane's 4s deadline)
// bounds every call. A guard denial is an error from the client; the
// library's testers discard it and answer their existing fixed Detail, so
// the denial surface is a probe failure with no API change and no IdP or
// target bytes in the error text.
package idpegress
