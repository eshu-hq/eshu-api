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

package entityread
