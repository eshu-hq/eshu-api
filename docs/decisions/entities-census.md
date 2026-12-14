# Entities family read census (`eshu-hq/eshu-api#220`, `#408`, epic `#69`)

P0 record and binding `arbiter-eshu` rulings for
`GET /api/v0/entities/{entity_id}/context` (`#220`) and
`POST /api/v0/entities/resolve` (`#408`), taken against `eshu-api`
`HEAD` `bb1affed`. Both routes reside in frozen `entityWave`
(`api/entity_wave.go:110-111`) behind `entityReadGate`
(`api/entity_terminate.go:124-149`) and `entityWaveTerminal`
(`api/wave_compute_terminal.go:19-28`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.3`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261206054943-17d640193f8d`.
Upstream paths below (`pin:`) are under that `eshu/go` module unless
noted otherwise.

## 1. Upstream handler & pure read-only proof

`coreserve.NewCoreServeMux` (`pin: internal/query/serve_router.go:159-170`)
wires `Entities: &EntityHandler{GraphBackend: deps.GraphBackend, Neo4j: graphReader, Content: contentReader, CICDRunCorrelations: ..., ContainerImageIdentities: ..., SBOMAttachments: ..., Profile: profile, Logger: logger, Instruments: instruments, ContentRelationships: fallback.Builder{}}`.
`internal/query/entity/handler.go:61-71` mounts `POST /api/v0/entities/resolve`
(`#408`) and `GET /api/v0/entities/{entity_id}/context` (`#220`).

- Zero SQL writes, zero explicit transactions, zero audit appends, zero env reads.
- Zero calls to `CICDRunCorrelations`, `ContainerImageIdentities`, or
  `SBOMAttachments` from `#220` or `#408` (those stores serve workload/service
  story and investigation routes only).
- `fallback.Builder{}` (`pin: internal/query/entity/content/fallback/builder.go:1-50`)
  implements `querycontract.ContentRelationshipBuilder` and calls ONLY the four
  `querycontract.ContentRelationshipReader` methods (`SearchEntitiesByName`,
  `SearchEntitiesReferencingComponent`, `ListRepoFiles`, and
  `ListRepoEntitiesByType`; never `GetFileContent` or `SearchFileContent*`).

## 2. Binding `arbiter-eshu` rulings

1. **Dedicated `internal/entityread` APPROVED (reusing `servicesread` REJECTED):**
   - `servicesread` grants 136 columns across 13 relations (12 tables + 1
     `SECURITY INVOKER` view) including raw source blobs
     (`content_files.content`) and `fact_records.stable_fact_key` (for `#280`); `#220` + `#408` need only **4 tables /
     22 columns + 2 readiness functions** (114 fewer columns, omitting
     `content_files.content` and 9 whole relations).
   - Role: `eshu_api_entity_read`, `DSNEnv = "ESHU_API_ENTITY_READ_DSN"`,
     `MaxConnsEnv = "ESHU_API_ENTITY_READ_MAX_CONNS"`, `DefaultMaxConns = 2`,
     `MinMaxConns = 2`, `PoolName = "entity_read"`,
     `ReadSpanName = "entity read"`, primary-pinned via
     `adminwrite.OpenPinnedWith` + `codeflowread.WrapConnectorWithName`.
   - `poolbudget`: authorized as part of the 23 -> 27 expansion (`+2` via
     `EntityReadConns = 2`; combined `PrimaryDefaultDemand() = 81 <= 124` on
     1+1 ops-qa and `<= 82` on 2+1).
   - Note on `ops-qa` state (`iac-eks-eshu` `origin/main`): `eshu_api_services_read`
     is not provisioned on `ops-qa` yet either; `eshu_api_entity_read` will be
     provisioned independently in Wave 3.
2. **`internal/graphread/cypher_scan.go` `CALL () {` extension APPROVED:**
   - `#220` (`pin: internal/query/entity/context_anchor_neo4j.go:154`) emits
     Cypher 5 empty-variable-scope subquery `CALL () { ... UNION ... }`
     (verified compatible with `ops-qa` `neo4j:2026.08.1-community`).
   - `callIsSubquery` (`internal/graphread/cypher_scan.go:185-202`) now accepts
     Cypher 5 empty-variable-scope `CALL () {` (and `CALL(){` / whitespace
     variants) **in addition to** the existing plain subquery form `CALL {`
     (`CALL` followed by `[ \t\n\r]*` and `'{'`), paired with
     `stripCypherLiterals` (`internal/graphread/cypher_scan.go:63-96`)
     scrubbing quoted strings and backticked identifiers to `" _ "` so
     ``CALL (`x`) {`` never collapses into `CALL () {`, while continuing to
     reject `CALL <proc>`, `CALL (x) {`, `CALL (*) {`, `CALL ()` without `'{'`,
     dotted `call.x`, and any write keyword inside `{ ... }`.
   - **Amended at coreserve v0.9.22:** `callIsSubquery` also accepts the
     Cypher 5 variable-scope subquery `CALL (a, b) {`, the importing form
     of the already-allowed `CALL { WITH a, b ... }`. The pinned core
     infra relationships read (`internal/query/infra_scope.go`
     `infraRelationshipCypher`, two `CALL (n) {` subqueries bounded by
     `SKIP $offset LIMIT $edge_limit`) uses it, as do the code chain,
     code relationship resolution, and deployed-infra security
     enrichment reads; without the amendment the scanner refuses the
     relationships read and the lane answers 500. The scope list must be
     plain identifiers separated by commas; `CALL (*) {`, dotted names,
     stripped literals (``CALL (`x`) {``), `CALL (x)` without `'{'`, and
     any write keyword inside the body stay refused
     (`TestCypherWriteFindings_CallAndStartCorrections`).
3. **Mandatory dual-store `503`:** Build the `entities` library mux ONLY when
   `graphReady && dbReady` and fail closed locally with `503` (no `Retry-After`)
   unless `s.core != nil && lane.library != nil && lane.graphReady && lane.dbReady`,
   preventing upstream's silent nil-Neo4j / nil-Content fallback behavior.
4. **Routing & mux deps:** Add `case entityResolvePath, entityContextPath: return s.serveEntitiesRouted`
   to `entityWaveTerminal` (`api/wave_compute_terminal.go:19-28`) behind dark
   flag `ESHU_API_ENTITIES_COMPUTE` (`api/entities_compute.go`), leaving
   `entityWave` frozen and leaving workload context/story and investigations
   untouched on `serveEntityTerminated` (`#280` lives in `leafbWave` /
   `leafbWaveTerminal` behind its separate dark flag
   `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` on `coreserve v0.9.3`). Wire `ScopedTokenResolver: nil`,
   `GovernanceAudit: nil`, `Getenv: func(string) string { return "" }`,
   `GraphBackend: coreserve.GraphBackendNeo4j`, `Profile: "production"` (with
   `ESHU_QUERY_PROFILE` check), `ForEntitiesLane()` / `WithCoreCallerDeadline()`,
   and `30s` request budget.

## 3. PostgreSQL grant manifest (4 tables, 22 columns, 2 JSONB-probed columns, 2 readiness functions)

- Schema: `USAGE` on `public`
- `public.content_entities` (10): `end_line, entity_id, entity_name, entity_type, language, metadata, relative_path, repo_id, source_cache, start_line` (`metadata` probed as `pg_catalog.jsonb`)
- `public.content_files` (7 — explicitly omits `content` and `content_lower`): `artifact_type, commit_sha, content_hash, language, line_count, relative_path, repo_id`
- `public.content_substring_index_state` (2): `singleton, state`
- `public.ingestion_scopes` (3): `payload, scope_id, scope_kind` (`payload` probed as `pg_catalog.jsonb`)
- SQL functions (`EXECUTE` + readiness `Probe`):
  - `public.eshu_content_substring_indexes_valid()` (`135_content_files_relative_path_trgm_index_lifecycle.sql`)
  - `public.eshu_require_content_substring_indexes_ready()` (`057_content_substring_index_state.sql`)
- Migrations (`pin: internal/storage/postgres/migrations/`): `001_ingestion_scopes.sql`, `004_content_store.sql`, `057_content_substring_index_state.sql`, `135_content_files_relative_path_trgm_index_lifecycle.sql`.

## 4. Neo4j Cypher census (read-only)

1. `#220` primary anchor & context read (`context_anchor_neo4j.go:124-193`, `context_handler.go:306-357`): `CALL () { MATCH ... UNION MATCH ... } WITH e ... OPTIONAL MATCH ... RETURN ...`.
2. `#408` repo identity hydration (`selector/entity_repo_identity.go:74-85`): `UNWIND ... MATCH (e) ... OPTIONAL MATCH ... RETURN ...`.
3. `#220`/`#408` repo selector fallback (`selector/selector.go:224-264`): `MATCH (r:Repository) ... RETURN ...`.
4. `#408` workload resolution (`resolve_workload_query.go:15-73`): `MATCH (w:Workload) ... RETURN ...`.
5. `#408` name-first fan-out (`resolve_namefirst.go:43-80`): `Repository` + `Workload` + `Package` reads.
6. `#408` repo-scoped entity resolution (`entity/handler.go:105-141`): `MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)-[:CONTAINS]->(e) ... RETURN ...`.

## 5. Digest pin set (`internal/entityread/grants_pin_test.go`)

Pin `coreserve v0.9.3`, `eshu/go v0.0.0-20261206054943-17d640193f8d`, and
SHA-256 digests of the 4 migrations, `serve_router.go`, 4 `querycontract`
files, 16 `internal/query/entity/` + `fallback/` + `selector/` files, 8
`content_reader*` / `elixir_semantic_types.go` files, and
`internal/content/artifacts/statements.go` (34 files total).

## 6. Rollback

Unset `ESHU_API_ENTITIES_COMPUTE`; both routes return to `serveEntityTerminated`
with zero DB/schema migration.

## 7. Post-`#778`/`#788`/`#793`/`#804` `poolbudget` reconciliation

Upstream `#778` landed the shared `evidenceread` (`+2`), `cloudread` (`+2`), and
`infraread` (`+2`) terms (bringing `PrimaryDefaultDemand()` to `79` across 26
consumers), `#788` added `replatformingread` (`+2`, bringing the 27-consumer
total to `81`), `#793` added `cicdread` (`+2`, bringing the 28-consumer total to
`83`), and `#804` added `freshnessread` (`+2`, bringing the 29-consumer total to
`85`). `internal/entityread` therefore lands as the **thirtieth** primary-line
consumer (`EntityReadConns = 2`), bringing `PrimaryDefaultDemand()` to `87` per
replica (fitting the `124` share on `1 + 1` ops-qa replicas at `926/1000` with
`37` spare; a hypothetical `2 + 1` surge share of `82` refuses all 30 defaults
at `87 > 82` / `1013/1000` while `82` passes at `998/1000`).
