// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package graphread is the satellite's narrow read-only Neo4j adapter for
// the delta-union completeness lane (eshu-hq/eshu-api#169,
// GET /api/v0/admin/delta-union/completeness). It satisfies the pinned
// apilib DeltaUnionGraphRunner port and is NOT wired into cmd/eshu-api and
// serves no route: until a later increment mounts it, it has zero runtime
// effect.
//
// # Security boundary
//
// On Neo4j Enterprise or Aura, a read-only role provisioned for
// ESHU_API_GRAPH_READ_USERNAME is the security boundary, not this package.
// Neo4j Community Edition has no roles (CREATE ROLE is rejected), so any
// credential there can write: the in-process controls below reduce
// accidental writes only and do not contain a compromised pod. No route may
// use this adapter before the owner sign-off on eshu-hq/eshu-api#169 is
// recorded.
//
// Every session is AccessModeRead, but that is defense in depth only: the
// Neo4j Go driver manual states "There is no security guarantee that a
// write query submitted in read mode will be rejected." What this package
// adds on top is a closed door in front of the driver:
//
//   - Exact-statement allowlist: Runner.Run accepts only the byte-exact
//     apilib DeltaUnionGraphFilesCypher constant and only its single
//     repo_id parameter (one non-empty string). Anything else is refused
//     before the driver is touched (statement.go). A test pins the
//     reviewed statement text, so an apilib bump that changes it needs a
//     reviewed re-pin.
//   - One lone driver importer: only this package imports the Neo4j
//     driver, and only driver.go inside it. Guard tests (guard_test.go)
//     fail CI if a second package imports it, if non-test code references
//     any driver member outside a closed read-only allowlist, if there is
//     more than one SessionConfig literal or it does not set AccessMode to
//     AccessModeRead, or if there is more than one NewSession call site.
//     They also fail if the allowlisted statement ever contains a
//     write-capable Cypher token (see cypher_scan_test.go).
//   - Per-attempt READ-mode session. A required caller deadline is further
//     bounded by ReadTimeout (core's per-statement budget), which also
//     sets the server transaction timeout (runner.go).
//   - A dedicated driver pool sized by an explicit budget, with a cap on
//     in-flight statements per replica equal to the pool, so overload
//     fails fast instead of queueing on the driver (budget.go, runner.go).
//     The cap is per statement, not per route: the checker reads
//     repositories serially. A route that mounts the Runner must add
//     request-level admission around the store call, or a newcomer can
//     take the slot between two repositories and fail an in-flight walk
//     part-way.
//
// # Configuration
//
// The lane reads only its own environment names (config.go); the legacy
// NEO4J_* variables and ESHU_GRAPH_BACKEND never count as consent, and
// the loader fails closed when the opt-in is set while the graph backend
// is not neo4j. The password never appears in an error, a span, or any
// fmt rendering of Config.
//
// # Configuration
//
// The lane reads only its own environment names (config.go); the legacy
// NEO4J_* variables and ESHU_GRAPH_BACKEND never count as consent, and
// the loader fails closed when the opt-in is set while the graph backend
// is not neo4j. The password never appears in an error, a span, or any
// fmt rendering of Config.
//
// # Errors
//
// Classification consults the read context first: an expired read context
// is ErrGraphReadDeadline and a canceled one stays a cancel, because the
// driver's connectivity error does not unwrap to the context error. Then
// connectivity and retryable server failures map to ErrGraphUnavailable
// and are retried once on a fresh session (deadline, cancel, and failed
// reads are never retried); Neo.* transaction timeouts map to
// ErrGraphReadDeadline; everything else is ErrGraphReadFailed. Errors carry
// only a closed reason label and the Neo.* status code, never driver
// message text, which can quote hosts or credentials (errors.go,
// driver.go, runner.go).
package graphread
