// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package rulepack implements the read-only HTTP handlers and PostgreSQL
// snapshot readers for correlation-pack/v1 rule-pack inspection and shadow-plan
// diffing:
//
//   - GET  /api/v0/rule-packs         (bounded, paginated registry list)
//   - GET  /api/v0/rule-packs/{name}  (single pack detail + admission counts)
//   - POST /api/v0/rule-packs/diff    (read-only repeatable-read shadow diff)
//
// Every endpoint fails closed with 503 backend_unavailable when no PostgreSQL
// reader is configured. POST /api/v0/rule-packs/diff executes exclusively inside
// a READ ONLY ISOLATION LEVEL REPEATABLE READ transaction and never writes to
// PostgreSQL or Neo4j.
package rulepack
