# Services family read census (epic #69, Wave 1)

Census and architecture record for the five `services` routes
(`eshu-hq/eshu-api#277`, `#278`, `#279`, `#281` in `entityWave`, plus
`#280` in `leafbWave`; epic `#69`),
taken against `eshu-api` `origin/main` `5189d608`.

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise.

## Wave split and route classification

All five routes are dual-store (Neo4j/NornicDB + PostgreSQL) pure reads:
zero writes, zero transactions, zero audit appends, and zero work-item
claims. Four of the five are already mounted by `coreserve.NewCoreServeMux`
at `v0.9.0` and form **Wave 1**; `#280` (`intelligence-report`) is NOT
mounted in `coreserve v0.9.0` and remains on core relay until
`go/coreserve v0.9.1` exposes `MountServiceIntelligenceReport`.

| Issue | Route | Wave | Handler (`pin:`) | Store class | Status at `v0.9.0` |
|---|---|---|---|---|---|
| #277 | `GET /api/v0/services/{service_name}/api-surface/endpoints` | Wave 1 | `(*Handler).GetServiceAPISurfaceEndpoints` (`query/entity/service_api_surface_endpoints.go`) | Neo4j + PG | Dark local compute (`ESHU_API_SERVICES_COMPUTE`) |
| #278 | `GET /api/v0/services/{service_name}/context` | Wave 1 | `(*Handler).GetServiceContext` (`query/entity/service_context_handler.go`) | Neo4j + PG | Dark local compute (`ESHU_API_SERVICES_COMPUTE`) |
| #279 | `GET /api/v0/services/{service_name}/downstream-consumers` | Wave 1 | `(*Handler).GetServiceDownstreamConsumers` (`query/entity/service_downstream_consumers.go`) | Neo4j + PG | Dark local compute (`ESHU_API_SERVICES_COMPUTE`) |
| #281 | `GET /api/v0/services/{service_name}/story` | Wave 1 | `(*Handler).GetServiceStory` (`query/entity/service_story_handler.go`) | Neo4j + PG | Dark local compute (`ESHU_API_SERVICES_COMPUTE`) |
| #280 | `GET /api/v0/services/{service_name}/intelligence-report` | Wave 2 (`v0.9.1`) | `(*ReportHandler).getServiceIntelligenceReport` (`serviceintelhttp/handler.go`, not mounted in `coreserve v0.9.0`) | Neo4j + PG | Core relay (`leafbWave` / `serveLeafBTerminated`) until `v0.9.1` |

### `#280` `v0.9.1` seam (`MountServiceIntelligenceReport`)

`GET /api/v0/services/{service_name}/intelligence-report` is a Leaf B
route (`api/leafb_wave.go:80`, `leafbServeGated`) and stays on
`leafbWaveTerminal` -> `serveLeafBTerminated` because
`coreserve.NewCoreServeMux` at `v0.9.0` does not mount it. When
`go/coreserve v0.9.1` lands with `MountServiceIntelligenceReport`
(taking split `DB` for entity + incidents and `SupplyChainDB` for
supply-chain aggregates), Wave 2 will:

1. Reuse `internal/servicesread` (`DB`) and `internal/supplyread`
   (`SupplyChainDB`) plus the shared `graphread.QueryRunner` (+0 new
   `poolbudget` terms, gating `#280` on all three stores ready so a nil
   `SupplyChainDB` never falls back onto `servicesread`).
2. Mount `coreserve.MountServiceIntelligenceReport` onto a dedicated
   mux (attaching `coreserve.ContextWithSharedAuthContext` after outer
   shared-key auth because single-route `Mount*` seams add no auth
   middleware).
3. Hook `/api/v0/services/{service_name}/intelligence-report` in
   `leafbWaveTerminal` (`api/wave_compute_terminal.go`, keeping
   `leafbWave` frozen) and extend differential parity and combined live
   proofs.

## Binding pool topology and router ruling

- **Dedicated least-privilege reader package `internal/servicesread`:**
  - Role: `eshu_api_services_read` (`USAGE` on `public`, column-level
    `SELECT` on the exact 135 columns across 13 relations below, plus
    `EXECUTE` on `eshu_content_substring_indexes_valid()` and
    `eshu_require_content_substring_indexes_ready()`).
  - Env vars: `ESHU_API_SERVICES_READ_DSN`,
    `ESHU_API_SERVICES_READ_MAX_CONNS` (`DefaultMaxConns = 2`,
    `MinMaxConns = 2`, `PoolName = "services_read"`,
    `ReadSpanName = "services read"`).
  - `poolbudget`: joins `internal/poolbudget/primary.go` as the
    **23rd and final primary-line consumer** (`ServicesReadConns = 2`,
    bringing `PrimaryDefaultDemand()` from `71` after `#399`
    `compareread` to `73 <= 124`, leaving `51` connections per replica
    to spare on ops-qa; `898` of `1000` on 1+1 replicas; `73` of `82` /
    `971` of `1000` on 2+1 replicas).
  - Primary-pinned via `adminwrite.OpenPinnedWith` +
    `codeflowread.WrapConnectorWithName(..., ReadSpanName)`.
  - Digest-pinned source test (`internal/servicesread/grants_pin_test.go`)
    over `coreserve v0.9.0`, `eshu/go v0.0.0-20261205165236-2a7f38a1b7d7`,
    and SHA-256 of all 40 censused upstream source/migration files.
- **Zero edits to frozen `entityWave`:**
  `entityWave` (`api/entity_wave.go`) stays byte-identical
  (`TestEntityWaveFrozen`). `registerEntityWave` delegates to
  `entityWaveTerminal(entry)` (`api/wave_compute_terminal.go`), which
  switches ONLY on the four `#277/#278/#279/#281` paths and leaves the
  other five `entityWave` entries untouched on `serveEntityTerminated`.
  `serveServicesLocal` lives in `api/services_compute.go`, textually
  separate from `serveEntityTerminated` (`api/zerocore_census_test.go`).
- **Mandatory dual-store readiness (`graphReady && dbReady`):**
  The local compute seam fails closed with local `503` (no `Retry-After`,
  zero core contact) unless `s.core != nil && library != nil && graphReady
  && dbReady`.
- **Neo4j wiring (`coreserve.NewCoreServeMux`):**
  `GraphBackend: coreserve.GraphBackendNeo4j`,
  `Graph: opened.QueryRunner().WithCoreCallerDeadline()`,
  `Profile: coreserve.QueryProfile("production")`,
  `Governance: coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != "")`,
  `ScopedTokenResolver: nil`, `GovernanceAudit: nil`, and filtered
  `Getenv` (`servicesGateGetenv`, an empty allowlist returning `""` for
  every key; `ESHU_API_V0_SUNSET_DATE` is handled externally by
  `Server.Handler`).

## Neo4j Cypher census (read-only)

All Cypher statements reachable from `#277`, `#278`, `#279`, and `#281`
are pure `MATCH ... RETURN` reads running through the shared
`graphread.QueryRunner.WithCoreCallerDeadline()` behind `graphread`'s
runtime write-token scanner:

- Service / workload resolution (`entity.Handler` workload lookup by
  name/id and `DEFINES` repository edges).
- API surface endpoints (`#277`): `QueryRepoAPISurfacePaged`
  (`EXPOSES_ENDPOINT` -> `(:Endpoint)`).
- Service context (`#278`): workload instances (`INSTANCE_OF`),
  cloud resources (`USES`), upstream/downstream service dependencies,
  and repository metadata.
- Downstream consumers (`#279`): inbound callers/consumers across
  repositories, workloads, and endpoints.
- Service story (`#281`): workload summary, deployment instances,
  container/image links, runtime dependencies, and repository context.

## PostgreSQL census (autocommit SELECTs, 13 relations / 135 columns)

Every PostgreSQL read reachable across `#277`, `#278`, `#279`, and `#281`
is an autocommit `SELECT` (zero writes, zero transactions).

Key census findings verified directly in pinned upstream source:

1. **`content_files` omits `content_lower`:** `SearchFileContentAnyRepo` /
   `ExactCase` (`pin: query/content_reader_names.go:174-183`) filters with
   `content ILIKE/LIKE`, not `content_lower` (`content_lower` is used only
   by `SearchFiles`/`SearchFilesUnscoped`). Only 8 columns are required.
2. **`ExplainContainerImageCandidate` reads `workflow_work_items`:**
   `PostgresContainerImageIdentityStore.ExplainContainerImageCandidate`
   (`pin: storage/postgres/container_image_candidate_explanation.go:69-121`)
   is invoked by `GET /api/v0/services/{service_name}/story` (`#281`) when
   a deployment image reference has no resolved container image identity.
   It reads 5 columns of `workflow_work_items` plus `collector_kind`,
   `observed_at`, and `status` on `ingestion_scopes`.
3. **`DocumentationFindings` reads `fact_records.source_uri` and
   `source_record_id`:** `documentationTargetFacts`
   (`pin: query/documentation_target_read_model.go:245-255`) projects both
   columns. `fact_records.schema_version` is never read and is omitted.
4. **`SECURITY INVOKER` view `container_image_identity_current_supports`:**
   Defined `WITH (security_invoker = true)` (`pin: 092a_container_image_identity_support_current_view.sql`),
   so `eshu_api_services_read` must hold `SELECT` on all 33 projected view
   columns AND on the underlying columns of
   `container_image_identity_supports` (19 cols),
   `container_image_identity_scope_state` (13 cols), `fact_records`,
   `ingestion_scopes`, and `scope_generations`.
5. **Substring index readiness functions:** `SearchFileContentAnyRepo` /
   content substring paths check `eshu_content_substring_indexes_valid()`
   and `eshu_require_content_substring_indexes_ready()` (mirrors
   `internal/impactread/grants.go`). `Probe` verifies `EXECUTE` on both.

### Grant manifest (`internal/servicesread.Grants()`)

`USAGE` on schema `public`, plus column-level `SELECT` on 135 columns
across 13 relations (12 tables + 1 `SECURITY INVOKER` view):

| Relation | Kind | Cols | Columns |
|---|---|---|---|
| `public.container_image_identity_current_supports` | view (`security_invoker=true`) | 33 | `activation_epoch, base_image_for_repository_ids, build_provenance_repository_ids, canonical_id, canonical_writes, cause, collector_kind, digest, evidence_fact_ids, fencing_token, generation_id, identity_id, identity_strength, image_ref, ingested_at, missing_evidence, observed_at, outcome, published_claim_epoch, reason, repository_id, scope_id, service_ids, set_id, source_confidence, source_fact_key, source_layers, source_repository_ids, source_revision, source_revision_provenance, source_system, support_id, workload_ids` |
| `public.container_image_identity_scope_state` | table | 13 | `activation_epoch, active_generation_id, active_set_id, cause, collector_kind, fencing_token, ingested_at, observed_at, published_claim_epoch, scope_id, source_confidence, source_fact_key, source_system` |
| `public.container_image_identity_supports` | table | 19 | `base_image_for_repository_ids, build_provenance_repository_ids, canonical_writes, digest, evidence_fact_ids, identity_strength, image_ref, missing_evidence, outcome, reason, repository_id, service_ids, set_id, source_layers, source_repository_ids, source_revision, source_revision_provenance, support_id, workload_ids` |
| `public.content_entities` | table | 10 | `end_line, entity_id, entity_name, entity_type, language, metadata, relative_path, repo_id, source_cache, start_line` |
| `public.content_file_references` | table | 4 | `reference_kind, reference_value, relative_path, repo_id` |
| `public.content_files` | table | 8 | `artifact_type, commit_sha, content, content_hash, language, line_count, relative_path, repo_id` |
| `public.content_substring_index_state` | table | 2 | `singleton, state` |
| `public.fact_records` | table | 15 | `collector_kind, fact_id, fact_kind, fencing_token, generation_id, ingested_at, is_tombstone, observed_at, payload, scope_id, source_confidence, source_fact_key, source_record_id, source_system, source_uri` |
| `public.ingestion_scopes` | table | 8 | `active_generation_id, collector_kind, observed_at, payload, scope_id, scope_kind, source_key, status` |
| `public.relationship_generations` | table | 3 | `generation_id, scope, status` |
| `public.resolved_relationships` | table | 12 | `confidence, details, evidence_count, generation_id, rationale, relationship_type, resolution_source, resolved_id, source_entity_id, source_repo_id, target_entity_id, target_repo_id` |
| `public.scope_generations` | table | 3 | `generation_id, scope_id, status` |
| `public.workflow_work_items` | table | 5 | `collector_kind, last_failure_class, scope_id, status, updated_at` |

Exact column names are authoritatively listed and tested in
`internal/servicesread/grants.go`, `internal/servicesread/grants_test.go`,
and `internal/servicesread/probe.go`.

## Auth matrix and `#69` shared-key carve-out

Auth gate: untouched `entityReadGate` (`api/entity_terminate.go`).

| Credential class | `ESHU_API_SERVICES_COMPUTE` OFF | `ESHU_API_SERVICES_COMPUTE` ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `apiKey` | dest `401`, zero core contact | dest `401`, zero core contact |

**`#69` shared-key identity-lookup and zero-audit carve-out:** the local
services mux mounts with `ScopedTokenResolver: nil` and
`GovernanceAudit: nil`. It performs no PostgreSQL identity-token lookup
and appends no governance-audit row, excluding three cases from byte
parity with core:

1. Identity store unavailable (`503` + `DecisionUnavailable` audit row on
   core vs local served).
2. Other identity-store resolution error (`401` + denial row on core vs
   local served).
3. Shared key also issued as a scoped token (scoped principal on core vs
   shared principal locally).

## Rollback and live-enablement blockers

Rollback: unset `ESHU_API_SERVICES_COMPUTE`. All four routes return to
`serveEntityTerminated` and neither the PG pool nor Neo4j opens for this
lane at boot.

Live-enablement blockers (dark merge is unblocked):

1. **Grant first, deploy second:** provision `eshu_api_services_read` on
   the primary with `internal/servicesread.Grants()` and function
   `EXECUTE` privileges before setting `ESHU_API_SERVICES_READ_DSN`.
2. **Pool budget:** ops-qa cleared (`73` of `124`, `51` spare; `898/1000`
   at 1+1; `73 <= 82` / `971/1000` at 2+1). ops-prod remains uncensused.
3. **Graph read consent:** recorded owner sign-off extending the shared
   `ESHU_API_GRAPH_READ_*` credential to the four Wave 1 services routes
   (`internal/graphread/doc.go`); ops-prod requires its own Community
   user first.
4. **`#69` carve-out pre-live checks:** owner acceptance, shared key hash
   absent from identity token table and `ESHU_SCOPED_TOKENS_FILE`,
   alerting confirmed on `DecisionUnavailable` /
   `eshu_dp_auth_identity_store_unavailable_total`, and matching
   `ESHU_QUERY_PROFILE` (unset/`production`) and `ESHU_API_V0_SUNSET_DATE`.
5. **Flag-ON live proof:** zero core-origin calls plus both `eshu-api`
   PostgreSQL (`"services read"`) and graph store spans.
