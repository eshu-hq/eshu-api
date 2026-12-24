# Semantic evidence read census (epic #69, P0)

P0 census, SQL audit, and binding `arbiter-eshu` rulings for
`GET /api/v0/semantic/code-hints` (`eshu-hq/eshu-api#274`) and
`GET /api/v0/semantic/documentation-observations` (`eshu-hq/eshu-api#275`),
part of epic `#69`, taken against `eshu-api` `HEAD` `a95e405`. Both routes
reside in frozen `w8bNarrowWave` (`api/w8bnarrow_wave.go:119-120`,
`Family: "semantic"`, `Serve: w8bNarrowServeGated`) behind `w8bNarrowReadGate`
(`api/w8bnarrow_terminate.go:117`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under that `eshu/go` module unless noted
otherwise.

## 1. Classification — Strictly PostgreSQL-only (0 Neo4j, 0 SQL functions)

| Issue | Route | Capability | Handler (`pin: internal/query/semantic_evidence.go`) | Store class | Lane & env flag |
|---|---|---|---|---|---|
| `#274` | `GET /api/v0/semantic/code-hints` | `semantic_evidence.code_hints.list` | `(*SemanticEvidenceHandler).listCodeHints` (`:105-188`) | PG only | `WaveLaneSemanticCodeHints` / `ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE` |
| `#275` | `GET /api/v0/semantic/documentation-observations` | `semantic_evidence.documentation_observations.list` | `(*SemanticEvidenceHandler).listDocumentationObservations` (`:101-188`) | PG only | `WaveLaneSemanticDocumentationObservations` / `ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE` |

Both routes are already mounted by `coreserve.NewCoreServeMux`
(`pin: internal/query/serve_router.go:242`, `SemanticEvidenceHandler.Mount` at
`pin: internal/query/semantic_evidence.go:89-92`). Execution performs 0–2
autocommit `SELECT`s per request (0 when `access.Empty()`), zero Neo4j reads,
zero writes, zero transactions, and zero custom PostgreSQL functions.

## 2. Binding `arbiter-eshu` rulings — Reuse `internal/findingsread`

1. **Reuse `internal/findingsread` (`+0` grants, `+0` `poolbudget`):** Wire
   both lanes over the existing lazy `b.findingsReader.source()` reuse from
   `#778`. Every required table and column is a strict subset of
   `findingsread.Grants()`: `+0` tables, `+0` columns, `+0` SQL functions, and
   `+0` `poolbudget` terms (`PrimaryDefaultDemand()` stays `79 / 124` per
   replica and `79 / 82` on `2+1` surge).
2. **Wave compute lane registration:** Register both lanes in
   `api/wave_compute_lanes.go` and `api/wave_compute_table.go` (default OFF,
   `WaveComputeRequestBudget = 30 * time.Second`, `Retry-After: 1` on local
   budget expiry). Both rows already flow through `w8bNarrowWaveTerminal` ->
   `waveComputeTerminal` (`api/wave_compute_terminal.go:61-79`), leaving
   `w8bNarrowWave` and `w8bNarrowReadGate` untouched.
3. **Mandatory `!dbReady` fail-closed `503`:** When `DB == nil`,
   `ContentReader.SemanticEvidence` (`:354-356`) silently returns an empty
   `200 OK` page (and `h.Content == nil` returns `501`). The local compute seam
   MUST fail closed with local `503` (no `Retry-After`) whenever unwired or
   `!dbReady`.
4. **Wave 2 obligations:** Update `internal/findingsread/doc.go`, add
   `internal/findingsread/grants_semantic_pin_test.go` without widening
   `familyManifests()` or `Grants()`, and enroll `TestSemanticEvidenceLive` in
   `live-postgres` (never `TestSemanticSearch*`).

## 3. PostgreSQL SQL census (3 tables, 15 columns max, 0 SQL functions)

| Table | Migration (`pin: internal/storage/postgres/migrations/`) | Cols | Columns |
|---|---|---|---|
| `public.fact_records` | `003_fact_records.sql` | 8 | `fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id, source_system` |
| `public.ingestion_scopes` | `001_ingestion_scopes.sql` | 3 unscoped / 4 scoped | `active_generation_id, scope_id, status` (+ `payload` when scoped) |
| `public.scope_generations` | `002_scope_generations.sql` | 3 | `generation_id, scope_id, status` |

All columns above are already covered by `internal/findingsread`'s union grant
manifest (`internal/findingsread/grants_documentation.go` and
`grants_iac.go`) and verified at boot by `findingsread.Probe`.

## 4. Wire contract and asymmetric error metadata

- **Query parameters (30 total):**
  - At least one of the 27 scope/filter parameters is required
    (`hasScopeOrFilter`, `pin: internal/query/semantic_evidence.go:264-278`):
    `fact_id`, `scope_id`, `generation_id`, `repo`, `target_id`, `service_id`,
    `source_class`, `source_id`, `document_id`, `section_id`, `relative_path`,
    `entity_id`, `provider_profile_id`, `provider_kind`, `prompt_version`,
    `redaction_version`, `extraction_mode`, `policy_state`, `redaction_state`,
    `freshness_state`, `admission_state`, `corroboration_state`,
    `observation_type`, `hint_type`, `relationship_kind`, `q`, or
    `updated_since` (RFC3339). (`target_kind` is accepted as a filter but does
    not alone satisfy `hasScopeOrFilter()`.)
  - Pagination: `limit` in `[1, 200]` default `50`, `cursor >= 0` (offset
    cursor string).
- **Error-shape split (pin verbatim in parity tests):**
  - `400 Bad Request` from `documentationPagination` or
    `documentationUpdatedSince` (`documentation.go`) carries `correlation_id`.
  - Missing-filter `400`, nil-store `501`, and `500`
    (`semantic_evidence.go:304-347`) carry `capability` (envelope-aware when
    `Accept` requests the envelope, plain `{error_code, message, capability}`
    otherwise).
  - `503` (`Retry-After: 2`) and `504` go through `WriteGraphReadError`.
  - Trailing slashes return `404` on the `coreserve` mux.

## 5. Auth matrix and rollback

- **Auth (`w8bNarrowReadGate`):** Shared-key Bearer -> local compute (flag ON)
  or core forward (flag OFF); foreign Bearer or session cookie -> explicit
  relay (`viaRelay`); keyless, junk cookie, or empty `apiKey` -> local `401`.
- **Rollback:** Unset `ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE` and/or
  `ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE`; each route returns
  independently to `serveW8bNarrowTerminated` with zero DB or schema impact.
