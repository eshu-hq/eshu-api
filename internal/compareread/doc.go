// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package compareread owns the compare-environments reader pool and the
// least-privilege grant manifest of its role (epic eshu-hq/eshu-api#69,
// issue #399, binding arbiter ruling Option A): one pool for the
// PostgreSQL leg of POST /api/v0/compare/environments, handed to the
// pinned coreserve library mux as CoreServeDeps.DB, which builds
// ContentReader (NewContentReaderWithReadStore in pin serve_router.go)
// for service.LoadServiceQueryEvidence. It mirrors
// internal/codeownersread and internal/packageregistryread. No boot
// wiring lives here: the boot step that opens this pool, joins the
// twenty-second and final poolbudget term (71 of 124 per replica at
// full defaults, 53 spare, 894 of 1000 on 1+1 replicas, 965 of 1000 on
// 2+1 replicas), and hands the handle to the
// compare mux is cmd/eshu-api/compare_reader_boot.go; this package
// serves only behind ESHU_API_COMPARE_COMPUTE, dark by default.
//
// The read itself is core's: the library mux runs core's CompareHandler
// at the pinned parent, so this package keeps no copy of any query.
// What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby,
//     and read-only refusals and the forced search_path=public have
//     one implementation. Open wraps the driver connector with
//     codeflowread.WrapConnectorWithName(inner, ReadSpanName) so every
//     autocommit SELECT emits a postgresql/read store span labeled
//     "compare read". Connect errors are a ConnectError with fixed
//     text and a closed reason.
//   - The grant manifest (Grants) and boot probe (Probe).
//     coreserve v0.9.0 exports no compare-read manifest, so the rows
//     are dest-authored from ListStatement and GetFileStatement
//     (content/artifacts/statements.go) at the pinned parent — in
//     core's own grant vocabulary (coreserve.AdminMutationGrant), never
//     hand-written GRANT text. Probe is the dest-owned presence,
//     privilege, and relkind probe with compatible, incompatible, and
//     absent verdicts (checking pg_catalog OID joins,
//     has_schema_privilege(n.oid, 'USAGE'), and
//     has_column_privilege(rel.relid, a.attnum, 'SELECT'), with no
//     eshu_schema_migrations ledger requirement). grants_pin_test.go
//     digest-pins the 14 core files the census rests on and asserts
//     both module versions by name, so any bump or edit to those files
//     fails a test here until the census is retaken.
//
// The probe is not at-least: excess privilege probes
// incompatible (see the excess paragraph below). The manifest names exactly 8 columns on
// 1 table (public.content_files, explicitly omitting content_lower) and
// zero SQL functions. The graph legs ride the shared graphread
// QueryRunner, not this pool.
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

package compareread
