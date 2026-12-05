// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package correlationsread owns the shared correlations reader pool and
// the least-privilege grant manifest of its role (epic
// eshu-hq/eshu-api#69 Wave 2: kubernetes #244 and observability #246;
// records docs/decisions/kubernetes-census.md and
// docs/decisions/observability-census.md): one primary-pinned pool shared
// by GET /api/v0/kubernetes/correlations and
// GET /api/v0/observability/coverage/correlations, handed to the pinned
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
//     Handler.Content touches zero content_* tables. Probe resolves
//     every census object through world-readable pg_catalog OID joins
//     (PostgreSQL 18.7 safe without schema USAGE), rejects non-table
//     relations (relkind outside 'r'/'p'), and requires pg_catalog.jsonb
//     on fact_records.payload. grants_pin_test.go digest-pins every core
//     file the census rests on and asserts both module versions by name.
//
// Pool budget: DefaultMaxConns = 2 (internal/poolbudget: nineteenth term
// via Wave 2 reservePrimaryLinePool; 69 of 124 per replica across all
// twenty-one primary-line consumers, 55 spare, 890 of 1000 on 1+1
// replicas, 959 of 1000 on 2+1 replicas on ops-qa).
package correlationsread
