// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package repositoriesread owns the repositories reader pool and
// the least-privilege grant manifest of its role (epic
// eshu-hq/eshu-api#69 repositories wave L0): one pool for the
// repositories family's Postgres legs, handed to the pinned
// coreserve library mux as CoreServeDeps.DB, which builds the
// content reader, the freshness reader, the selection and
// retirement readers, and the manifest dependency store from it
// (pin serve_router.go). It mirrors internal/impactread. No boot
// wiring lives here: the boot step that opens this pool, joins
// the eleventh poolbudget term, and hands the handle to the
// repositories mux is
// cmd/eshu-api/repositories_reader_boot.go; this package serves
// only behind the repositories compute flag, dark by default.
//
// The reads themselves are core's: the library mux runs core's
// repositories handlers over ContentReader, the freshness
// composite, the page annotation readers, and the manifest
// overlay at the pinned parent, so this package keeps no copy
// of any query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB
//     opened through adminwrite.OpenPinnedWith, so the
//     superuser, standby, and read-only refusals and the forced
//     search_path=public have one implementation, exactly as
//     internal/impactread. The reads are read-replica eligible
//     under ADR-0002 section 3, but every sibling reader lane
//     pins the primary at this pin and the boot schema probe
//     must judge the primary's migration ledger, so this lane
//     pins too; replica routing is a later routing change.
//     There is no per-request standby check: the library runs
//     the queries, so the host has no statement boundary to
//     check at; the connect-time pin is the guard. Connect
//     errors are a ConnectError with fixed text and a closed
//     reason.
//   - The grant manifest (Grants) and boot probe (Probe).
//     coreserve v0.8.2 exports no repositories-read manifest,
//     so the rows are dest-authored from the opened store SQL
//     at the pinned parent — but in core's own grant
//     vocabulary (coreserve.AdminMutationGrant), never
//     hand-written GRANT text: Grant.Statement renders each
//     row. The pinned coreserve.ProbeAdminMutationSchema
//     cannot judge them (its expected-shape catalog covers none
//     of these columns; see probe.go), so Probe is the
//     dest-owned presence, privilege, and minimal-shape probe
//     (table relkind, payload/metadata pg_catalog.jsonb) with
//     compatible, incompatible, and absent verdicts.
//     grants_pin_test.go digest-pins the 106 core files the
//     census rests on at the linked parent — the censused store
//     SQL, the serve wiring, the leg-dispatch files that decide
//     which store legs run (including the #198 catalog,
//     service-catalog correlation, and #12308 deploy/config +
//     selector files, plus the v0.9.14 live Kubernetes enrichment and
//     coverage-rollup readers), and the fourteen migrations (466 and
//     473 added at v0.9.14: kubernetes_live_objects_current and
//     repository_content_coverage_summaries; 474/480/481 added at v0.9.18:
//     incidents_current, observability_assets_current, and
//     pagerduty_entities_current for deployed-infra observability/incident
//     enrichment, 19 tables / 200 columns total including fact_records.domain_family) — and asserts
//     the parent and coreserve module versions by name, so any
//     bump or any edit to those files fails a test here until
//     the legs and their SQL are re-censused.
//
// Catalog (#198, ESHU_API_CATALOG_COMPUTE):
//
//   - GET /api/v0/catalog shares this reader pool and grant
//     manifest with zero new Postgres grants and zero new
//     poolbudget terms. Its two Postgres reads —
//     ContentReader.ListWorkloadIdentities (fact_records,
//     ingestion_scopes) and
//     PostgresServiceCatalogCorrelationStore.ListServiceCatalogCorrelations
//     (fact_records, ingestion_scopes, scope_generations) — read
//     only columns already granted in Grants. The seven catalog
//     and correlation upstream files are digest-pinned in
//     grants_pin_test.go.
//
// Deployment Config (#12308, ESHU_API_REPOSITORIES_COMPUTE):
//
//   - POST /api/v0/deployment-config/query shares this reader pool
//     and grant manifest with zero new Postgres grants and zero new
//     poolbudget terms. Its Postgres reads —
//     pgdeployconfig.Store.List (content_entities columns
//     entity_id, repo_id, relative_path, entity_type, entity_name,
//     start_line, end_line, language, metadata) and
//     ContentReader.MatchRepositories (ingestion_scopes columns
//     scope_id, scope_kind, payload for non-canonical repo_id
//     selectors) — read only columns already granted in Grants. The
//     five upstream #12308 files (deploy/config/handler.go,
//     deploy/config/service_scope.go, selector/selector.go,
//     storage/postgres/deploy/config/store.go, and migration
//     453_content_entities_config_kind_partial_idx.sql) are
//     digest-pinned in grants_pin_test.go.
//
// REQUIRED (not closed by this package, named here so no flag-ON
// claim outruns it):
//
//   - The remaining ContentStore surface (entity searches,
//     GetFileLines, MatchRepositories beyond the repositories and
//     #12308 deployment-config legs, and every other method the
//     shared mux's non-repositories handlers run over the same DB
//     handle). Grants covers only the 11 D4 repositories/catalog
//     legs, the story single, and POST /api/v0/deployment-config/query
//     (#12308) named in grants.go; it is not a general content-read
//     role, and no other lane may ride this pool.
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

package repositoriesread
