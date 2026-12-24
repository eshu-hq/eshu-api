# Service-catalog correlations compute census (`GET /api/v0/service-catalog/correlations`, `#276`)

Status: Censused and implemented behind `ESHU_API_SERVICE_CATALOG_COMPUTE` (dark by default).

## Surface & ownership

- Route: `GET /api/v0/service-catalog/correlations` (v0 canonical and v1 alias via `Server.Handler`).
- Flag: `ESHU_API_SERVICE_CATALOG_COMPUTE` (`1` / `true`, trimmed, case-insensitive). Default OFF forwards byte-for-byte to core.
- Auth: `w8bNarrowReadGate` terminates valid shared-key callers locally, relays scoped/OIDC bearers and session cookies to core, and rejects keyless or junk-cookie callers locally with `401`. Empty `ESHU_API_KEY` logs an error at boot, opens no reader pool or mux, and answers `401` on every caller even when `ESHU_SCOPED_TOKENS_FILE` is set.
- Method & subpath confinement: exact `GET`/`HEAD /api/v0/service-catalog/correlations` execute in the pinned `coreserve` mux for shared-key callers (matching Go's `GET` pattern parity with core); trailing-slash `GET`/`HEAD /api/v0/service-catalog/correlations/` reach the pinned `coreserve` mux and answer `404` matching core's exact-path mount; for shared-key callers, `GET`/`HEAD` subpaths beyond `/` (e.g. `/extra`) answer `404` locally with zero library and zero core contact; foreign credentials (scoped/OIDC bearer, browser session cookies) relay to core at `w8bNarrowReadGate` (including on `GET`/`HEAD` subpaths beyond `/`) with zero local library contact; non-`GET`/non-`HEAD` methods (`POST`, `PUT`, `OPTIONS`) do not match the `GET` pattern on `w8bNarrowWave` and fall through to the generic `/api/` core relay (identical to flag-OFF, never invoking the local library).
- Request budget: `30s` (`ServiceCatalogRequestBudget`). Retryable `503` with `Retry-After: 1` applies only when the `30s` request budget expires with nothing written by the library, while any status written by the pinned library on context deadline (for example `500`) passes through unchanged with no `Retry-After`.
- Graph dependency: None (`CoreServeDeps.Graph = nil`; upstream `CatalogHandler` mounts with graph disabled when Postgres-only correlations run).
- Query profile: `ESHU_QUERY_PROFILE` must be empty or `"production"`; any other value refuses boot.

## Shared-key identity lookup and audit carve-out (#69)

**Shared-key identity lookup (carve-out).** `core-api` builds its scoped-token chain over its PostgreSQL identity database (`DB != nil`), so a shared-key request to core performs a PostgreSQL identity-token lookup before the shared-key compare (`internal/query/auth.go`). The local service-catalog correlations lane builds its chain via `supplyChainChain` (`DB: nil`) and sets `GovernanceAudit: nil`, so a shared-key request performs no PostgreSQL identity lookup and appends no governance-audit rows. Three behaviours therefore differ, by design:

1. While core's identity store is unavailable, core answers `503` and appends a `DecisionUnavailable` governance row, whereas the local lane answers from the `service_catalog_read` pool and appends no row.
2. On any other identity-store error, core answers `401` and appends a denial row, whereas the local lane answers normally.
3. If the shared key's value is also an issued scoped token (identity table, OIDC, or `ESHU_SCOPED_TOKENS_FILE`), core serves the request as that scoped principal and the local lane (`DB: nil` without that DB token) serves it as the shared principal.

Parity claims for the service-catalog correlations compute lane exclude these three cases, and the local lane appends no governance-audit rows in any case. Characterization proof: `cmd/eshu-api/w8bnarrow_pg_carveout_test.go` (`TestW8bNarrowPGCarveout_DBNilChainServesLocally`).

**Pre-live-enablement checks (before enabling `ESHU_API_SERVICE_CATALOG_COMPUTE` in any live environment):** record on `eshu-hq/eshu-api#69` / `#276`:

1. Owner acceptance of the shared-key identity-lookup and zero-audit carve-out.
2. A read-only check on the target deployment confirming the shared key's token hash is absent from the PostgreSQL identity token table and the shared key is absent from `ESHU_SCOPED_TOKENS_FILE`.
3. Confirmation of whether operators alert on `DecisionUnavailable` audit rows or `eshu_dp_auth_identity_store_unavailable_total` for service-catalog traffic.
4. Confirmation that `core-api` runs `ESHU_QUERY_PROFILE` unset or `production` and uses the same `ESHU_API_V0_SUNSET_DATE`.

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

- Opens as the **17th** primary-line term after `workItemReader` (validating the 17-term prefix of `61`, `874` of `1000` on `1+1`), ahead of Wave 2's `manifestReader` (18th, `63` prefix, `878` total), `correlationsReader` (19th, `65` prefix, `882` total), and `incidentReader` (20th, `67` prefix, `886` total, via `reservePrimaryLinePool`), `codeownersReader` (21st, `69` prefix, `890` total), and `compareReader` (22nd and final: `PrimaryDefaultDemand() = 71` across 22 consumers, `53` connections per replica spare on the `124` share, `894` of `1000` on `1+1`, `965` of `1000` on `2+1` where `71 <= 82`).

## Upstream digest pins (`coreserve v0.8.2`)

Pinned in `internal/servicecatalogread/grants_pin_test.go` against `github.com/eshu-hq/eshu/go@v0.0.0-20261204204624-96d23482bb2d`:
- `internal/query/service/{catalog,catalog_correlations,catalog_evidence_summary,catalog_correlation_read_admission}.go`
- `internal/query/content_reader_repository_catalog.go`
- `internal/query/selector/selector.go`
- `internal/query/serve_router.go`
- `internal/storage/postgres/migrations/{001_ingestion_scopes,002_scope_generations,003_fact_records}.sql`
