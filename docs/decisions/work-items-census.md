# Work-item evidence compute census (`GET /api/v0/work-items/evidence`, `#313`)

Status: Censused and implemented behind `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` (dark by default).

## Surface & ownership

- Route: `GET /api/v0/work-items/evidence` (v0 canonical and v1 alias via `Server.Handler`).
- Flag: `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` (`1` / `true`, trimmed, case-insensitive). Default OFF forwards byte-for-byte to core.
- Auth: `w8bNarrowReadGate` terminates valid shared-key callers locally, relays scoped/OIDC bearers and session cookies to core, and rejects keyless or junk-cookie callers locally with `401`. Empty `ESHU_API_KEY` logs an error at boot, opens no reader pool or mux, and answers `401` on every caller even when `ESHU_SCOPED_TOKENS_FILE` is set.
- Method & subpath confinement: exact `GET`/`HEAD /api/v0/work-items/evidence` execute in the pinned `coreserve` mux for shared-key callers (matching Go's `GET` pattern parity with core); trailing-slash `GET`/`HEAD /api/v0/work-items/evidence/` reach the pinned `coreserve` mux and answer `404` matching core's exact-path mount; for shared-key callers, `GET`/`HEAD` subpaths beyond `/` (e.g. `/extra`) answer `404` locally with zero library and zero core contact; foreign credentials (scoped/OIDC bearer, browser session cookies) relay to core at `w8bNarrowReadGate` (including on `GET`/`HEAD` subpaths beyond `/`) with zero local library contact; non-`GET`/non-`HEAD` methods (`POST`, `PUT`, `OPTIONS`) do not match the `GET` pattern on `w8bNarrowWave` and fall through to the generic `/api/` core relay (identical to flag-OFF, never invoking the local library).
- Request budget: `30s` (`WorkItemEvidenceRequestBudget`). Retryable `503` with `Retry-After: 1` applies only when the `30s` request budget expires with nothing written by the library, while any status written by the pinned library on context deadline (for example `500`) passes through unchanged with no `Retry-After`.
- Graph dependency: None (`CoreServeDeps.Graph = nil`).
- Query profile: `ESHU_QUERY_PROFILE` must be empty or `"production"`; any other value refuses boot.

## Shared-key identity lookup and audit carve-out (#69)

**Shared-key identity lookup (carve-out).** `core-api` builds its scoped-token chain over its PostgreSQL identity database (`DB != nil`), so a shared-key request to core performs a PostgreSQL identity-token lookup before the shared-key compare (`internal/query/auth.go`). The local work-item evidence lane builds its chain via `supplyChainChain` (`DB: nil`) and sets `GovernanceAudit: nil`, so a shared-key request performs no PostgreSQL identity lookup and appends no governance-audit rows. Three behaviours therefore differ, by design:

1. While core's identity store is unavailable, core answers `503` and appends a `DecisionUnavailable` governance row, whereas the local lane answers from the `work_items_read` pool and appends no row.
2. On any other identity-store error, core answers `401` and appends a denial row, whereas the local lane answers normally.
3. If the shared key's value is also an issued scoped token (identity table, OIDC, or `ESHU_SCOPED_TOKENS_FILE` when `ScopedTokenResolver` resolves it before the shared-key compare), core serves the request as that scoped principal and the local lane (`DB: nil` without that DB token) serves it as the shared principal.

Parity claims for the work-item evidence compute lane exclude these three cases, and the local lane appends no governance-audit rows in any case. Characterization proof: `cmd/eshu-api/w8bnarrow_pg_carveout_test.go` (`TestW8bNarrowPGCarveout_DBNilChainServesLocally`).

**Pre-live-enablement checks (before enabling `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` in any live environment):** record on `eshu-hq/eshu-api#69` / `#313`:

1. Owner acceptance of the shared-key identity-lookup and zero-audit carve-out.
2. A read-only check on the target deployment confirming the shared key's token hash is absent from the PostgreSQL identity token table and the shared key is absent from `ESHU_SCOPED_TOKENS_FILE`.
3. Confirmation of whether operators alert on `DecisionUnavailable` audit rows or `eshu_dp_auth_identity_store_unavailable_total` for work-item evidence traffic.
4. Confirmation that `core-api` runs `ESHU_QUERY_PROFILE` unset or `production` and uses the same `ESHU_API_V0_SUNSET_DATE`.

## Least-privilege Postgres role (`internal/workitemread`)

- Suggested role: `eshu_api_work_items_read` (`PoolName = "work_items_read"`, `DefaultMaxConns = 2`, `MinMaxConns = 2`).
- DSN / max conns: `ESHU_API_WORK_ITEMS_READ_DSN`, `ESHU_API_WORK_ITEMS_READ_MAX_CONNS`.
- Required grants (`internal/workitemread.Grants()`):
  - `USAGE ON SCHEMA public`
  - `SELECT (fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, schema_version, scope_id, source_confidence) ON public.fact_records` (9 columns)
  - `SELECT (active_generation_id, scope_id) ON public.ingestion_scopes` (2 columns)
  - `SELECT (generation_id, scope_id, status) ON public.scope_generations` (3 columns)
- Boot probe (`workitemread.Probe`): verifies `public` `USAGE`, table `relkind IN ('r','p')`, exact 14 column `SELECT` privileges via `pg_catalog` OIDs, and `pg_catalog.jsonb` type on `fact_records.payload`; never queries `eshu_schema_migrations`.

## Primary-line pool budget

- Opens as the **16th** primary-line term after `searchReader` (validating the 16-term prefix of `59`, `870` of `1000` on `1+1`), ahead of `serviceCatalogReader` (17th, `61` prefix, `874` total), Wave 2's `manifestReader` (18th, `63` prefix, `878` total), `correlationsReader` (19th, `65` prefix, `882` total), and `incidentReader` (20th, `67` prefix, `886` total, via `reservePrimaryLinePool`), `codeownersReader` (21st, `69` prefix, `890` total), and `compareReader` (22nd and final: `PrimaryDefaultDemand() = 71` across 22 consumers, `53` connections per replica spare on the `124` share, `894` of `1000` on `1+1`, `965` of `1000` on `2+1` where `71 <= 82`).

## Upstream digest pins (`coreserve v0.9.22`, parent `dabf57564bb7`)

Pinned in `internal/workitemread/grants_pin_test.go` against `github.com/eshu-hq/eshu/go@v0.0.0-20261214143752-dabf57564bb7`:
- `internal/query/workitem/{capability,doc,evidence,evidence_read_admission,handler,handler_tracing,page,read_kinds,read_model,read_model_store,scope,sql,state,store}.go`
- `internal/query/serve_router.go`
- `internal/storage/postgres/migrations/{001_ingestion_scopes,002_scope_generations,003_fact_records,501_goal5_work_items_and_vault_inventory_current}.sql`

## Goal 5 Wave 3 re-census (`dabf57564bb7`, `eshu#12262`/`#12264`)

- Added `GET /api/v0/work-items` and `GET /api/v0/work-items/{work_item_key}` behind `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` and `w8bNarrowReadGate` (PG-only, zero new pools or flags).
- Grant delta for `eshu_api_work_items_read` (`internal/workitemread.Grants`): `+1` table (`public.work_items_current`), `+29` columns (`components`, `created_at`, `epic_key`, `external_links`, `fact_id`, `fix_versions`, `generation_id`, `issue_links`, `issue_type`, `labels`, `linked_repository_ids`, `observed_at`, `parent_key`, `priority`, `project_key`, `project_name`, `provider`, `provider_work_item_id`, `resolution`, `resolved_at`, `scope_id`, `source_url`, `sprint_name`, `sprint_state`, `status`, `subtask_keys`, `summary`, `updated_at`, `work_item_key`). Role total: 4 tables / 43 columns.
- Ungranted (refused `42501`): `fencing_token` and `row_updated_at` (reducer bookkeeping).
- Existing `eshu_api_work_items_read` roles MUST be granted these 29 columns before deploying this build, or the boot probe reports `incompatible` and the work-items lane answers local `503`.
