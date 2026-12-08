// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package manifestread owns the manifest-dependencies reader pool and the
// least-privilege grant manifest of its role (epic eshu-hq/eshu-api#69
// Wave 2, issue #268, GET /api/v0/repository/manifest-dependencies;
// record docs/decisions/repository-manifest-census.md): one primary-pinned
// pool handed to coreserve.NewCoreServeMux as CoreServeDeps.DB, from which
// core builds manifest.NewPostgresManifestDependencyStore and
// manifest.Handler. No boot wiring lives here: the Wave 2 lane wirer lives
// in cmd/eshu-api/manifest_dependencies_boot.go and opens this pool only
// when ESHU_API_MANIFEST_COMPUTE is on, ESHU_QUERY_PROFILE is blank or
// production, a shared key is configured, and ESHU_API_MANIFEST_READ_DSN
// is set. Before opening it, the boot checks the eighteenth
// primary-line poolbudget term (via Wave 2 reservePrimaryLinePool after
// the semantic search, work-item evidence, and service-catalog readers
// and ahead of the nineteenth Wave 2 correlations reader, the twentieth
// Wave 2 incident reader, the twenty-first codeowners reader, and the
// twenty-second and final compare reader; 71 of 124 across all
// twenty-two consumers, 53 spare, 894 of 1000 on 1+1 replicas, 965 of
// 1000 on 2+1 replicas); after opening it, the boot probes the role and
// mounts
// the mux only after a compatible verdict. This package serves only behind
// ESHU_API_MANIFEST_COMPUTE, dark by default.
//
// The reads themselves are core's: the library mux executes core's
// manifest.Handler and postgres.FactStore.ListActiveRepositoryManifestDependencyFacts
// at the pinned parent, so this package keeps no copy of any query. What
// the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby, and
//     read-only refusals and the forced search_path=public share one
//     implementation. Every statement emits one "manifest read"
//     postgresql/read span (codeflowread's connector shape). Connect
//     errors are a ConnectError with fixed text and a closed reason,
//     counted by the boot on the manifest_read pool label.
//   - The grant manifest (Grants) and boot probe (Probe). coreserve
//     v0.8.2 exports no manifest-read grant list, so the rows are
//     dest-authored in core's grant vocabulary: USAGE on public plus
//     column-level SELECT on fact_records (16 columns scanned by
//     backfill.ScanFactEnvelopeWithPayloadSize), ingestion_scopes
//     (active_generation_id, scope_id), scope_generations (10 columns
//     read by the active/base pages, delta-overlay targets, base
//     resolution, and freshness lookup), and generation_retention_events
//     (generation_id_hash, scope_id_hash). Probe is the dest-owned
//     presence, privilege, and minimal-shape probe over pg_catalog OID
//     joins with compatible, incompatible, and absent verdicts.
//     grants_pin_test.go digest-pins every core file the census rests on
//     and asserts the parent and coreserve module versions by name.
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

package manifestread
