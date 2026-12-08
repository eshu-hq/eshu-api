// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package contentread owns the content reader pool and the
// least-privilege grant manifest of its role (epic eshu-hq/eshu-api#69
// content section, #400-#406; binding ruling on #69, comment
// 7397169629; record docs/decisions/content-census.md): one pool for
// the seven content POSTs, handed to the pinned coreserve.NewCoreServeMux
// as CoreServeDeps.DB, which builds core's content reader and
// ContentHandler from it. No boot wiring lives here: the boot step is
// cmd/eshu-api/content_boot.go. It opens this pool only when a content
// compute flag is on, the local embedder value is valid,
// ESHU_QUERY_PROFILE is blank or production, a shared key is configured
// and the DSN is set. Before opening it, the boot checks the
// fourteen-term poolbudget prefix (ahead of the fifteenth semantic
// search reader, the sixteenth work-item evidence reader, the
// seventeenth service-catalog reader, the eighteenth Wave 2 manifest
// reader, the nineteenth Wave 2 correlations reader, the twentieth
// Wave 2 incident reader, the twenty-first codeowners reader, and the
// twenty-second and final compare
// reader); after opening it, the boot probes
// the role and builds the mux only after a compatible probe. This package
// serves only behind those flags, dark by default.
//
// The reads themselves are core's: the library mux runs core's content
// handlers at the pinned parent, so this package keeps no copy of any
// query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby, and
//     read-only refusals and the forced search_path=public have one
//     implementation. The pin forces no read-only session: write
//     refusal rests on the grants alone (the live proof checks it).
//     Every statement emits one "content read" postgresql/read span
//     (codeflowread's connector shape). Connect errors are a
//     ConnectError with fixed text and a closed reason, counted by the
//     boot on the content_read pool label. The code-content pool is
//     not reused: it is graph-coupled and over-granted for this family.
//   - The grant manifest (Grants) and boot probe (Probe). coreserve
//     v0.8.2 exports no content-read manifest, so the rows are
//     dest-authored in core's grant vocabulary: column SELECT on
//     content_files, content_entities, ingestion_scopes, and
//     content_substring_index_state, plus EXECUTE on all three
//     readiness functions, including
//     eshu_require_content_lower_trgm_index_ready, which the
//     code-content manifest omits. Probe is the dest-owned presence,
//     privilege, and minimal-shape probe with compatible, incompatible,
//     and absent verdicts. grants_pin_test.go digest-pins every core
//     file the census rests on and asserts the parent and coreserve
//     module versions by name, so any bump or edit fails a test here
//     until the legs are re-censused.
//
// The pool-budget condition is cleared for ops-qa by the 2026-12-05
// primary re-census (internal/poolbudget: 71 of 124 per replica across
// all twenty-two terms including the semantic search reader, work-item
// evidence reader, service-catalog reader, Wave 2 manifest reader,
// Wave 2 correlations reader, Wave 2 incident reader, codeowners
// reader, and compare reader, 53 spare, 894 of 1000 on 1+1 replicas,
// 965 of 1000 on 2+1 replicas; ops-prod remains uncensused). Live
// enablement of content
// flags still waits on the deployed boot probe and the ruled latency
// and pool-sizing harness run on the deployed build.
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

package contentread
