# Service-catalog correlations compute contract (`GET /api/v0/service-catalog/correlations`, `#276`)

- **Flag:** `ESHU_API_SERVICE_CATALOG_COMPUTE` (default OFF).
- **Reader pool:** `ESHU_API_SERVICE_CATALOG_READ_DSN`, `ESHU_API_SERVICE_CATALOG_READ_MAX_CONNS` (`DefaultMaxConns = 2`, `MinMaxConns = 2`, `PoolName = "service_catalog_read"`, role `eshu_api_service_catalog_read`).
- **Flag OFF invariant:** Reader config and DSN are not read; no pool opens; requests forward byte-for-byte to core through `w8bNarrowReadGate`.
- **Flag ON invariants (zero-core guarantee for valid shared-key callers):**
  1. `ESHU_QUERY_PROFILE` must be blank or `"production"`, otherwise boot fails closed.
  2. `s.core == nil` answers permanent local `503` (no `Retry-After`) without entering the library.
  3. Unset DSN, incompatible/failed boot probe, or nil handler leaves `DBReady = false` and answers permanent local `503` (no `Retry-After`) without invoking `coreserve.NewCoreServeMux` (`deps.DB == nil` never runs).
  4. `servicecatalogread.Probe` explicitly enforces `fact_records.source_uri` (preventing silent `local_descriptors.state = "unavailable"` degradation) and `ingestion_scopes.{payload,scope_kind}` (supporting non-canonical `repository_id` slug resolution and `404`/`409` selector behavior).
  5. Exact path/method confinement: `GET /api/v0/service-catalog/correlations` and trailing slash `/` reach the library (`/` yields `404`); subtree `/extra` and non-`GET` methods answer local `404` without hitting library or core.
  6. Request timeout budget: `30s` (`ServiceCatalogRequestBudget`), answering `503` with `Retry-After: 1` and `details.reason = "timeout"`.
  7. Foreign credential classes keep relaying explicitly to core; keyless and junk-cookie callers take local `401` with zero core calls.
  8. Parity across `application/json` and `application/eshu.envelope+json` matches `coreserve.NewCoreServeMux`.
- **Live proof (`live-postgres-w8bnarrow-pg`):** `internal/servicecatalogread.TestServiceCatalogReadGrantsLive` + `cmd/eshu-api.TestServiceCatalogCorrelationsLive` verify least-privilege grants, zero write privileges (`42501`), superuser/read-only refusals, all-14 per-column necessity (including `fact_records.source_uri` `Probe` failure + silent degradation), non-canonical selector resolution, telemetry spans/gauges, and differential parity.
