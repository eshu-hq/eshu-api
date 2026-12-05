# Service-catalog correlations compute census (`GET /api/v0/service-catalog/correlations`, `#276`)

Status: Censused and implemented behind `ESHU_API_SERVICE_CATALOG_COMPUTE` (dark by default).

## Surface & ownership

- Route: `GET /api/v0/service-catalog/correlations` (v0 canonical and v1 alias via `Server.Handler`).
- Flag: `ESHU_API_SERVICE_CATALOG_COMPUTE` (`1` / `true`, trimmed, case-insensitive). Default OFF forwards byte-for-byte to core.
- Auth: `w8bNarrowReadGate` terminates valid shared-key callers locally, relays scoped/OIDC bearers and session cookies to core, and rejects keyless or junk-cookie callers locally with `401`.
- Graph dependency: None (`CoreServeDeps.Graph = nil`; upstream `CatalogHandler` mounts with graph disabled when Postgres-only correlations run).
- Query profile: `ESHU_QUERY_PROFILE` must be empty or `"production"`; any other value refuses boot.

## Least-privilege Postgres role (`internal/servicecatalogread`)

- Suggested role: `eshu_api_service_catalog_read` (`PoolName = "service_catalog_read"`, `DefaultMaxConns = 2`, `MinMaxConns = 2`).
- DSN / max conns: `ESHU_API_SERVICE_CATALOG_READ_DSN`, `ESHU_API_SERVICE_CATALOG_READ_MAX_CONNS`.
- Required grants (`internal/servicecatalogread.Grants()`):
  - `USAGE ON SCHEMA public`
  - `SELECT (fact_id, fact_kind, generation_id, is_tombstone, payload, scope_id, source_uri) ON public.fact_records` (7 columns)
  - `SELECT (active_generation_id, payload, scope_id, scope_kind) ON public.ingestion_scopes` (4 columns)
  - `SELECT (generation_id, scope_id, status) ON public.scope_generations` (3 columns)

### Critical silent-degradation & selector guards

1. **`fact_records.source_uri` silent degradation:** Core's `ListServiceCatalogLocalDescriptorEvidenceQuery` catches SQL `42501` privilege failures on `fact_records.source_uri` and silently degrades the response to `local_descriptors.state = "unavailable"` with HTTP `200` rather than returning `500`. `servicecatalogread.Probe` therefore explicitly asserts `fact_records.source_uri` `SELECT` privilege before wiring the mux, and `TestServiceCatalogCorrelationsLive` proves `local_descriptors.state != "unavailable"` when granted and silent degradation when revoked.
2. **Non-canonical `repository_id` selector matching:** Core's repository catalog lookup resolves non-canonical `repository_id` values (e.g., `org/repo` slugs) from `ingestion_scopes.payload` filtered by `ingestion_scopes.scope_kind = 'repository'`. Both columns are granted, validated by `Probe`, and verified in differential parity tests (including `404` unknown and `409` ambiguous selectors).
3. **JSONB shape checks & migrations exclusion:** `Probe` checks `pg_catalog.jsonb` on both `fact_records.payload` and `ingestion_scopes.payload` and never queries `eshu_schema_migrations`.

## Primary-line pool budget

- Opens as the **16th** primary-line term after `workItemReader` (`PrimaryDefaultDemand() = 59` across 16 consumers, `65` connections per replica spare on the `124` share).

## Upstream digest pins (`coreserve v0.8.2`)

Pinned in `internal/servicecatalogread/grants_pin_test.go` against `github.com/eshu-hq/eshu/go@v0.0.0-20261204204624-96d23482bb2d`:
- `internal/query/service/{catalog,catalog_correlations,catalog_evidence_summary,catalog_correlation_read_admission}.go`
- `internal/query/content_reader_repository_catalog.go`
- `internal/query/selector/selector.go`
- `internal/query/serve_router.go`
- `internal/storage/postgres/migrations/{001_ingestion_scopes,002_scope_generations,003_fact_records}.sql`
