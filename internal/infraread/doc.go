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
package infraread
