# Runtime-declarations read census (epic #69, issue #440, P0)

P0 census and dark-compute record for `POST /api/v0/runtime-declarations/query`
(`eshu-hq/eshu-api#440`, Wave 2B) behind `ESHU_API_RUNTIME_DECLARATIONS_COMPUTE`
(default OFF).

Pins (`go.mod`): `coreserve` `v0.8.2`, `apilib` `v0.5.0`, upstream module
`github.com/eshu-hq/eshu/go` `v0.0.0-20261204204624-96d23482bb2d`.
Upstream handler paths below are relative to that module's `internal/`.

| Issue | Operation | Capability | Env Flag (default OFF) |
|---|---|---|---|
| `#440` | `POST /api/v0/runtime-declarations/query` | `runtime_declaration.version.list` | `ESHU_API_RUNTIME_DECLARATIONS_COMPUTE` |

## Arbiter ruling & vehicle

- **Vehicle**: `coreserve.NewCoreServeMux` at pinned `v0.8.2`, mounted via the
  Wave 2 lane registry (`registerWaveLaneWirer(api.WaveLaneRuntimeDeclarations,
  wireRuntimeDeclarationsCompute)` in `cmd/eshu-api/runtime_declarations_boot.go`)
  behind the existing W8b-narrow wave seam (`api/wave_compute_lanes.go`,
  `api/wave_compute_terminal.go`).
- **No upstream PR**: `GovernanceAudit` stays `nil`; `Getenv` is filtered to
  return `""` for every key (`runtimedeclaration.Handler` reads zero
  environment variables directly).
- **`GraphDriven: false`**: `BuildCoreRouter` (`query/serve_router.go:346-350`)
  wires `RuntimeDeclarations` with only `Neo4j`, `Profile`, and `Instruments`.
  Setting `GraphDriven: true` with `GraphBackendNeo4j` starts
  `InfraHandler`'s background `fulltext.Start` readiness watcher goroutine
  (`query/infra/fulltext/start.go:31-34`), which this lane does not serve.
  Leaving `GraphDriven` false matches `impact_boot.go`, `repositories_boot.go`,
  and `findings_boot.go`.

## P0 read-only POST classification

`POST /api/v0/runtime-declarations/query` is a **P0 read**, not a P6 mutation:

- HTTP `POST` is used solely to carry the structured filter and keyset-cursor
  JSON payload (`runtime`, `source_kind`, `repo_ids`, `version_below` /
  `major_below`, `limit`, `cursor`).
- All three Cypher statements emitted by `query/runtime/declaration/` and
  `query/repository/readmodel/name_lookup.go` are strictly read-only
  `MATCH ... RETURN` reads:
  1. `pageStatement` (`query/runtime/declaration/cypher.go:39-55`): reads
     `(:RuntimeDeclaration)` properties ordered by the five-part graph key
     `(repo_id, relative_path, line_number, runtime, order_index)` with
     `LIMIT $limit` (`limit + 1` truncation probe).
  2. `excludedStatement` (`query/runtime/declaration/cypher.go:63-73`): runs
     only when `version_below` or `major_below` is sent; counts undecided
     `(:RuntimeDeclaration)` nodes grouped by `spec_kind` using
     `coalesce(part, -1) = -1`.
  3. `readmodel.QueryRepositoryNamesByID`
     (`query/repository/readmodel/name_lookup.go:16-41`): runs only when
     `pageStatement` returns at least one row; reads `r.id` and `r.name` from
     `(:Repository)` where `r.id IN $repo_ids`.
- Zero writes occur to Neo4j or PostgreSQL, and no audit rows are appended.
- Every statement recorded from the real handler passes the production
  write-token scanner (`graphread.WriteFindings`) with zero findings
  (`api/runtime_declarations_parity_test.go`,
  `TestRuntimeDeclarationsDifferentialParityAndScannerCorpus`).

## Store class

- **Graph-only (`0` PostgreSQL connections)**.
- `CoreServeDeps.DB` is explicitly `nil`.
- `internal/poolbudget/primary.go` is untouched: this lane adds zero terms to
  the PostgreSQL primary connection budget.

## Auth classes

The Wave 2 seam rides behind the existing W8b-narrow auth gate
(`api/w8bnarrow_terminate.go`, `api/wave_compute_terminal.go`):

| Caller credential | Flag OFF | Flag ON (ready) | Flag ON (unconfigured/unready) |
|---|---|---|---|
| Shared key (`AllScopes`) | W8b-narrow core forward | Local `coreserve` mux (0 core calls) | Local fail-closed `503` (`reason: unconfigured`, 0 core calls) |
| Foreign bearer (scoped token, OIDC) | Explicit core relay | Explicit core relay (preserved) | Explicit core relay (preserved) |
| Session cookie (`eshu_session` / `__Host-eshu_session`) | Explicit core relay | Explicit core relay (preserved) | Explicit core relay (preserved) |
| Keyless or junk cookie | Dest `401` (0 core calls) | Dest `401` (0 core, 0 graph, span-silent) | Dest `401` (0 core, 0 graph) |
| Local authorizer deny (`allScopes == false`) | Dest `403` | Dest `403` (0 core, 0 handler) | Dest `403` (0 core, 0 handler) |

At boot, `wireRuntimeDeclarationsCompute` builds/reuses the shared
scoped-token chain (`deps.SupplyChains`): if no enforcement source (shared key
or `ESHU_SCOPED_TOKENS_FILE`) is configured, the lane stays unmounted and
never opens the graph, so the W8b-narrow gate rejects requests with `401` and
zero core calls (never dev mode). When a shared key is configured but
`ESHU_API_GRAPH_READ_URI` is unset, the lane fails closed locally with `503`
(`reason: unconfigured`) and zero core calls.

The lane also acquires or reuses the shared OTEL telemetry provider via
`deps.waveTelemetry()` and passes `tel.instruments` into
`coreserve.CoreServeDeps.Instruments`, preserving core's
`eshu_dp_runtime_declaration_query_duration_seconds` and
`eshu_dp_runtime_declaration_query_excluded_total` metrics when enabled.

## Consistency and error semantics

- **Truth & consistency**: `TruthBasisAuthoritativeGraph` over materialized
  `(:RuntimeDeclaration)` and `(:Repository)` nodes written by the
  `runtime_declaration_projection` reducer domain. Keyset pagination over the
  five-part identity key yields stable ordering without duplicates or gaps.
- **Comparison exclusions**: When `version_below` or `major_below` is supplied,
  declarations without sufficient resolved precision (`partial`, `range`,
  `alias`, `unresolved`, or unknown `other`) are omitted from the matched page,
  counted by `excludedStatement`, and named deterministically in
  `excluded_from_comparison` and `partial_reasons`.
- **Display-name degradation (`readNames`)**: A non-cancel failure in
  `QueryRepositoryNamesByID` degrades gracefully to `200` with matched
  declarations intact, empty `repo_name`, and
  `runtime_declaration_repository_names_unavailable` appended to
  `partial_reasons`. A client cancel (`context.Canceled`) does not degrade and
  answers `499`.
- **Graph error & deadline parity**:
  - `QueryRunner.ForRuntimeDeclarationsLane()` enables
    `WithCoreCallerDeadline()`, matching pinned core's parent-first deadline
    order (`runtime/declaration/handler.go:97` creates a plain 10 s
    `context.WithTimeout`). An expired plain caller deadline returns raw
    `context.DeadlineExceeded`, which the handler maps to its fixed `500`
    (`runtime declaration graph read failed` or
    `runtime declaration comparison exclusion read failed`).
  - Server-side transaction timeouts (`ErrGraphReadDeadline`) map to `504`
    (no `Retry-After`).
  - Transient connectivity / retryable failures (`ErrGraphUnavailable`) retry
    once on a fresh read session, then map to `503` with `Retry-After`.
  - Unclassified failures map to the handler's fixed `500` with zero driver
    message or credential leakage.
  - Invalid request bodies (empty body, malformed JSON, unknown fields such as
    `majorbelow`, `major_below` without `runtime`, both `major_below` and
    `version_below`, invalid `limit`, invalid `cursor`) answer `400` before
    touching the graph.

## `QueryRunner` budget and semaphore sharing

- Reuses the boot's single memoized `graphReadRuntime` (`deps.Graph`,
  `cmd/eshu-api/graph_read_boot.go`), registering at most one `graph_read`
  drain closer across all graph lanes.
- Derives `source.QueryRunner().ForRuntimeDeclarationsLane()`:
  - Store span name: `graphread.runtime_declaration_query`
    (`graphread.RuntimeDeclarationsSpanName`).
  - Shares the single Bolt driver pool and single `slots` semaphore
    (`PoolSize == ConcurrencyCap`) with impact, repositories, findings,
    delta-union, and status consumers, preserving the fleet ceiling in
    `internal/graphread/budget.go`.
  - Enforces `AccessModeRead`, the runtime write-token scanner
    (`cypherWriteFindings`), 10 s per-statement timeout, and 2-attempt retry
    on unavailability only.
  - End-to-end local route execution is bounded by
    `api.WaveComputeRequestBudget` (30 s).
- Missing `ESHU_API_GRAPH_READ_URI` (or nil `deps.Graph`) returns missing
  `ESHU_API_GRAPH_READ_URI`, leaving the lane fail-closed locally (`503`,
  zero core calls, never falling back to relay). Invalid graph configuration
  refuses boot under `ESHU_API_RUNTIME_DECLARATIONS_COMPUTE`.

## Verification evidence

### Live Neo4j proof (`internal/graphread/runtime_declarations_live_test.go`)

- **Container**: `ghcr.io/eshu-hq/ci-neo4j-community@sha256:eabfbb042bdaca2fd5e1950db1329b22c794eee80f0eacc4e7a729d44b2e863f`
- **Test**: `TestLiveRuntimeDeclarationGraphProof` (selected automatically by
  the existing `live-neo4j` CI job on `./internal/graphread/`; opens zero files
  and passes `TestLiveNeo4jProofOpensNoFile` and
  `TestLiveNeo4jRegistersEveryProof`).
- **Observed timing (`-race -count=1`)**: `1.18s` test (`2.235s` package,
  `3,917 ms` wall time).
- **Subtests passed (7/7)**:
  1. `filter_by_repo_ids_and_runtime_hydrates_repository_names` (`0.30s`)
  2. `version_below_compares_precision_and_reports_excluded_spec_kinds` (`0.24s`)
  3. `major_below_returns_strictly_lower_majors_and_excludes_non-numeric_specs` (`0.09s`)
  4. `keyset_cursor_pagination_walks_all_seeded_rows_without_gaps_or_duplicates` (`0.15s`)
  5. `empty_result_set_returns_empty_array` (`0.05s`)
  6. `bad_JSON_unknown_field_and_invalid_comparison_return_400` (`0.00s`)
  7. `write_statement_is_refused_by_scanner_before_reaching_Neo4j` (`0.00s`)

### Hermetic parity, zero-core, and latency benchmark (`api/runtime_declarations_parity_test.go`)

- Byte-identical differential parity against direct `coreserve.NewCoreServeMux`
  and flag-OFF core relay in both plain JSON and `application/eshu.envelope+json`
  across 15 request shapes (filters, 2- and 3-part `version_below`,
  `major_below`, cursor pagination, trailing-slash 404, `/api/v1/` alias, and
  all `400` validation errors).
- Zero-core proof: `InstallCoreCallCounter` and `http.DefaultTransport`
  tripwire both remain at `0`, while `RecordingStoreSpans` observes exact
  `graphread.runtime_declaration_query` Neo4j read spans (3 for version
  comparison, 0 on `401`).
- Latency benchmark (`go test -run '^$' -bench '^BenchmarkRuntimeDeclarationsLocalVsRelay$' -benchmem -count=1 ./api/`, `linux/arm64`):

| Path | ns/op | B/op | allocs/op |
|---|---|---|---|
| `local` (flag ON, in-process `coreserve` + `QueryRunner`) | `62,802` | `63,759` | `566` |
| `relay` (flag OFF, loopback HTTP forward to identical mux) | `122,615` | `105,359` | `671` |

Local compute cuts in-process request overhead by ~49% (`1.95x` faster) and
reduces allocations by ~39% per request versus loopback relay.

## Live-enablement blockers (before flipping flag ON in QA)

1. **Graph-read consent and configuration**: `ESHU_API_RUNTIME_DECLARATIONS_COMPUTE`
   is registered in the shared `graphread` security-boundary consent set
   (`internal/graphread/doc.go`, `cmd/eshu-api/graph_read_boot.go`) for the QA
   environment only (production is not granted; Neo4j Community Edition still
   requires a dedicated user before production). The QA deployment must mount
   `ESHU_API_GRAPH_READ_URI`, `ESHU_API_GRAPH_READ_USERNAME`, and
   `ESHU_API_GRAPH_READ_PASSWORD` alongside `ESHU_API_RUNTIME_DECLARATIONS_COMPUTE=1`.
2. **Zero-core live proof and rollback rehearsal**: verify live `200` parity,
   `graphread.runtime_declaration_query` spans, zero core-origin HTTP hits, and
   flag-OFF rollback before closing `#440`.

## Exact flag-OFF rollback

1. Unset `ESHU_API_RUNTIME_DECLARATIONS_COMPUTE` (or set it to `0` / `false`)
   in the deployment environment and roll the `eshu-api` pods.
2. With the flag OFF (default), `applyWaveComputeLanes` never invokes
   `wireRuntimeDeclarationsCompute`, never reads `ESHU_API_GRAPH_READ_*` on
   behalf of this lane, opens zero graph drivers or pools, and routes every
   `POST /api/v0/runtime-declarations/query` request byte-for-byte through the
   existing W8b-narrow core forward.
3. No schema changes, no data migration, and no changes to sibling routes or
   PostgreSQL pool budgets are involved.
