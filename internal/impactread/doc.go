// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package impactread owns the impact reader pool and the
// least-privilege grant manifest of its role (epic eshu-hq/eshu-api#69
// leaf L5 head; arbiter ruling Q2.4): one pool for the impact read
// family's Postgres legs, handed to the pinned coreserve library mux
// as CoreServeDeps.DB, which builds the content reader and the
// Postgres K8s/ECS stores from it (pin serve_router.go). It mirrors
// internal/supplyread. No boot wiring lives here: the impact boot
// step that opens this pool, joins the tenth poolbudget term,
// and hands the handle to the impact mux is
// cmd/eshu-api/impact_reader_boot.go; this package serves only
// behind the impact compute flag, dark by default.
//
// The reads themselves are core's: the library mux runs core's
// impact handlers over ContentReader, the Kubernetes pod-template
// store, and the ECS task store at the pinned parent, so this
// package keeps no copy of any query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby,
//     and read-only refusals and the forced search_path=public have
//     one implementation, exactly as internal/supplyread. The reads
//     are read-replica eligible under ADR-0002 section 3, but every
//     sibling reader lane pins the primary at this pin and the boot
//     schema probe must judge the primary's migration ledger, so
//     this lane pins too; replica routing is a later routing change.
//     There is no per-request standby check: the library runs the
//     queries, so the host has no statement boundary to check at;
//     the connect-time pin is the guard. Connect errors are a
//     ConnectError with fixed text and a closed reason.
//   - The grant manifest (Grants) and boot probe (Probe).
//     coreserve v0.8.2 exports no impact-read manifest, so the rows
//     are dest-authored from the opened store SQL at the pinned
//     parent — but in core's own grant vocabulary
//     (coreserve.AdminMutationGrant), never hand-written GRANT text:
//     Grant.Statement renders each row. The pinned
//     coreserve.ProbeAdminMutationSchema cannot judge them (its
//     expected-shape catalog covers none of these columns; see
//     probe.go), so Probe is the dest-owned presence, privilege,
//     and minimal-shape probe (table relkind, payload/metadata
//     pg_catalog.jsonb) with compatible, incompatible, and absent
//     verdicts. At coreserve v0.9.14 the census adds the live
//     Kubernetes enrichment row on kubernetes_live_objects_current
//     (docs/decisions/impact-census.md, "Re-census at coreserve
//     v0.9.14"); at coreserve v0.9.18 (eshu#12237) it adds
//     incidents_current (22 cols), observability_assets_current (23 cols),
//     and pagerduty_entities_current (19 cols); at coreserve v0.9.23 it
//     adds fact_records.domain_family and kubernetes_live_objects_current
//     (generation_id, group_version_resource) (13 tables, 143 cols total)
//     for parallel observability/incident enrichment on resource
//     investigations. grants_pin_test.go digest-pins the core files
//     the census rests on at the linked parent — the censused
//     store SQL, the serve wiring, the leg-dispatch files that
//     decide which store legs run, the L7 closure sources, and the
//     live Kubernetes enrichment sources — and asserts the parent and coreserve module versions by
//     name, so any bump or any edit to those files fails a test
//     here until the legs and their SQL are re-censused.
//
// REQUIRED (not closed by this package, named here so no flag-ON
// claim outruns it):
//
//   - The remaining ContentReader surface (every other method
//     the shared mux's non-impact handlers run over the same DB
//     handle). Grants covers only the impact PG legs named in
//     grants.go — at L7 including the fact-table rows for #425
//     and the exact TraceContext/Entity closure for #419/#425
//     (the pin's DeploymentTraceContext backend,
//     family_impact_trace_deployment.go, over entity workload
//     context and service enrichment at operation
//     "deployment_trace"; grants.go names every method, its SQL
//     files, and the legs checked and excluded). It is not a
//     general content-read role, and no other lane may ride this
//     pool. grants_pin_test.go digest-pins the census sources,
//     so a core edit to any censused leg fails here until the
//     closure is re-censused.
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

package impactread
