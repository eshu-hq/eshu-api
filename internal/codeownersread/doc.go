// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package codeownersread owns the codeowners reader pool and the
// least-privilege grant manifest of its role (epic
// eshu-hq/eshu-api#69, issue #205, binding arbiter ruling Option 3A):
// one pool for the PostgreSQL leg of GET /api/v0/codeowners/ownership,
// handed to the pinned coreserve library mux as CoreServeDeps.DB,
// which builds the service-catalog correlation store
// (service.NewPostgresServiceCatalogCorrelationStoreWithReadStore in
// pin serve_router.go). It mirrors internal/packageregistryread and
// internal/contentread. No boot wiring lives here: the boot step that
// opens this pool, joins the twenty-first poolbudget term (ahead of
// the twenty-second and final compare reader; 71 of 124 per replica at
// full defaults, 53 spare, 894 of 1000 on 1+1 replicas, 965 of 1000 on
// 2+1 replicas), and hands the handle to the codeowners mux is
// cmd/eshu-api/codeowners_reader_boot.go; this package serves only
// behind ESHU_API_CODEOWNERS_COMPUTE, dark by default.
//
// The read itself is core's: the library mux runs core's
// CodeownersOwnershipHandler at the pinned parent, so this package
// keeps no copy of any query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby,
//     and read-only refusals and the forced search_path=public have
//     one implementation. Open wraps the driver connector with
//     codeflowread.WrapConnectorWithName(inner, ReadSpanName) so every
//     autocommit SELECT emits a postgresql/read store span labeled
//     "codeowners read". Connect errors are a ConnectError with fixed
//     text and a closed reason.
//   - The grant manifest (Grants) and boot probe (Probe).
//     coreserve v0.8.2 exports no codeowners-read manifest, so the
//     rows are dest-authored from ListServiceCatalogCorrelationsQuery
//     at the pinned parent — in core's own grant vocabulary
//     (coreserve.AdminMutationGrant), never hand-written GRANT text.
//     The pinned coreserve.ProbeAdminMutationSchema cannot judge these
//     columns, so Probe is the dest-owned presence, privilege, and
//     minimal-shape probe with compatible, incompatible, and absent
//     verdicts (checking pg_catalog, has_schema_privilege,
//     has_column_privilege, and pg_catalog.jsonb on
//     fact_records.payload). grants_pin_test.go digest-pins the 15
//     core files the census rests on and asserts both module versions
//     by name, so any bump or edit to those files fails a test here
//     until the census is retaken.
//
// The probe is at-least and additive: a role holding more than Grants
// still probes compatible. The manifest names exactly 11 columns
// across 3 tables (fact_records, ingestion_scopes, scope_generations)
// and zero SQL functions. The graph legs ride the shared graphread
// QueryRunner, not this pool.
package codeownersread
