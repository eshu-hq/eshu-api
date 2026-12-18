// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package workitemread owns the work-item evidence reader pool and the
// least-privilege grant manifest of its role (eshu-hq/eshu-api#313;
// record docs/decisions/work-items-census.md): one pool for
// GET /api/v0/work-items/evidence, GET /api/v0/work-items, and
// GET /api/v0/work-items/{work_item_key} (#12262/#12264), handed to the
// pinned coreserve.NewCoreServeMux as CoreServeDeps.DB, which builds
// core's work-item store and handler from it. No boot wiring lives here: the
// boot step is cmd/eshu-api/workitem_boot.go. It opens this pool only
// when ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE is on, ESHU_QUERY_PROFILE is
// blank or production, a shared key is configured, and the DSN is set.
// Before opening it, the boot checks the sixteenth primary-line
// poolbudget term (after the semantic search reader, validating the
// 59-of-124 prefix ahead of the service-catalog reader, Wave 2's
// manifest, correlations, and incident readers, the twenty-first
// codeowners reader, and the twenty-second and final compare reader,
// whose full default sum is 71 of 124 with 53 spare, 894 of 1000 on
// 1+1 replicas, and 965 of 1000 on 2+1 replicas); after opening it,
// the boot
// probes the role and builds the mux only after a compatible probe. This
// package serves only behind that flag, dark by default.
//
// The reads themselves are core's: the library mux runs core's work-item
// handler at the pinned parent, so this package keeps no copy of any
// query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby, and
//     read-only refusals and the forced search_path=public have one
//     implementation. The pin forces no read-only session: write
//     refusal rests on the grants alone (the live proof checks it).
//     Every statement emits one "work item read" postgresql/read span
//     (codeflowread's connector shape). Connect errors are a
//     ConnectError with fixed text and a closed reason, counted by the
//     boot on the work_items_read pool label.
//   - The grant manifest (Grants) and boot probe (Probe). coreserve
//     exports no work-item read grant manifest, so the rows are
//     dest-authored in core's grant vocabulary: column SELECT on
//     fact_records (10 columns), ingestion_scopes (2 columns),
//     scope_generations (3 columns), and work_items_current (29 columns,
//     excluding bookkeeping columns fencing_token and row_updated_at),
//     plus USAGE on schema public (44 columns across 4 tables). Probe
//     is the dest-owned presence, privilege, and minimal-shape probe
//     with compatible, incompatible, and absent verdicts, and never
//     queries eshu_schema_migrations. grants_pin_test.go digest-pins
//     every core file the census rests on and asserts the parent and
//     coreserve module versions by name, so any bump or edit fails a
//     test here until the legs are re-censused.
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

package workitemread
