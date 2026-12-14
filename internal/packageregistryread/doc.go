// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package packageregistryread owns the package-registry reader pool and
// the least-privilege grant manifest of its role (epic
// eshu-hq/eshu-api#69, vehicle PR for #248-#254): one pool for the
// package registry family's Postgres legs, handed to the pinned
// coreserve library mux as CoreServeDeps.DB, which builds the
// correlation store (which also serves the packages list's
// vulnerability-hint read since coreserve v0.9.22), the
// collector-readiness store, and the Content store the repository
// selector reads from it (pin serve_router.go). It mirrors internal/repositoriesread and
// internal/supplyread. No boot wiring lives here: the boot step that
// opens this pool, joins the thirteenth poolbudget term, and hands the
// handle to the package-registry mux is
// cmd/eshu-api/package_registry_reader_boot.go; this package serves
// only behind the package-registry compute flag, dark by default.
//
// The reads themselves are core's: the library mux runs core's package
// registry handlers at the pinned parent, so this package keeps no
// copy of any query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby,
//     and read-only refusals and the forced search_path=public have
//     one implementation, exactly as internal/repositoriesread.
//     Connect errors are a ConnectError with fixed text and a closed
//     reason. There is no per-request standby check: the library
//     runs the queries, so the connect-time pin is the guard.
//   - The grant manifest (Grants) and boot probe (Probe).
//     coreserve v0.8.2 exports no package-registry-read manifest, so
//     the rows are dest-authored from the correlation,
//     vulnerability-hint, collector-readiness, and selector catalog SQL
//     at the pinned
//     parent — but in core's own grant vocabulary
//     (coreserve.AdminMutationGrant), never hand-written GRANT text. The pinned
//     coreserve.ProbeAdminMutationSchema cannot judge these
//     columns, so Probe is the dest-owned presence, privilege, and
//     minimal-shape probe with compatible, incompatible, and absent
//     verdicts. grants_pin_test.go digest-pins the 36 core files the
//     census rests on and asserts the parent and coreserve module
//     versions by name, so any bump or any edit to those files
//     fails a test here until the census is retaken.
//
// The probe is not at-least: excess privilege probes
// incompatible (see the excess paragraph below). The manifest names fact_records,
// ingestion_scopes, scope_generations, and collector_instances
// columns. The #248 leaf added ingestion_scopes scope_kind and
// payload: under the shared key, any repository_id selector that is
// not a canonical id reads the Content catalog (MatchRepositories)
// before the graph fallback.
//
// The graph legs ride the shared graph source, not this pool. Live
// least-privilege proofs run in CI against pinned PostgreSQL 18.7 and
// Community Neo4j: TestPackageRegistryReadProbeLive (live-postgres)
// verifies Probe, Open, and every column in Grants, and
// TestPackageRegistryCombinedLive (live-impact) boots eshu-api over
// both live stores across all seven package-registry routes (#248-#254).
// Remaining non-blocking deferrals are tracked in
// docs/decisions/package-registry-census.md.
//
// Probe also judges excess privilege in the same statement
// (eshu-hq/eshu-api#709): table INSERT, UPDATE, DELETE, TRUNCATE,
// or MAINTAIN on a census table (INSERT and UPDATE also by column),
// membership in a census
// table's owner role, CREATE on a census schema, an elevated role
// attribute (superuser, CREATEROLE, CREATEDB, REPLICATION, or
// BYPASSRLS), or membership in pg_write_all_data, pg_read_all_data,
// pg_write_server_files, or pg_execute_server_program probes
// incompatible naming "excess ..." — absent only when a census
// table is also absent, which still names the excess in Missing —
// and never a probe error, so a documented-grants role carrying
// any of those no longer boots its lane compatible. Privileges are
// judged held directly or through any role the session role is a
// member of, inherited or not, so a write group reachable only by
// SET ROLE still files excess — a deliberate fail-closed over-approximation:
// an INHERIT FALSE, SET FALSE membership that SET ROLE cannot assume still
// files excess. SELECT beyond the census, REFERENCES,
// and TRIGGER remain unjudged: the shared mux runs non-lane handlers
// over the same handle beyond the censused legs.

package packageregistryread
