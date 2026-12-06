// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package servicesread owns the dedicated least-privilege PostgreSQL reader
// pool and boot schema probe for the dark services local-compute lane
// (epic eshu-hq/eshu-api#69, issues #277 api-surface/endpoints, #278 context,
// #279 downstream-consumers, #281 story; census docs/decisions/services-census.md).
//
// Role and grants:
//   - Suggested login role: eshu_api_services_read (ReaderRole).
//   - Grants: USAGE on schema public plus column-level SELECT on the exact
//     13 relations (12 tables + 1 SECURITY INVOKER view
//     container_image_identity_current_supports) and 135 columns the pinned
//     coreserve v0.9.0 entity/service handlers reach on #277, #278, #279, and
//     #281 (explicitly omitting content_files.content_lower,
//     fact_records.schema_version, and every unrelated table).
//   - Functions: Probe checks EXECUTE on eshu_content_substring_indexes_valid()
//     and eshu_require_content_substring_indexes_ready() (both security-invoker,
//     reading content_substring_index_state), whose EXECUTE defaults to PUBLIC
//     and therefore needs no GRANT row while still failing closed at boot if
//     revoked from PUBLIC.
//
// Pool and budget:
//   - Env vars: ESHU_API_SERVICES_READ_DSN (secret, never logged or rendered),
//     ESHU_API_SERVICES_READ_MAX_CONNS (DefaultMaxConns = 2, MinMaxConns = 2).
//   - PoolName: "services_read"; ReadSpanName: "services read".
//   - Primary-pinned lazily connecting pool opened via adminwrite.OpenPinnedWith
//     and wrapped with coreserve.NewBoundedConnector + codeflowread.WrapConnectorWithName.
//   - Joins internal/poolbudget.PrimaryLine as the twenty-third and final
//     primary-line consumer (ServicesReadConns = 2; 71 -> 73 <= 124 per replica,
//     51 spare; 898/1000 on 1+1 replicas; 971/1000 on 2+1 replicas).
//
// #280 (GET /api/v0/services/{service_name}/intelligence-report) stays on the
// core relay at coreserve v0.9.0 until MountServiceIntelligenceReport lands in
// coreserve v0.9.1; this package covers only the four v0.9.0 entity-wave
// services routes.
package servicesread
