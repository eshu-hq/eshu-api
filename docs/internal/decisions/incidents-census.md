# Incident Context Compute Census (`eshu-api#233`)

- **Issue / Epic:** `eshu-hq/eshu-api#233` (`GET /api/v0/incidents/{incident_id}/context` and `/api/v1/incidents/{incident_id}/context` alias; Wave 2E, epic `eshu-hq/eshu-api#69`).
- **Arbiter Ruling:** Option 1 — full dark-compute ownership behind `ESHU_API_INCIDENT_COMPUTE` (default OFF).
- **Linked Parent Pin:** `github.com/eshu-hq/eshu/go@v0.0.0-20261204204624-96d23482bb2d`, `github.com/eshu-hq/eshu/go/coreserve@v0.8.2` (`41` core source/migration files digest-pinned in `internal/incidentread/grants_pin_test.go`).

## 1. P0 Store Class and Handler Inventory

- **Store class:** PostgreSQL-only (`CoreserveDeps.DB`, primary-pinned `incident_read` pool via `adminwrite.OpenPinnedWith`). Zero Neo4j/NornicDB queries and zero external provider API calls exist on `IncidentHandler`.
- **Core components wired via `coreserve.NewCoreServeMux` (`internal/query/serve_router.go`):**
  - `IncidentHandler.Context`: `PostgresIncidentContextStore` + `ServiceCatalog` correlation store (`service/catalog_correlations.go`) + `CICD` run correlation store (`cicd/run_correlations.go`) + `ContainerImageIdentity` store (`container_image_identities.go`).
  - `IncidentHandler.Authorizer`: `PostgresIncidentRepositoryAuthorizer` (`incident/store/authorizer.go`).
- **Profile & Environment:** `coreserve.QueryProfile("production")` only; `ESHU_QUERY_PROFILE` values outside `""` / `"production"` refuse boot. `CoreServeDeps.Getenv` is filtered (`func(string) string { return "" }`). `GovernanceAudit` stays `nil`.

## 2. Auth Classes and Scoped-Token `404` Non-Disclosure

| Request Credential Class | Gate (`api.w8bNarrowReadGate`) | Handling (`ESHU_API_INCIDENT_COMPUTE=1`) |
| --- | --- | --- |
| Keyless / malformed bearer / junk non-session cookie | Local reject | `401 Unauthorized`, zero core calls |
| Shared key (`Authorization: Bearer <API_KEY>`) | Terminated locally (`authorizeW8bNarrowSharedKey`) | Served by pinned `coreserve.NewCoreServeMux` over `incident_read` pool; unready/missing pieces fail closed `503 backend_unavailable` with zero core calls |
| Foreign bearer token (scoped token / OIDC) | Explicit relay (`w8bNarrowRelayExplicit`) | Forwarded to core origin (`ScopedTokenResolver` not mounted locally) |
| Browser session cookie (`Cookie: eshu_session=...`) | Explicit relay (`w8bNarrowRelayExplicit`) | Forwarded to core origin (`BrowserSessionResolver` not mounted locally) |

### Scoped-Token `404` Non-Disclosure & `403` Behavior

- When core handles a scoped token for `GET /api/v0/incidents/{incident_id}/context`, callers lacking `incident.context.read` receive `403 Forbidden`.
- When authorized by capability, `PostgresIncidentRepositoryAuthorizer.ResolveDurableIncidentRepositories` resolves confident (`exact`/`derived`) `reducer_incident_repository_correlation` facts in `fact_records`. Ambiguous, unresolved, rejected, or fuzzy service-name-only links yield an empty repository list (`[]string{}`), so the handler fails closed with `404 Not Found` instead of disclosing incident existence outside the caller's durable repository grants.
- Because `w8bNarrowReadGate` forwards foreign bearers and session cookies to core, scoped-token `403`/`404` non-disclosure semantics and governance audit records remain completely intact. When `APIKey == ""` at boot with `ESHU_API_INCIDENT_COMPUTE=1`, `wireIncidentCompute` reports `"enforcement source (shared key)"` missing and leaves the lane unwired, and `w8bNarrowReadGate` rejects requests with `401 Unauthorized` (zero core calls). When a shared key is configured but `ESHU_API_INCIDENT_READ_DSN` is unset or the role probe fails, shared-key requests fail closed locally with `503 backend_unavailable` and zero core calls.

## 3. Least-Privilege Grants & `SECURITY INVOKER` View (`internal/incidentread`)

- **Role & Pool Naming:** suggested role `eshu_api_incident_read`, pool label `incident_read`, env vars `ESHU_API_INCIDENT_READ_DSN` and `ESHU_API_INCIDENT_READ_MAX_CONNS` (default & min `2`), app name `eshu-api-incident-read`, span name `"incident read"` via `codeflowread.WrapConnectorWithName`.
- **Schema:** `USAGE` on `public`.
- **Relations Granted (`8` total):**
  1. `public.container_image_identity_current_supports` (`SECURITY INVOKER` view, `relkind = 'v'`, `'security_invoker=true' = ANY(reloptions)`): `33` projected columns.
  2. `public.container_image_identity_supports` (underlay table): `19` columns.
  3. `public.container_image_identity_scope_state` (underlay table): `13` columns.
  4. `public.content_entities`: `end_line`, `entity_id`, `entity_name`, `entity_type`, `metadata` (`pg_catalog.jsonb`), `relative_path`, `repo_id`, `start_line` (`8` columns).
  5. `public.fact_records`: `16` columns (settled empirically below).
  6. `public.ingestion_scopes`: `active_generation_id`, `scope_id` (`2` columns).
  7. `public.scope_generations`: `generation_id`, `scope_id`, `status` (`3` columns).
  8. `public.webhook_refresh_triggers`: `decision`, `event_kind`, `provider`, `pull_request_number`, `pull_request_title`, `pull_request_url`, `received_at`, `repository_full_name`, `target_sha`, `trigger_id` (`10` columns).
- **PG 18.7 Probe Safety:** `probeQuery` uses world-readable `pg_catalog` OID joins (`pg_namespace`, `pg_class`, `pg_attribute`, `pg_type`, `has_schema_privilege(n.oid, 'USAGE')`, `has_column_privilege(rel.relid, a.attnum, 'SELECT')`), avoiding `to_regclass` and text-form privilege functions that throw `"permission denied for schema"` when schema `USAGE` is missing. It requires `relkind IN ('r', 'p')` for tables and `relkind = 'v'` + `security_invoker=true` exclusively for `public.container_image_identity_current_supports`, and verifies `pg_catalog.jsonb` on `fact_records.payload` and `content_entities.metadata`.

### Minimal `fact_records` Column Set Settled on Live PG 18.7

`TestIncidentContextLive` ran a live single-column revocation sweep against `GET /api/v0/incidents/PLIVE123/context` on PostgreSQL 18.7 over `corebootstrap` (`092a` `SECURITY INVOKER` view + incident SQL). All `16` columns returned `required` (`unused=[]`):

- **Incident SQL & correlation stores (`12`):** `fact_id`, `fact_kind`, `generation_id`, `is_tombstone`, `observed_at`, `payload`, `schema_version`, `scope_id`, `source_confidence`, `source_record_id`, `source_system`, `source_uri`.
- **`092a` `container_image_identity_current_supports` legacy UNION ALL arm (`4`):** `collector_kind`, `fencing_token`, `ingested_at`, `source_fact_key`.

Because PostgreSQL 18 evaluates `SECURITY INVOKER` privileges across both UNION ALL arms of `092a` on every query to `container_image_identity_current_supports`, revoking any of those `4` view-underlay columns immediately fails live requests even when active support sets exist (`container_image_identity_supports.digest` revocation also verified failing).

## 4. Pool-Budget Impact (`internal/poolbudget`)

- Added `IncidentReadDefaultMaxConns = 2` (20th primary-line consumer via Wave 2 `reservePrimaryLinePool`, validating the 20-term prefix of `67` ahead of `codeownersread` 21st and `compareread` 22nd and final).
- Full 22-term `PrimaryDefaultDemand()` is `71` connections per replica (`53` connections per replica spare under the `124` `PrimaryPerReplicaShare` across `1 + 1` replicas, `894 / 1000` primary server max connections, and `965 / 1000` across `2 + 1` replicas where `71 <= 82`).
- `wireIncidentCompute` validates the cumulative primary-line budget via `reservePrimaryLinePool` (all 17 earlier primary pools plus any earlier Wave 2 primary-line pools plus `incident reader`) before acquiring telemetry or opening the pool; overflow refuses boot with zero pools opened.

## 5. Verification Evidence

- **Live PostgreSQL 18.7 (`ghcr.io/eshu-hq/ci-postgres-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71`, `-race -count=1`):**
  - `TestIncidentReadProbeLive`: `3.18s` (pkg `4.232s`) — verified `compatible`, `Open`, `search_path=public`, write refusal, superuser & read-only session refusals, full per-column necessity sweep on `Probe`, `SECURITY INVOKER` underlay revocation (`container_image_identity_supports.digest`, `container_image_identity_scope_state.active_set_id`, `fact_records.fencing_token`), schema `USAGE` revocation without PG error, unshaped view / wrong relkind / missing table `absent`.
  - `TestIncidentContextLive`: `3.25s` (pkg `4.419s`, `corebootstrap` `2.556s`) — verified full 12/12 evidence path response, timeline, related changes, `200`/`400`/`404`/`409` byte parity against reference `coreserve.NewCoreServeMux`, `401` local denial, zero core calls when ON, live `16`-column necessity sweep (`unused=[]`), view underlay revocation denial, and flag-OFF relay rollback.
  - Registered under `.github/workflows/ci.yml`'s `live-postgres` job (`pkgs=(... ./internal/incidentread/)`).
- **Hermetic Benchmark (`BenchmarkIncidentContextLocalVsRelay`, `linux/arm64`, `-benchmem`):**
  - `local-16`: `5593` iters, `215996 ns/op`, `172173 B/op`, `2175 allocs/op`
  - `relay-16`: `3453` iters, `290475 ns/op`, `225940 B/op`, `2279 allocs/op`

## 6. Flag-OFF Rollback Procedure

- **Runtime kill switch:** Unset `ESHU_API_INCIDENT_COMPUTE` or set `ESHU_API_INCIDENT_COMPUTE=0` / `false` and restart `eshu-api`.
- **Effect:** `applyWaveComputeLanes` skips `wireIncidentCompute`; `ESHU_API_INCIDENT_READ_DSN` is never read, `incident_read` opens `0` database connections, `PrimaryDefaultDemand` overhead drops immediately, and shared-key incident requests revert verbatim to the `core-api` forward proxy.
