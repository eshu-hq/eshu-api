// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Command eshu-api serves the standalone eshu-api HTTP surface:
// versioned routing, auth, v1 alias, deprecation headers, health and
// readiness probes, and native PostgreSQL/Neo4j compute lanes across
// the authenticated /api/* subtree with zero outbound core HTTP relay.
// Unconfigured or disabled lanes fail closed locally (503
// backend_unavailable). With a ready auth writer pool it also runs the
// startup auth lifecycle once before serving (admin bootstrap seed,
// declarative IdP reconciliation, OIDC session refresh worker; see
// auth_lifecycle_boot.go). On the first SIGTERM or SIGINT it drains
// gracefully: readiness turns not-ready, in-flight requests finish
// within a bounded budget, and the backing pools close last (see drain.go).
package main
