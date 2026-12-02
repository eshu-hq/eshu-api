// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package impactread owns the impact reader pool and the
// least-privilege grant manifest of its role (epic eshu-hq/eshu-api#69
// leaf L5 head; arbiter ruling Q2.4): one pool for the impact read
// family's Postgres legs, handed to the pinned coreserve library mux
// as CoreServeDeps.DB, which builds the content reader and the
// Postgres K8s/ECS stores from it (pin serve_router.go). It mirrors
// internal/supplyread. No boot wiring lives here: the impact boot
// step that opens this pool, joins the ninth poolbudget term,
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
//     coreserve v0.7.0 exports no impact-read manifest, so the rows
//     are dest-authored from the opened store SQL at the pinned
//     parent — but in core's own grant vocabulary
//     (coreserve.AdminMutationGrant), never hand-written GRANT text:
//     Grant.Statement renders each row. The pinned
//     coreserve.ProbeAdminMutationSchema cannot judge them (its
//     expected-shape catalog covers none of these columns; see
//     probe.go), so Probe is the dest-owned presence, privilege,
//     and minimal-shape probe (table relkind, payload/metadata
//     pg_catalog.jsonb) with compatible, incompatible, and absent
//     verdicts. grants_pin_test.go digest-pins the 36 core files
//     the census rests on at the linked parent — the censused
//     store SQL, the serve wiring, the leg-dispatch files that
//     decide which store legs run, and the L7 census source below
//     — and asserts the parent and coreserve module versions by
//     name, so any bump or any edit to those files fails a test
//     here until the legs and their SQL are re-censused.
//
// REQUIRED (not closed by this package, named here so no flag-ON
// claim outruns it):
//
//   - The fact-table grants for the L7 legs (#425), censused in
//     grants.go but deliberately not granted here. At L7 the role
//     gains exactly these column-level SELECT rows, no wider:
//     fact_records (fact_id, fact_kind, generation_id, is_tombstone,
//     payload, scope_id), ingestion_scopes (active_generation_id,
//     scope_id), and scope_generations (generation_id, scope_id,
//     status) — the union of the ECS task store
//     (impact/deployment/ecs_task_store.go, ListRunningTasks) and
//     both live pod-template stores (live_evidence_store.go,
//     live_evidence_store_declared.go), whose fact/scope/generation
//     join is a subset of the ECS rows. grants_pin_test.go keeps
//     those store files and the fact-table migrations (001/002/003)
//     digest-pinned as the census source, so a core edit to them
//     fails here long before L7 grants from a stale census.
//   - The TraceContext/Entity-pin surface for #419/#425 beyond the
//     fact rows above. The pin's DeploymentTraceContext backend
//     builds an entity.Handler over the same ContentReader (pin
//     family_impact_trace_deployment.go), whose Postgres legs reach
//     ContentStore methods beyond the impact legs censused in
//     grants.go. Those columns are NOT granted here and were not
//     opened for this census; they are settled at L7 with digest
//     pinning before #419/#425 flip, exactly as
//     docs/decisions/impact-census.md records. Until then a role
//     holding only Grants is not uniformly refused on that surface:
//     its entity legs run over the same wide-ten content_entities
//     columns this census grants and would succeed; the closure as
//     a whole fails closed (permission denied) on its ungranted
//     file legs — commit_sha, content_hash, and artifact_type —
//     never to be widened by guesswork.
//   - The remaining ContentReader surface (file reads, searches,
//     and every other method the shared mux's non-impact handlers
//     run over the same DB handle). Grants covers only the impact
//     PG legs named in grants.go; it is not a general content-read
//     role, and no other lane may ride this pool.
package impactread
