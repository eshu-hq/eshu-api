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
//     SELECT across 73 columns in 11 base tables, no custom SQL functions,
//     and no eshu_schema_migrations probe);
//   - strict redaction of DSN credentials in errors, fmt formatting, JSON
//     marshaling, and structured logs; and
//   - catalog OID-based schema and privilege probing before exposing read
//     readiness.
package freshnessread
