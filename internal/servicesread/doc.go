// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package servicesread owns the dedicated least-privilege PostgreSQL reader
// pool and boot schema probe for the dark services local-compute lane
// (epic eshu-hq/eshu-api#69, issues #277 api-surface/endpoints, #278 context,
// #279 downstream-consumers, #280 intelligence-report, #281 story; census
// docs/decisions/services-census.md) and, via lazy reuse of the shared
// servicesReader runtime, the two dark Wave 2G workloads local-compute lanes
// (#314 GET /api/v0/workloads/{workload_id}/context behind
// ESHU_API_WORKLOADS_CONTEXT_COMPUTE and #315
// GET /api/v0/workloads/{workload_id}/story behind
// ESHU_API_WORKLOADS_STORY_COMPUTE; census docs/decisions/workloads-census.md).
//
// Role and grants:
//
//   - Suggested login role: eshu_api_services_read (ReaderRole).
//
//   - Grants: USAGE on schema public plus column-level SELECT on the exact
//     23 relations (22 tables + 1 SECURITY INVOKER view
//     container_image_identity_current_supports) and 265 columns the pinned
//     coreserve entity/service and serviceintelhttp handlers reach (136 at
//     v0.9.3, +20 kubernetes_live_objects_current columns at v0.9.14, +64
//     columns across incidents_current, observability_assets_current, and
//     pagerduty_entities_current at v0.9.18 for parallel observability/incident
//     enrichment on service story, +34 columns across five active supply-chain
//     posture tables after eshu#13107 / v0.9.25 retired the supports backfill
//     and dirty readiness tables, and +11 columns at v0.9.24 for alert
//     coverage and KEV/provider metadata) on
//     #277, #278, #279, #280, and #281 (including fact_records.stable_fact_key
//     for #280 incident evidence loading, while explicitly omitting
//     content_files.content_lower, fact_records.schema_version, and every
//     unrelated table).
//
//   - Functions: Probe checks EXECUTE on eshu_content_substring_indexes_valid()
//     and eshu_require_content_substring_indexes_ready() (both security-invoker,
//     reading content_substring_index_state), whose EXECUTE defaults to PUBLIC
//     and therefore needs no GRANT row while still failing closed at boot if
//     revoked from PUBLIC.
//
//   - Workloads reuse (+0 delta): #314 and #315 reach 8 tables / 45 columns
//     and the same 2 functions, all strict subsets of Grants and
//     censusFunctions (+0 tables, +0 columns, +0 functions, +0 poolbudget
//     terms; workload handlers/helpers and additional SQL-bearing service/content
//     files are pinned at coreserve v0.9.3 in grants_workloads_pin_test.go
//     alongside the 40 SQL-bearing files in grants_pin_test.go, and runtime
//     least-privilege reach is proven by TestWorkloadsCombinedLive).
//
// Pool and budget:
//   - Env vars: ESHU_API_SERVICES_READ_DSN (secret, never logged or rendered;
//     read only when ESHU_API_SERVICES_COMPUTE,
//     ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE,
//     ESHU_API_WORKLOADS_CONTEXT_COMPUTE, or ESHU_API_WORKLOADS_STORY_COMPUTE
//     is on), ESHU_API_SERVICES_READ_MAX_CONNS (DefaultMaxConns = 2, MinMaxConns = 2).
//   - PoolName: "services_read"; ReadSpanName: "services read".
//   - Primary-pinned lazily connecting pool opened via adminwrite.OpenPinnedWith
//     and wrapped with coreserve.NewBoundedConnector + codeflowread.WrapConnectorWithName.
//   - Joins internal/poolbudget.PrimaryLine as the twenty-third and final
//     primary-line consumer (ServicesReadConns = 2; 71 -> 73 <= 124 per replica,
//     51 spare; 898/1000 on 1+1 replicas; 971/1000 on 2+1 replicas).
//
// #280 (GET /api/v0/services/{service_name}/intelligence-report) mounts
// coreserve.MountServiceIntelligenceReport (coreserve v0.9.3) behind its own
// dark flag (ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE), sharing this pool
// for entity enrichment + durable incident evidence alongside supplyread for
// durable supply-chain impact aggregates (zero extra poolbudget terms).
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

package servicesread
