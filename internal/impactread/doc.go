// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package impactread owns the impact reader pool and the
// least-privilege grant manifest of its role (epic eshu-hq/eshu-api#69
// leaf L5 head; arbiter ruling Q2.4): one pool for the impact read
// family's Postgres legs, handed to the pinned coreserve library mux
// as CoreServeDeps.DB, which builds the content reader and the
// Postgres K8s/ECS stores from it (pin serve_router.go). It mirrors
// internal/supplyread. No boot wiring lives here: the impact boot
// step that opens this pool, joins the poolbudget term, and switches
// the impact mux DB to it lands with the L5-head integration, so
// this package is dark until then.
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
//     coreserve v0.6.2 exports no impact-read manifest, so the rows
//     are dest-authored from the opened store SQL at the pinned
//     parent — but in core's own grant vocabulary
//     (coreserve.AdminMutationGrant), never hand-written GRANT text:
//     Grant.Statement renders each row. The pinned
//     coreserve.ProbeAdminMutationSchema cannot judge them (its
//     expected-shape catalog covers none of these columns; see
//     probe.go), so Probe is the dest-owned presence, privilege,
//     and minimal-shape probe (table relkind, payload/metadata
//     pg_catalog.jsonb) with compatible, incompatible, and absent
//     verdicts. grants_pin_test.go pins the pinned parent the
//     census was taken against, so a coreserve bump fails a test
//     here until the SQL is re-censused.
//
// REQUIRED (not closed by this package, named here so no flag-ON
// claim outruns it):
//
//   - The TraceContext/Entity-pin surface for #419/#425. The pin's
//     DeploymentTraceContext backend builds an entity.Handler over
//     the same ContentReader (pin
//     family_impact_trace_deployment.go), whose Postgres legs reach
//     ContentStore methods beyond the nine impact legs censused in
//     grants.go. Those columns are NOT granted here and were not
//     opened for this census; they are settled at L7 with digest
//     pinning before #419/#425 flip, exactly as
//     docs/decisions/impact-census.md records. Until then a role
//     holding only Grants must be expected to fail those legs
//     closed (permission denied), never to be widened by guesswork.
//   - The remaining ContentReader surface (file reads, searches,
//     and every other method the shared mux's non-impact handlers
//     run over the same DB handle). Grants covers only the impact
//     PG legs named in grants.go; it is not a general content-read
//     role, and no other lane may ride this pool.
package impactread
