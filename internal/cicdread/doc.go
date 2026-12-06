// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package cicdread builds the dedicated PostgreSQL reader pool and
// startup schema compatibility probe for the CI/CD run-correlations compute
// lane (#199 GET /api/v0/ci-cd/run-correlations, #200
// GET /api/v0/ci-cd/run-correlations/count, #201
// GET /api/v0/ci-cd/run-correlations/inventory).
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
// Grants holds the 5-table, 24-column least-privilege SELECT manifest for
// eshu_api_cicd_read plus schema USAGE on public, with zero views, zero
// custom SQL functions, zero Neo4j access, and zero eshu_schema_migrations
// probes. Probe checks every row in one world-readable pg_catalog OID
// query and classifies the schema as compatible, incompatible, or absent.
package cicdread
