# Cloud family read census (epic #69, Wave 2A)

Census and architecture record for the four `cloud` family routes
(`eshu-hq/eshu-api#202`, `#203`, `#204`, `#370`; epic `#69`), taken
against Wave 1 HEAD `d8348dbc`.

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.1`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205232949-4670f146b535`
(re-pinned from `v0.9.0` / `2a7f38a1b7d7` with zero SQL or grant deltas).
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise.

## Route classification

All four routes are pure reads already mounted by
`coreserve.NewCoreServeMux` at `v0.9.1` (zero upstream release needed):
zero writes, zero transactions, zero audit appends, and zero work-item
claims.

| Issue | Route | Wave gate | Flag | Handler (`pin:`) | Store class | Readiness guard |
|---|---|---|---|---|---|---|
| #202 | `GET /api/v0/cloud/inventory` | `w8bNarrowReadGate` | `ESHU_API_CLOUD_INVENTORY_COMPUTE` | `CloudInventoryHandler` (`query/cloud_inventory_readback.go`) | PG-only | `dbReady` (`DB != nil`) |
| #203 | `GET /api/v0/cloud/resources` | `d4ReadGate` | `ESHU_API_CLOUD_RESOURCES_COMPUTE` | `InfraHandler.listCloudResources` (`query/cloud_resources.go`) | Neo4j + PG | `dbReady && graphReady` |
| #204 | `GET /api/v0/cloud/ssm-host-inventory` | `w8bNarrowReadGate` | `ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE` | `SSMHostInventoryHandler` (`query/ssm_host_inventory_handler.go`) | Neo4j + PG | `dbReady && graphReady` |
| #370 | `POST /api/v0/cloud/runtime-drift/findings` | `driftReadGate` | `ESHU_API_CLOUD_RUNTIME_DRIFT_COMPUTE` | `CloudRuntimeDriftHandler` (`query/cloud_runtime_drift.go`) | PG-only | `dbReady` (`DB != nil`) |

## Binding pool topology and router ruling

- **Dedicated least-privilege reader package `internal/cloudread`:**
  - Role: `eshu_api_cloud_read` (`USAGE` on `public` plus column-level
    `SELECT` on the exact 26 columns across 4 tables below; zero views,
    zero SQL functions, zero write privileges).
  - Env vars: `ESHU_API_CLOUD_READ_DSN`, `ESHU_API_CLOUD_READ_MAX_CONNS`
    (`DefaultMaxConns = 2`, `MinMaxConns = 2`, `PoolName = "cloud_read"`,
    `ReadSpanName = "cloud read"`).
  - `poolbudget`: pre-allocated in `internal/poolbudget/primary.go` as the
    twenty-fourth primary-line consumer (`CloudReadDefaultMaxConns = 2`;
    full 26-consumer `PrimaryDefaultDemand() = 79 <= 124` per replica,
    45 spare on `1 + 1` replicas).
  - Primary-pinned via `adminwrite.OpenPinnedWith` +
    `codeflowread.WrapConnectorWithName(..., ReadSpanName)`.
  - Boot probe (`internal/cloudread/probe.go`): single-statement PG 18
    OID-based `pg_catalog` query verifying `relkind IN ('r', 'p')` on all
    4 tables and `pg_catalog.jsonb` on `fact_records.payload` and
    `graph_node_owner.winning_row`.
  - Digest-pinned source test (`internal/cloudread/grants_pin_test.go`)
    over `coreserve v0.9.1`, `eshu/go v0.0.0-20261205232949-4670f146b535`,
    and SHA-256 of all 19 censused upstream handler/SQL/serve/migration
    files.
- **Shared per-`*boot` weak-memoized runtime (`cmd/eshu-api/cloud_boot.go`):**
  - Enabling any subset of the four cloud flags opens at most ONE
    `cloud_read` pool (`cloud_read_pool` closer), reserves its ceiling once
    via `deps.reservePrimaryLinePool("cloud reader", cfg.MaxConns())`, and
    reuses or initializes telemetry via `deps.waveTelemetry()`.
  - Memoizes up to three lightweight `coreserve.NewCoreServeMux` instances
    per `*boot` (all with `GraphBackend: coreserve.GraphBackendNeo4j`,
    `GraphDriven: false`, `Profile: "production"`,
    `ScopedTokenResolver: nil`, `GovernanceAudit: nil`):
    1. `cloudModePGOnly` (`#202`, `#370`): `DB != nil`, `Graph == nil`,
       empty `Getenv` allowlist (`cloudGateGetenv`).
    2. `cloudModeDual` (`#203`): `DB != nil`, `Graph != nil`, empty
       `Getenv` allowlist (`cloudGateGetenv`).
    3. `cloudModeDualSSM` (`#204`): `DB != nil`, `Graph != nil`, strict
       3-variable `Getenv` allowlist (`cloudSSMGateGetenv`) forwarding ONLY
       `ESHU_SSM_HOST_MAX_CAPTURE_AGE`,
       `ESHU_SSM_HOST_MAX_CROSS_TYPE_SKEW`, and
       `ESHU_SSM_HOST_MAX_PLATFORM_OBSERVATION_AGE`.
- **Strict readiness guards (fail-closed `503`, never degraded/panic):**
  - `#202` and `#370` require `dbReady`: if `!dbReady`, the wirer returns
    `(nil, missing, nil)` so `coreserve.NewCoreServeMux` is never called
    with `DB == nil` (preventing `#202` `501` and `#370` nil-`Inner` panic
    inside `NewPostgresMultiCloudRuntimeDriftStoreWithReadStore`).
  - `#203` and `#204` require `dbReady && graphReady`: if either is false,
    the wirer returns `(nil, missing, nil)` so neither `DB == nil` nor
    `Graph == nil` reaches `coreserve.NewCoreServeMux` (preventing `#203`
    boxed-nil `500` and `#204` silent active-facts-only downgrade when
    `SSMHostInventoryHandler.Graph == nil`).
  - `GraphDriven: false` guarantees `startCoreInfraSearchKeyRead` spawns
    zero background goroutines.

## PostgreSQL census (authoritative live manifest: `internal/cloudread/grants.go`, 7 tables / 58 columns)

Original Wave 2A 4-table snapshot (`#202`, `#203`, `#204`, `#370`), updated for
`fact_records.domain_family` (`eshu#12927` migration 524). Later Wave 2A/v0.9.11/v0.9.20
additions (`cloud_resource_origin_inputs`, `dns_records_current`,
`graph_node_owner_backfill_state`, `ingestion_scopes.status`) are tracked authoritatively
in `internal/cloudread/grants.go` and `docs/reference/configuration.md`:

| Table | Columns (sorted) | Count | Consumers |
|---|---|---|---|
| `public.fact_records` | `collector_kind`, `domain_family`, `fact_id`, `fact_kind`, `fencing_token`, `generation_id`, `ingested_at`, `is_tombstone`, `observed_at`, `payload` (`jsonb`), `schema_version`, `scope_id`, `source_confidence`, `source_fact_key`, `source_record_id`, `source_system`, `source_uri`, `stable_fact_key` | 18 | `#202`, `#203`, `#204` (`SELECT fact_records.*`), `#370` |
| `public.graph_node_owner` | `uid`, `winning_row` (`jsonb`) | 2 | `#203` |
| `public.ingestion_scopes` | `active_generation_id`, `scope_id`, `scope_kind`, `source_key` | 4 | `#202`, `#203`, `#204`, `#370` |
| `public.scope_generations` | `generation_id`, `scope_id`, `status` | 3 | `#202`, `#203`, `#204` |

`#204` (`pin: query/ssm_host_inventory_facts.go`) and the `cloud_infra` partition
pruning predicates require all 18 `fact_records` columns (including `domain_family`
since `eshu#12927` migration 524).

## Neo4j Cypher census & QA-only `graphread` consent scope

`#203` (`buildCloudResourceHydrationQuery` in `pin: query/cloud_resources.go`)
and `#204` (`pin: query/ssm_host_inventory_committed.go`) run read-only
`MATCH ... RETURN` Cypher queries through the shared
`graphread.QueryRunner().WithCoreCallerDeadline().WithSpanName("cloud graph read")`
behind `graphread`'s runtime write-token scanner.

- **Consent scope:** Shared `ESHU_API_GRAPH_READ_*` usage for `#203` and
  `#204` is scoped to **the QA environment only**; **production is not
  granted** and requires a dedicated production re-census and owner
  sign-off before any production enablement.
- `#202` and `#370` are strictly PG-only and never touch `deps.Graph` or
  read `ESHU_API_GRAPH_READ_*`.

## `#69` shared-key identity-lookup / zero-audit carve-out

All four local muxes mount `ScopedTokenResolver: nil` and
`GovernanceAudit: nil`. Shared-key callers enter local compute behind each
route's existing wave gate; foreign bearer tokens and browser session
cookies relay explicitly to core (`via="relay"`). Three edge cases are
excluded from byte parity with core under this carve-out:

1. Identity store unavailable (`503` + `DecisionUnavailable` audit row on
   core vs locally served here).
2. Other identity-store resolution error (`401` + denial audit row on core
   vs locally served here).
3. Shared key also issued as a scoped token (scoped principal on core vs
   shared principal locally).

## Pre-live environment parity checks

Before turning any `ESHU_API_CLOUD_*_COMPUTE` flag on in a live
environment:

1. Provision `eshu_api_cloud_read` with `internal/cloudread.Grants()` on
   the primary before setting `ESHU_API_CLOUD_READ_DSN`.
2. Verify `ESHU_QUERY_PROFILE` matches `core-api` (unset or `"production"`;
   any other value refuses boot when a cloud flag is on).
3. Verify `ESHU_API_V0_SUNSET_DATE` matches `core-api`.
4. Confirm owner acceptance of the `#69` shared-key carve-out: shared-key
   hash absent from the identity token table and value absent from
   `ESHU_SCOPED_TOKENS_FILE`, with alerting active on
   `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total`.
5. For `#204` (`ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE`): verify
   `ESHU_SSM_HOST_MAX_CAPTURE_AGE`, `ESHU_SSM_HOST_MAX_CROSS_TYPE_SKEW`,
   and `ESHU_SSM_HOST_MAX_PLATFORM_OBSERVATION_AGE` match `core-api`
   verbatim (unset on both answers `503 read_model_unavailable`; set on
   both applies identical host freshness bounds).
6. For `#203` and `#204`: confirm QA-only `graphread` consent scope
   (production not granted without a separate production re-census and
   owner sign-off).
