// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package entityread owns the entity compute lane's primary-pinned
// PostgreSQL reader pool and least-privilege boot probe for
// GET /api/v0/entities/{entity_id}/context (eshu-hq/eshu-api#220) and
// POST /api/v0/entities/resolve (eshu-hq/eshu-api#408) when
// ESHU_API_ENTITIES_COMPUTE is enabled.
//
// # Configuration
//
// LoadConfig reads ESHU_API_ENTITY_READ_DSN and
// ESHU_API_ENTITY_READ_MAX_CONNS (default 2, floor 2). An unset DSN is
// an absent reader configuration, not an error; an unparseable DSN, a
// ceiling without a DSN, or a ceiling outside [2, primary max] is
// refused without echoing DSN text.
//
// # Primary Pin and Spans
//
// Open builds a lazily connecting pool through adminwrite.OpenPinnedWith
// so every connection starts with search_path=public and refuses a
// superuser login, standby, or read-only primary. Statements emit
// postgresql/read spans named ReadSpanName ("entity read").
//
// # Grants and Boot Probe
//
// Grants lists the exact 4-table / 22-column / 2-function manifest
// required by core's entities handlers and content fallback builders,
// omitting content_files.content, content_files.content_lower, and
// eshu_schema_migrations. Probe judges the manifest in one catalog
// query (including pg_catalog.jsonb checks on metadata and payload)
// without probing eshu_schema_migrations.
package entityread
