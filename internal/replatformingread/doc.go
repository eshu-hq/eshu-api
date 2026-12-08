// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package replatformingread owns the dedicated replatforming reader pool
// and the least-privilege grant manifest backing the four W8a
// replatforming routes (#256 GET /api/v0/replatforming/selectors, #435
// POST /api/v0/replatforming/ownership-packets, #436 POST
// /api/v0/replatforming/plans, #437 POST /api/v0/replatforming/rollups;
// epic eshu-hq/eshu-api#69; census docs/decisions/replatforming-census.md).
//
// The package opens one lazily connecting, primary-pinned PostgreSQL
// pool (search_path=public, refusing superuser, standby, and read-only
// primary sessions through adminwrite.OpenPinnedWith) and exposes a
// single-statement PG 18 OID-based pg_catalog schema/privilege probe
// (Probe). The pool stays completely unopened unless
// ESHU_API_REPLATFORMING_COMPUTE is enabled with a shared key.
//
// Operational boundaries:
//   - Environment: ESHU_API_REPLATFORMING_READ_DSN (secret) and
//     ESHU_API_REPLATFORMING_READ_MAX_CONNS (default 2, floor 2, ceiling
//     poolbudget.PrimaryServerMaxConnections).
//   - Budget: twenty-seventh primary-line consumer
//     (poolbudget.ReplatformingReadConns = 2; full 27-consumer default
//     demand 81 <= 124 per replica, 43 spare on 1+1 replicas, 81 <= 82
//     on 2+1 replicas).
//   - Least privilege: Grants() lists USAGE on public plus column-level
//     SELECT across exactly 2 tables (14 columns total: 8 on fact_records
//     including payload checked as pg_catalog.jsonb, 6 on
//     ingestion_scopes; zero views, zero functions, zero write
//     privileges, zero eshu_schema_migrations requirement).
//   - Telemetry: pool metrics label "replatforming_read", store read span
//     name "replatforming read", connect-failure counter keyed by closed
//     adminwrite.ConnectReason without echoing DSN text.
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

package replatformingread
