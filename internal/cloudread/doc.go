// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package cloudread owns the shared cloud reader pool and the least-privilege
// grant manifest backing the Wave 2A and v0.9.11 cloud routes (cloud inventory
// #202, cloud resources #203, cloud resources summary #12223, DNS records
// #12224, SSM host inventory #204, and cloud runtime drift findings #370;
// epic eshu-hq/eshu-api#69 / eshu-hq/eshu#12229).
//
// The package opens one lazily connecting, primary-pinned PostgreSQL pool
// (search_path=public, refusing superuser, standby, and read-only primary
// sessions through adminwrite.OpenPinnedWith) and exposes a single-statement
// PG 18 OID-based pg_catalog schema/privilege probe (Probe). The pool stays
// completely unopened unless a cloud compute flag is enabled with a shared key.
//
// Operational boundaries:
//   - Environment: ESHU_API_CLOUD_READ_DSN (secret) and
//     ESHU_API_CLOUD_READ_MAX_CONNS (default 2, floor 2, ceiling
//     poolbudget.PrimaryServerMaxConnections).
//   - Budget: twenty-fourth primary-line consumer
//     (poolbudget.CloudReadDefaultMaxConns = 2; full 26-consumer default
//     demand 79 <= 124 per replica, 45 spare on 1+1 replicas).
//   - Least privilege: Grants() lists USAGE on public plus column-level
//     SELECT across exactly 7 tables (57 columns total:
//     cloud_resource_origin_inputs 9, dns_records_current 20,
//     fact_records 17, graph_node_owner 2, graph_node_owner_backfill_state 1,
//     ingestion_scopes 5, scope_generations 3; zero views, zero functions,
//     zero write privileges).
//   - Telemetry: pool metrics label "cloud_read", store read span name
//     "cloud read", connect-failure counter keyed by closed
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

package cloudread
