# Services family read census (epic #69, Wave 1 + #280)

Census and architecture record for the five `services` routes
(`eshu-hq/eshu-api#277`, `#278`, `#279`, `#280`, `#281`; epic `#69`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.3`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261206054943-17d640193f8d`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise.

## Wave split and route classification

All five routes are dual-store (Neo4j/NornicDB + PostgreSQL) pure reads:
zero writes, zero transactions, zero audit appends, and zero work-item
claims. Four of the five are mounted by `coreserve.NewCoreServeMux`
(`ESHU_API_SERVICES_COMPUTE`, `entityWave` Wave 1); `#280`
(`GET /api/v0/services/{service_name}/intelligence-report`) belongs to
`leafbWave` (`api/leafb_wave.go` / `api/leafb_terminate.go`, formerly
forwarded via `serveLeafBTerminated`) and mounts independently behind its
dedicated dark flag `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` via
`coreserve.MountServiceIntelligenceReport` (`go/coreserve v0.9.3`) and
`leafbWaveTerminal` (`api/wave_compute_terminal.go`).

| Issue | Route | Family / Lane | Handler (`pin:`) | Store class | Status at `v0.9.3` |
|---|---|---|---|---|---|
| #277 | `GET /api/v0/services/{service_name}/api-surface/endpoints` | `entityWave` (`ESHU_API_SERVICES_COMPUTE`) | `ServiceHandler.listAPISurfaceEndpoints` (`query/service_api_surface.go`) | Neo4j + PG (`services_read`) | Dark local compute |
| #278 | `GET /api/v0/services/{service_name}/context` | `entityWave` (`ESHU_API_SERVICES_COMPUTE`) | `ServiceHandler.getServiceContext` (`query/service_context.go`) | Neo4j + PG (`services_read`) | Dark local compute |
| #279 | `GET /api/v0/services/{service_name}/downstream-consumers` | `entityWave` (`ESHU_API_SERVICES_COMPUTE`) | `ServiceHandler.getDownstreamConsumers` (`query/service_downstream_consumers.go`) | Neo4j + PG (`services_read`) | Dark local compute |
| #281 | `GET /api/v0/services/{service_name}/story` | `entityWave` (`ESHU_API_SERVICES_COMPUTE`) | `ServiceHandler.getServiceStory` (`query/service_story.go`) | Neo4j + PG (`services_read`) | Dark local compute |
| #280 | `GET /api/v0/services/{service_name}/intelligence-report` | `leafbWave` (`ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`) | `serviceintelhttp.ReportHandler` (`internal/serviceintelhttp/handler.go`) | Neo4j + PG (`services_read` + `supply_chain_read`) | Dark local compute via `coreserve.MountServiceIntelligenceReport` |

### `#280` `v0.9.3` seam (`MountServiceIntelligenceReport`)

> **#775 Errata:** Earlier draft notes misattributed `#280` to
> `entityWaveTerminal`/`serveEntityTerminated` and `coreserve v0.9.1`.
> `#280` actually sits in `leafbWave` (`api/leafb_wave.go`, baseline
> `serveLeafBTerminated`), delegates via `leafbWaveTerminal` in
> `api/wave_compute_terminal.go` behind its own dark flag
> `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` (leaving both
> `api/leafb_wave.go` and `api/leafb_terminate.go` byte-identical and
> leaving `ESHU_API_SERVICES_COMPUTE` untouched), and uses
> `coreserve.MountServiceIntelligenceReport` in `go/coreserve v0.9.3`.

1. **Zero silent fallback (3-store strict readiness):**
   `MountServiceIntelligenceReport` in `coreserve` defaults a nil
   `SupplyChainDB` to `DB` (`services_read`), which would silently break
   supply-chain queries against the least-privilege `services_read` role.
   `eshu-api` refuses to build/mount the mux unless **all three**
   readiness gates hold (`servicesDBReady && supplyChainDBReady && graphReady`,
   plus non-nil `s.core`, non-nil `library`, non-empty `apiKey`, and
   `ESHU_QUERY_PROFILE` unset or `"production"`), answering permanent
   local `503 backend_unavailable` (no `Retry-After`, zero core contact)
   otherwise.
2. **`servicesread` widened 135 -> 136 (+1 column):** `fact_records.stable_fact_key`
   added (`15 -> 16` cols on `public.fact_records`; `135 -> 136` total
   cols) for `ServiceIncidentEvidenceLoader`
   (`pin: internal/storage/postgres/service_incident_evidence_loader.go`),
   leaving Wave 1 (`#277/#278/#279/#281`) additive/rollback-safe (`>= 135`).
3. **Wave 5 boot (`cmd/eshu-api/service_intelligence_boot.go`):**
   - Wired from `applyWave5Lanes` (`cmd/eshu-api/wave5_boot.go`).
   - Reuses `b.servicesReader` (`services_read`) and `b.supplyChainReader`
     (`supply_chain_read`) with zero extra `poolbudget` terms; enforces
     the full `postServicesPrimaryLineTerms` budget check (summing every
     active primary-line term through Wave 5) after opening both pools so
     `services_read + supply_read > 124` refuses boot even when
     `ESHU_API_SUPPLY_CHAIN_COMPUTE` is OFF.
   - Mirrors `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` explicitly into
     `coreserve.ServiceIntelligenceReportDeps.ReadImpactFromWinners`.
   - Keeps flag-OFF reading only `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`
     and opening zero pools or graph handles.

## Binding pool topology and router ruling

- **Dedicated least-privilege reader package `internal/servicesread`:**
  - Role: `eshu_api_services_read` (`USAGE` on `public`, column-level
    `SELECT` on the exact 156 columns across 14 relations below (136 / 13
    before the v0.9.14 re-census at the end of this file), plus
    `EXECUTE` on `eshu_content_substring_indexes_valid()` and
    `eshu_require_content_substring_indexes_ready()`). (`#280` also requires
    `eshu_api_supply_chain_read` holding `internal/supplyread.Grants()`.)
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
    over `coreserve v0.9.3`, `eshu/go v0.0.0-20261206054943-17d640193f8d`,
    and SHA-256 of all 48 censused upstream source/migration files (including
    `coreserve/service_intelligence.go`, `internal/serviceintelhttp/*`, and
    `internal/storage/postgres/service_*.go`).
- **Zero edits to frozen wave files:**
  `entityWave` (`api/entity_wave.go`) and `leafbWave` (`api/leafb_wave.go`,
  `api/leafb_terminate.go`) stay byte-identical (`TestEntityWaveFrozen`,
  `TestLeafBWaveFrozen`, `TestServiceReport_LeafBLaneFileHygiene`).
  `entityWaveTerminal` handles `#277/#278/#279/#281` behind
  `ESHU_API_SERVICES_COMPUTE`, while `leafbWaveTerminal` handles `#280`
  behind `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`. Both local seams
  live outside the terminate handlers (`api/zerocore_census_test.go`).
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

- Service / workload resolution (`ServiceHandler` workload lookup by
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

## PostgreSQL census (autocommit SELECTs, 14 relations / 156 columns)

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
3. **`DocumentationFindings` and `#280` `ServiceIncidentEvidenceLoader` read
   `fact_records.source_uri`, `source_record_id`, and `stable_fact_key`:**
   `documentationTargetFacts` (`pin: query/documentation_target_read_model.go:245-255`)
   projects `source_uri` and `source_record_id`; `ServiceIncidentEvidenceLoader`
   (`pin: storage/postgres/service_incident_evidence_loader.go`) projects
   `stable_fact_key` (16 columns total; `fact_records.schema_version` is never
   read and stays omitted).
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

`USAGE` on schema `public`, plus column-level `SELECT` on 156 columns
across 14 relations (13 tables + 1 `SECURITY INVOKER` view; the
`kubernetes_live_objects_current` row is the v0.9.14 re-census below):

| Relation | Kind | Cols | Columns |
|---|---|---|---|
| `public.container_image_identity_current_supports` | view (`security_invoker=true`) | 33 | `activation_epoch, base_image_for_repository_ids, build_provenance_repository_ids, canonical_id, canonical_writes, cause, collector_kind, digest, evidence_fact_ids, fencing_token, generation_id, identity_id, identity_strength, image_ref, ingested_at, missing_evidence, observed_at, outcome, published_claim_epoch, reason, repository_id, scope_id, service_ids, set_id, source_confidence, source_fact_key, source_layers, source_repository_ids, source_revision, source_revision_provenance, source_system, support_id, workload_ids` |
| `public.container_image_identity_scope_state` | table | 13 | `activation_epoch, active_generation_id, active_set_id, cause, collector_kind, fencing_token, ingested_at, observed_at, published_claim_epoch, scope_id, source_confidence, source_fact_key, source_system` |
| `public.container_image_identity_supports` | table | 19 | `base_image_for_repository_ids, build_provenance_repository_ids, canonical_writes, digest, evidence_fact_ids, identity_strength, image_ref, missing_evidence, outcome, reason, repository_id, service_ids, set_id, source_layers, source_repository_ids, source_revision, source_revision_provenance, support_id, workload_ids` |
| `public.content_entities` | table | 10 | `end_line, entity_id, entity_name, entity_type, language, metadata, relative_path, repo_id, source_cache, start_line` |
| `public.content_file_references` | table | 4 | `reference_kind, reference_value, relative_path, repo_id` |
| `public.content_files` | table | 8 | `artifact_type, commit_sha, content, content_hash, language, line_count, relative_path, repo_id` |
| `public.content_substring_index_state` | table | 2 | `singleton, state` |
| `public.fact_records` | table | 16 | `collector_kind, fact_id, fact_kind, fencing_token, generation_id, ingested_at, is_tombstone, observed_at, payload, scope_id, source_confidence, source_fact_key, source_record_id, source_system, source_uri, stable_fact_key` |
| `public.kubernetes_live_objects_current` | table | 20 | `api_version, argocd_app, cluster_id, desired_replicas, hostnames, image_refs, kind, labels, lb_hostnames, name, namespace, node_name, object_id, observed_at, owning_repo_id, pod_phase, ready_replicas, scope_id, service_account, workload_id` |
| `public.ingestion_scopes` | table | 8 | `active_generation_id, collector_kind, observed_at, payload, scope_id, scope_kind, source_key, status` |
| `public.relationship_generations` | table | 3 | `generation_id, scope, status` |
| `public.resolved_relationships` | table | 12 | `confidence, details, evidence_count, generation_id, rationale, relationship_type, resolution_source, resolved_id, source_entity_id, source_repo_id, target_entity_id, target_repo_id` |
| `public.scope_generations` | table | 3 | `generation_id, scope_id, status` |
| `public.workflow_work_items` | table | 5 | `collector_kind, last_failure_class, scope_id, status, updated_at` |

Exact column names are authoritatively listed and tested in
`internal/servicesread/grants.go`, `internal/servicesread/grants_test.go`,
and `internal/servicesread/probe.go`.

## Auth matrix and `#69` shared-key carve-out

Auth gates: untouched `entityReadGate` (`api/entity_terminate.go`) for `#277/#278/#279/#281` and untouched `leafbWaveGate` (`api/leafb_terminate.go`) for `#280`.

| Credential class | Flag OFF | Flag ON |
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

Rollback: unset `ESHU_API_SERVICES_COMPUTE` (routes `#277/#278/#279/#281`
return to `serveEntityTerminated`) and `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`
(`#280` returns to `serveLeafBTerminated`). Neither the PG pool nor Neo4j
opens for either disabled lane at boot.

Live-enablement blockers (dark merge is unblocked):

1. **Grant first, deploy second:** provision `eshu_api_services_read` on
   the primary with `internal/servicesread.Grants()` (`156` columns,
   including `fact_records.stable_fact_key` for `#280`) and function
   `EXECUTE` privileges before setting `ESHU_API_SERVICES_READ_DSN`. For
   `#280` (`ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`), also provision
   `eshu_api_supply_chain_read` with `internal/supplyread.Grants()`
   (`USAGE` on `public` and `eshu_security`), set
   `ESHU_API_SUPPLY_CHAIN_READ_DSN`, and mirror core's
   `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` setting before enabling the flag.
2. **Pool budget:** ops-qa cleared (`PrimaryPerReplicaShare() = 124`;
   ops-prod remains uncensused).
3. **Graph read consent:** recorded owner sign-off extending the shared
   `ESHU_API_GRAPH_READ_*` credential to `#277, #278, #279, #281` and
   `#280` (`internal/graphread/doc.go`); ops-prod requires its own
   Community user first.
4. **`#69` carve-out pre-live checks:** owner acceptance, shared key hash
   absent from identity token table and `ESHU_SCOPED_TOKENS_FILE`,
   alerting confirmed on `DecisionUnavailable` /
   `eshu_dp_auth_identity_store_unavailable_total`, and matching
   `ESHU_QUERY_PROFILE` (unset/`production`) and `ESHU_API_V0_SUNSET_DATE`.
5. **Flag-ON live proof:** zero core-origin calls plus `eshu-api`
   PostgreSQL `"services read"` spans, Neo4j graph store spans, and (for
   `#280`) `supply_chain_read` `eshu_api_db_pool_*` gauges /
   `eshu_dp_supply_chain_impact_read_duration_seconds` observations.

## Re-census at coreserve v0.9.14 (parent 5bbb7e7a89bd)

`GET /api/v0/services/{service_name}/story` (`get_service_story`) attaches
core's `live_kubernetes` section at `go/coreserve v0.9.14` (`#12427`,
mirrored by `eshu-hq/eshu#12426`). It reads it with `LiveEnricher.ForRepository`
over the workload's `repo_id`. `internal/servicesread.Grants` gains the
20-column `kubernetes_live_objects_current` row, so the census is now
14 relations / 156 columns (was 13 / 136).

```sql
GRANT SELECT (api_version, argocd_app, cluster_id, desired_replicas, hostnames,
  image_refs, kind, labels, lb_hostnames, name, namespace, node_name, object_id,
  observed_at, owning_repo_id, pod_phase, ready_replicas, scope_id,
  service_account, workload_id)
  ON TABLE public.kubernetes_live_objects_current TO eshu_api_services_read;
```

`TestServicesCombinedLive` and `TestImpactCombinedLive/v0914_live_kubernetes_enrichment`
are green at the pin; the latter asserts `attached` on the story. Grant
before deploy: without the row the services boot probe files the role
incompatible and the lane serves the local 503.

## Re-census at parent 0b4b268b930b (supply-chain posture)

Taken against parent `v0.0.0-20261213134043-0b4b268b930b` (`go/coreserve`
v0.9.20, eshu-hq/eshu#12259). `serve_router.go` wires
`supplyreadmodel.NewPostureEnricher(reader)` into `entity.Handler`, and
`entity/service_story_seam.go` calls `PostureEnricher.ForService` from
`BuildServiceStoryEnvelope`, so `GET /api/v0/services/{service_name}/story`
and the #280 intelligence report now run the posture statements in
`supply/readmodel/posture_sql.go` on this pool. A failed posture read only
logs `supply_chain_posture_read_failed` and omits the section, so a role
without these grants would degrade silently; the probe now requires them.

`grants_supplychain_posture.go` adds 7 tables / 38 columns:

| Table | Cols | Columns |
|---|---|---|
| `public.sbom_components_current` | 10 | `component_key, document_id, ecosystem, licenses, package_name, purl, repository_ids, scope_id, version, workload_ids` |
| `public.security_scanning_alerts_current` | 8 | `alert_kind, repository_id, rule_id, scope_id, secret_type, severity, state, validity` |
| `public.supply_chain_impact_finding_supports` | 12 | `canonical_key, fact_id, generation_id, has_payload_finding_id, impact_status, owner_scope_id, payload, priority_score, repository_id, scope_id, severity_bucket, suppression_state` |
| `public.scanner_image_result_fact_classifications` | 3 | `finding_fact_id, lifecycle, source_class` |
| `public.scanner_image_result_fact_associations` | 1 | `finding_fact_id` |
| `public.supply_chain_impact_finding_supports_backfill` | 3 | `completed_at, contract_version, marker_name` |
| `public.supply_chain_impact_finding_supports_dirty` | 1 | `scope_id` |

`buildDependabotPostureQuery` reads `fact_records`, `ingestion_scopes`, and
`scope_generations` columns that are already granted (+0).

`loadCVEImpactSummary` calls `storagepostgres.SupplyChainImpactSupportsReady`
(`internal/storage/postgres/supply_chain_impact_supports_backfill.go`,
`supplyChainImpactSupportsReadySQL`) before the CVE impact read and refuses
the read while it is false, so the role also needs the readiness predicate's
two tables: `supply_chain_impact_finding_supports_backfill` (`marker_name`,
`completed_at`, `contract_version`) and `supply_chain_impact_finding_supports_dirty`
(`scope_id`; the `NOT EXISTS (SELECT 1 ...)` names no column, but under column
grants it still needs `SELECT` on one, the same row `supplyread` carries). The
census is now **24 relations / 258 columns** (was 17 / 220).
