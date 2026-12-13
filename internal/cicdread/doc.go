// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package cicdread builds the dedicated PostgreSQL reader pool and
// startup schema compatibility probe for the CI/CD compute lane (#199
// GET /api/v0/ci-cd/run-correlations, #200
// GET /api/v0/ci-cd/run-correlations/count, #201
// GET /api/v0/ci-cd/run-correlations/inventory, and the migration 497
// read-model routes GET /api/v0/ci-cd/runs and GET /api/v0/ci-cd/deployments
// from eshu-hq/eshu#12257/#12258/#12259).
//
// Config reads ESHU_API_CICD_READ_DSN (a secret connection string, never
// printed in errors, logs, or JSON) and ESHU_API_CICD_READ_MAX_CONNS (default
// 2, floor 2, ceiling 1000). Every pool participates in primary-line budget
// accounting through poolbudget.CicdReadConns.
//
// Open builds a lazily connecting, primary-pinned read-only pool through
// adminwrite.OpenPinnedWith and wraps statements with
// codeflowread.WrapConnectorWithName so every PostgreSQL statement emits a
// "cicd read" store span.
//
// Grants holds the 7-table, 66-column least-privilege SELECT manifest for
// eshu_api_cicd_read plus schema USAGE on public, with zero views, zero
// custom SQL functions, zero Neo4j access, and zero eshu_schema_migrations
// probes. Probe checks every row in one world-readable pg_catalog OID
// query and classifies the schema as compatible, incompatible, or absent.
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

package cicdread
