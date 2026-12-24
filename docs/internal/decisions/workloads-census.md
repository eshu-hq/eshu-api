# Workloads context and story read census (epic #69, P0)

P0 census, Cypher + SQL audit, and binding `arbiter-eshu` rulings for
`GET /api/v0/workloads/{workload_id}/context` (`eshu-hq/eshu-api#314`) and
`GET /api/v0/workloads/{workload_id}/story` (`eshu-hq/eshu-api#315`), part of
epic `#69`, taken against `eshu-api` `HEAD` `a95e405`. Both routes reside in
frozen `entityWave` (`api/entity_wave.go:105-106`, `Family: "workloads"`,
`Serve: entityServeGated`) behind `entityReadGate`
(`api/entity_terminate.go:116`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under that `eshu/go` module unless noted
otherwise.

## 1. Classification — Dual-store (Neo4j + PostgreSQL)

| Issue | Route | Capability | Handler (`pin: internal/query/entity/workload_handlers.go`) | Store class | Lane & env flag |
|---|---|---|---|---|---|
| `#314` | `GET /api/v0/workloads/{workload_id}/context` | `platform_impact.context_overview` | `(*entity.Handler).GetWorkloadContext` (`:36-88`) | Neo4j + PG | `WaveLaneWorkloadsContext` / `ESHU_API_WORKLOADS_CONTEXT_COMPUTE` |
| `#315` | `GET /api/v0/workloads/{workload_id}/story` | `platform_impact.context_overview` | `(*entity.Handler).GetWorkloadStory` (`:94-153`) | Neo4j + PG | `WaveLaneWorkloadsStory` / `ESHU_API_WORKLOADS_STORY_COMPUTE` |

Both routes are already mounted by `coreserve.NewCoreServeMux`
(`pin: internal/query/serve_router.go:159`). Each request queries Neo4j for
workload lookup, access, and runtime topology, then enriches via
`service.EnrichServiceQueryContextWithOptions` over PostgreSQL + Neo4j.

## 2. Binding `arbiter-eshu` rulings — Reuse `internal/servicesread` + `graphread`

1. **Reuse `internal/servicesread` (`+0` grants, `+0` `poolbudget`):** Every
   PostgreSQL table, column, and function reached by `#314` and `#315` is a
   strict subset of `servicesread.Grants()` (`+0` tables, `+0` columns, `+0`
   functions, `+0` `poolbudget` terms; `PrimaryDefaultDemand()` stays
   `79 / 124` per replica and `79 / 82` on `2+1` surge).
2. **Boot ordering and telemetry propagation:** Construct `b.servicesReader`
   lazily before `applyWaveComputeLanes` and propagate
   `servicesReaderPerReplicaConns` (`> 0`) and `.tel` across the primary-line
   budget and telemetry helpers.
3. **Strict `graphReady && dbReady` fail-closed `503`:**
   - `lookupWorkloadRows`, `FetchWorkloadRepositoryForAccess`, and
     `FetchWorkloadRuntimeTopology` have **no nil-`Graph` guard** and panic if
     `Graph == nil`.
   - A nil `DB` **silently degrades** `service.EnrichServiceQueryContextWithOptions`
     to `200 OK` without error.
   - Both lanes MUST fail closed with local `503` (no `Retry-After`) unless
     `graphReady && dbReady` (never falling back to core relay).
4. **Wave compute lane registration & graph runner:** Register both lanes in
   `api/wave_compute_lanes.go` and `api/wave_compute_table.go` (default OFF,
   `WaveComputeRequestBudget = 30 * time.Second`, `Retry-After: 1` on local
   budget expiry). Both rows already flow through `entityWaveTerminal` ->
   `waveComputeTerminal` (`api/wave_compute_terminal.go:19-26`), leaving
   `entityWave` and `entityReadGate` untouched. Derive Neo4j access from shared
   `graphread.QueryRunner().WithCoreCallerDeadline()` with `GraphDriven: false`.
5. **Wave 2 obligations:** Update `internal/servicesread/doc.go` and
   `internal/graphread/doc.go`, extend `internal/servicesread/grants_pin_test.go`
   (or add `internal/servicesread/grants_workloads_pin_test.go`), and enroll
   `TestWorkloadsCombinedLive` in `live-impact`.

## 3. Neo4j Cypher census (16 read-only statements)

All 16 reachable Cypher statements (workload lookup by exact `w.id` or
`workload:` bare-name candidate ladder, repository access check, runtime
topology fetch, and `EnrichServiceQueryContextWithOptions` graph reads) are
read-only `MATCH ... RETURN` queries that scan clean under
`internal/graphread/cypher_scan.go` with zero write tokens.

## 4. PostgreSQL census (8 tables, 45 columns, 2 SQL functions)

| Table | Cols | Columns |
|---|---|---|
| `public.content_entities` | 10 | `end_line, entity_id, entity_name, entity_type, language, metadata, relative_path, repo_id, source_cache, start_line` |
| `public.resolved_relationships` | 12 | `confidence, details, evidence_count, generation_id, rationale, relationship_type, resolution_source, resolved_id, source_entity_id, source_repo_id, target_entity_id, target_repo_id` |
| `public.relationship_generations` | 3 | `generation_id, scope, status` |
| `public.ingestion_scopes` | 4 | `payload, scope_id, scope_kind, source_key` |
| `public.fact_records` | 2 | `fact_kind, payload` |
| `public.content_files` | 8 | `artifact_type, commit_sha, content, content_hash, language, line_count, relative_path, repo_id` (explicitly excluding `content_lower`) |
| `public.content_file_references` | 4 | `reference_kind, reference_value, relative_path, repo_id` |
| `public.content_substring_index_state` | 2 | `singleton, state` |

- **PostgreSQL functions (2, `SECURITY INVOKER`, verified by `servicesread.Probe`):**
  `eshu_content_substring_indexes_valid()` and
  `eshu_require_content_substring_indexes_ready()` (migration `057`).

## 5. Wire contract and error shapes

- **`#314` (`GET /api/v0/workloads/{workload_id}/context`):** Path param
  `workload_id` plus optional query param `evidence_detail` (`"full"` |
  `"handles"`; invalid value -> `400 Bad Request` via `WriteErrorEnvelope`).
- **`#315` (`GET /api/v0/workloads/{workload_id}/story`):** Path param
  `workload_id` only (no query params; echoes resolved node `id` as
  `workload_id` when a `workload:` handle was supplied).
- **Shared errors:** Missing `workload_id` -> `400` `WriteError`; not found or
  `access.Empty()` -> `404` `WriteError`; `> 50` same-name workload handles ->
  `500` (no `WriteWorkloadSelectorOverflow`); `ErrContentSubstringIndexesNotReady`
  -> `503` `WriteError`; graph unavailable/deadline -> `503` (`Retry-After: 2`)
  / `504` via `WriteGraphReadError`. Trailing slashes return `404`.

## 6. Auth matrix and rollback

- **Auth (`entityReadGate`):** Shared-key Bearer -> local compute (flag ON) or
  core forward (flag OFF); foreign Bearer or session cookie -> explicit relay
  (`viaRelay`); keyless, junk cookie, or empty `apiKey` -> local `401`.
- **Rollback:** Unset `ESHU_API_WORKLOADS_CONTEXT_COMPUTE` and/or
  `ESHU_API_WORKLOADS_STORY_COMPUTE`; each route returns independently to
  `serveEntityTerminated` with zero DB or schema impact.
