// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package correlationsread owns the shared correlations reader pool and
// the least-privilege grant manifest of its role (epic
// eshu-hq/eshu-api#69 Wave 2: kubernetes #244 and observability #246;
// records docs/decisions/kubernetes-census.md and
// docs/decisions/observability-census.md): one primary-pinned pool shared
// by GET /api/v0/kubernetes/correlations,
// GET /api/v0/observability/coverage/correlations, (go/coreserve v0.9.14)
// the kubernetes live resource reads GET /api/v0/kubernetes/resources,
// resources/summary, and topology/{object_id}, and (go/coreserve v0.9.18,
// eshu#12237) the fleet observability reads GET /api/v0/observability/dashboards,
// /rules, and /signals, handed to the pinned
// coreserve.NewCoreServeMux as CoreServeDeps.DB. No boot wiring lives
// here: cmd/eshu-api/correlations_boot.go registers both Wave 2 lanes
// behind their independent per-section flags
// (ESHU_API_KUBERNETES_COMPUTE and ESHU_API_OBSERVABILITY_COMPUTE, both
// default OFF) and opens this pool at most once per boot when either or
// both flags are on.
//
// The reads themselves are core's: the library mux runs core's
// kubernetes and observability/coverage handlers at the pinned parent,
// so this package keeps no copy of any query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby, and
//     read-only refusals and the forced search_path=public have one
//     implementation. Every statement emits one "correlations read"
//     postgresql/read span (codeflowread's connector shape). Connect
//     errors are a ConnectError with fixed redacted text and a closed
//     reason, counted on the correlations_read pool label.
//   - The grant manifest (Grants) and boot probe (Probe). Both handlers
//     read the identical active-fact join over public.fact_records
//     (6 columns), public.ingestion_scopes (2 columns), and
//     public.scope_generations (3 columns); observability's unused
//     Handler.Content touches zero content_* tables. The live resource
//     reads add public.kubernetes_live_objects_current (22 columns:
//     the 20 liveObjectColumns of kubernetes/resources_sql.go plus the
//     environment filter and node_instance_type summary bucket); v0.9.18
//     adds public.observability_assets_current (23 columns, 5 tables / 56
//     columns total) for fleet observability assets and graph-bound filters. Probe resolves
//     every census object through world-readable pg_catalog OID joins
//     (PostgreSQL 18.7 safe without schema USAGE), rejects non-table
//     relations (relkind outside 'r'/'p'), and requires pg_catalog.jsonb
//     on fact_records.payload. grants_pin_test.go digest-pins every core
//     file the census rests on and asserts both module versions by name.
//
// Pool budget: DefaultMaxConns = 2 (internal/poolbudget: nineteenth term
// via Wave 2 reservePrimaryLinePool; 71 of 124 per replica across all
// twenty-two primary-line consumers, 53 spare, 894 of 1000 on 1+1
// replicas, 965 of 1000 on 2+1 replicas on ops-qa).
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

package correlationsread
