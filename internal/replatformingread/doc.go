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
package replatformingread
