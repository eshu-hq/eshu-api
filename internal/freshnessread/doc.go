// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package freshnessread opens and verifies the primary-pinned read-only
// PostgreSQL pool used by Wave 2B's local freshness handlers
// (GET /api/v0/freshness/changed-since, /api/v0/freshness/generations,
// and /api/v0/freshness/services/changed-since).
//
// The package enforces:
//   - primary pinning via adminwrite.OpenPinnedWith and query span tracing
//     via codeflowread.WrapConnectorWithName(..., ReadSpanName);
//   - least-privilege role grants (USAGE on public plus column-level
//     SELECT across 75 columns in 11 base tables, no custom SQL functions,
//     and no eshu_schema_migrations probe);
//   - strict redaction of DSN credentials in errors, fmt formatting, JSON
//     marshaling, and structured logs; and
//   - catalog OID-based schema and privilege probing before exposing read
//     readiness.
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

package freshnessread
