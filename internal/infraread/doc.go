// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package infraread owns the least-privilege PostgreSQL reader pool and
// grant manifest backing the Wave 2C infra aggregate routes
// (GET /api/v0/infra/resources/count #235 and
// GET /api/v0/infra/resources/inventory #236; epic eshu-hq/eshu-api#69).
//
// The package opens one lazily connecting, primary-pinned PostgreSQL
// pool (search_path=public, refusing superuser, standby, and read-only
// primary sessions through adminwrite.OpenPinnedWith) and exposes a
// single-statement PG 18 OID-based pg_catalog schema/privilege probe
// (Probe). The pool stays completely unopened unless
// ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE or
// ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE is enabled with a shared
// key; enabling only the Neo4j-only infra routes (#428 relationships,
// #429 resources/search) never reads ESHU_API_INFRA_READ_DSN or opens
// any PostgreSQL pool.
//
// Operational boundaries:
//   - Environment: ESHU_API_INFRA_READ_DSN (secret) and
//     ESHU_API_INFRA_READ_MAX_CONNS (default 2, floor 2, ceiling
//     poolbudget.PrimaryServerMaxConnections).
//   - Budget: twenty-sixth and final primary-line consumer
//     (poolbudget.InfraReadDefaultMaxConns = 2; full 26-consumer
//     default demand 79 <= 124 per replica, 45 spare on 1+1 replicas).
//   - Least privilege: Grants() lists USAGE on public plus column-level
//     SELECT across exactly 3 tables (11 TEXT columns total, zero JSONB
//     columns, zero views, zero functions, zero write privileges).
//   - Telemetry: pool metrics label "infra_read", store read span name
//     "infra read", connect-failure counter keyed by closed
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

package infraread
