# Semantic Search Census (`#441` — `POST /api/v0/search/semantic`)

## Design ruling (binding)

- **Operation:** `#441` — `POST /api/v0/search/semantic` (`semantic_search.curated_retrieval`, P0 read-only retrieval).
- **Ownership boundary:** Binary per boot via `ESHU_API_SEMANTIC_SEARCH_COMPUTE` (`dark` by default). When OFF, the W8a terminal stays `serveW8aTerminated` and forwards byte-for-byte to core. When ON, shared-key requests execute locally through the pinned `coreserve.NewCoreServeMux` (`v0.8.2`) over a dedicated primary-pinned reader pool (`internal/searchread`) and never fall back to core; keyless/invalid auth answers 401 at `w8aReadGate`; foreign scoped bearers (`eshu_tok_*`), OIDC bearers, and browser session cookies continue relaying through `w8aReadGate`.
- **Route & method confinement:** `api/w8a_wave.go` registers `POST /api/v0/search/semantic` and `POST /api/v0/search/semantic/`. For shared-key callers, `POST /api/v0/search/semantic` executes in the pinned `coreserve` mux, its trailing-slash twin `POST /api/v0/search/semantic/` reaches the pinned `coreserve` mux and answers `404` matching core's exact-path mount, and `POST` subpaths beyond `/` (e.g. `/api/v0/search/semantic/probe`) answer `404` locally with zero library and zero core contact, while foreign credentials still relay to core at `w8aReadGate` with zero local library contact; non-`POST` methods (e.g. `GET`, `PUT`, `OPTIONS`) do not match the `POST` W8a pattern and fall through to the generic `/api/` core relay (identical to flag-OFF, never invoking the local library).
- **Closure split for ZeroCore census:** `w8aWaveTerminal` selects `semanticSearchTerminal()` which returns disjoint OFF (`serveW8aTerminated`) and ON (`serveSemanticSearchLocal`) handler closures at mux construction time.
- **DB-unready fail-closed guard:** `api/` NEVER invokes `coreserve.NewCoreServeMux` when `library == nil` or `!dbReady` (prevents `coreserve`'s internal HTTP 500 on nil DB) and uniformly answers local `503` with `s.core == nil` (permanent `503`, no `Retry-After`) or `providerProfilesBlocked` (uniform `503` across `keyword`, `hybrid`, and `semantic`). Request execution is bounded by a `30s` deadline returning retryable `503` with `Retry-After: 1` when the library has written nothing; if the pinned library writes its own status on context deadline (for example `500`), that library response passes through unchanged with no `Retry-After`.
- **Shared-key identity-lookup carve-out:** Inherited from epic `#69`: local mux authentication compares the shared key via `APIKey` with `AuthEnforcementConfigured: true` and `Graph: nil`, without a scoped-token or session resolver. Its behavior differs from core only if core's identity store is failing or the shared key string were also registered as a scoped token.

## Classification (P0 read-query)

`POST /api/v0/search/semantic` runs read-only lexical BM25 retrieval (`eshu_search_index_*`), scope resolution (`ingestion_scopes`), document projection & vector build state/watermark checks (`eshu_search_document_projection_state`, `eshu_search_vector_scope_state`, `search_vector_build_materialization`), fact-record content enrichment (`fact_records`), and local persisted vector cosine scoring (`eshu_search_vector_metadata`, `eshu_search_vector_values`). Because vector query/scope resolution follows active generation visibility and `search_vector_build_materialization`, `internal/searchread` uses a primary-pinned connection (`adminwrite.OpenPinnedWith`) with `search_path=public` enforced.

## Grant manifest (role `eshu_api_search_read`, pool `search_read`)

Environment variables: `ESHU_API_SEARCH_READ_DSN` (secret), `ESHU_API_SEARCH_READ_MAX_CONNS` (`DefaultMaxConns = 2`, `MinMaxConns = 2`).

| # | Schema / Table | Privilege | Partition / Type Notes | Columns |
| --- | --- | --- | --- | --- |
| 0 | schema `public` | `USAGE` | Required schema lookup | — |
| 1 | `eshu_search_index_documents` | `SELECT` | `document` must be `pg_catalog.jsonb` | `document`, `document_id`, `document_length`, `generation_id`, `repo_id`, `scope_id`, `source_kind` |
| 2 | `eshu_search_index_terms` | `SELECT` | Hash-partitioned (`relkind = 'p'`, 64 partitions) | `document_id`, `generation_id`, `scope_id`, `term`, `term_frequency`, `term_key` |
| 3 | `eshu_search_index_stats` | `SELECT` | `relkind = 'r'` | `average_document_length`, `document_count`, `generation_id`, `scope_id` |
| 4 | `ingestion_scopes` | `SELECT` | `payload` must be `pg_catalog.jsonb` | `active_generation_id`, `observed_at`, `payload`, `scope_id`, `scope_kind` |
| 5 | `eshu_search_document_projection_state` | `SELECT` | `relkind = 'r'` | `document_count`, `generation_id`, `projection_revision`, `scope_id`, `state` |
| 6 | `eshu_search_vector_scope_state` | `SELECT` | `relkind = 'r'` | `build_fence`, `embedding_model_id`, `generation_id`, `projection_revision`, `provider_profile_id`, `scope_id`, `source_class`, `state`, `vector_index_version` |
| 7 | `search_vector_build_materialization` | `SELECT` | Watermark table | `embedding_model_id`, `materialized_at`, `provider_profile_id`, `source_class`, `vector_index_version` |
| 8 | `fact_records` | `SELECT` | `payload` must be `pg_catalog.jsonb` | `fact_id`, `fact_kind`, `generation_id`, `is_tombstone`, `observed_at`, `payload`, `scope_id`, `source_system` |
| 9 | `eshu_search_vector_metadata` | `SELECT` | `relkind = 'r'` | `build_state`, `created_at`, `document_id`, `embedding_content_hash`, `embedding_dimensions`, `embedding_model_id`, `failure_class`, `generation_id`, `last_success_at`, `provider_profile_id`, `scope_id`, `source_class`, `updated_at`, `vector_index_version` |
| 10 | `eshu_search_vector_values` | `SELECT` | `relkind = 'r'` | `created_at`, `document_id`, `embedding_content_hash`, `embedding_dimensions`, `embedding_model_id`, `generation_id`, `provider_profile_id`, `scope_id`, `source_class`, `updated_at`, `vector_index_version`, `vector_values` |

`searchread.Probe` inspects `pg_catalog` only (`c.relkind IN ('r','p')`, `pg_catalog.jsonb` check on `payload`, `metadata`, and `document`) and **never** reads `eshu_schema_migrations`. `internal/searchread/grants_pin_test.go` SHA-256 pins the exact 37 upstream files at `coreserve v0.8.2` (`github.com/eshu-hq/eshu/go v0.0.0-20261204204624-96d23482bb2d`): the 19 `internal/query/semanticsearch` files, 3 router/alias adapter files (`semantic_search_alias.go`, `serve_adapters_data.go`, `serve_router.go`), `internal/searchembedruntime/config.go`, 5 postgres search store files, and the 9 core table/partition DDL migrations (`001`, `003`, `003b`, `003c`, `003d`, `039a`, `040`, `054`, `055`).

## `pending_search_vector` truth-freshness contract

- `mode: "keyword"` queries only the deterministic lexical index and retains `freshness.state = "fresh"` regardless of vector build sweep status.
- Vector-backed modes (`mode: "semantic"` and `mode: "hybrid"`) evaluate `SearchVectorReadyWatermark` against `search_vector_build_materialization` + `eshu_search_document_projection_state` + `eshu_search_vector_scope_state` using a 2-minute freshness window (`searchVectorReadyFreshnessWindow`):
  - **Fresh (`fresh`):** watermark `materialized_at` is within 2 minutes, every active repository projection has `state = 'ready'`, and non-empty ready projections have matching `vector_scope.state = 'ready'` and `vector_scope.projection_revision = projection.projection_revision`.
  - **Building (`building` + `cause: "pending_search_vector"`):** missing watermark row, any active repository projection not `ready`, or missing/mismatched `vector_scope` revision.
  - **Stale (`stale` + `cause: "pending_search_vector"`):** watermark `materialized_at` older than 2 minutes while projections are otherwise ready.

## Embedder, provider-profile policy & zero-egress guarantee

1. `searchGateGetenv` allowlists **only** `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER` into `coreserve.NewCoreServeMux`; `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON`, `ESHU_SEMANTIC_SEARCH_PROVIDER_PROFILE_ID`, `ESHU_SEMANTIC_SOURCE_POLICY_*`, and all credentials are withheld (`""`).
2. `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER` (trimmed, case-sensitive) must be in `{"", "hash", "local_hash", "auto_hash"}`; any other value refuses boot before opening pools.
3. `ESHU_QUERY_PROFILE` (trimmed, case-sensitive) must be in `{"", "production"}`; non-production refuses boot, and `searchMuxDeps` forces `Profile: "production"`.
4. When `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON` is non-empty and `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER` is blank, boot logs one `ERROR`, sets `providerProfilesBlocked = true` on the lane without opening `searchread` or `coreserve.NewCoreServeMux`, and answers uniform local `503` on every request mode (`keyword`, `hybrid`, `semantic`) with zero DB/core/HTTP egress.
5. With `auto_hash` and profiles withheld, `searchembedruntime.ConfigFromEnv` selects `local_hash` (`provider_profile_id="local"`, `embedding_model_id="local-hash-v1"`) with zero network calls.

## Pool budget arithmetic

`search_read` joins `internal/poolbudget/primary.go` as the **15th** primary-line term (`DefaultMaxConns = 2`, validating the 15-term prefix of `57`, ahead of `work_items_read` 16th, `service_catalog_read` 17th, Wave 2's `manifest_read` 18th, `correlations_read` 19th, and `incident_read` 20th via `reservePrimaryLinePool`, `codeowners_read` 21st, and `compare_read` 22nd and final). Across the 2026-12-05 ops-qa standing-fleet census (`server 1000`, `standing fleet 692`, `headroom 60`, `1 + 1` replicas -> `124` per replica), all 22 defaults demand `71`, leaving `53` spare connections per replica (`894` of `1000` server connections on `1 + 1` replicas; `965` of `1000` on `2 + 1` replicas, `71 <= 82` share). `cmd/eshu-api/search_reader_boot.go` enforces the joint `SaturatingAdd` primary-line budget check before dialing.

## Flag & rollback

- Enable: `ESHU_API_SEMANTIC_SEARCH_COMPUTE=1` (or `true`).
- Rollback: unset `ESHU_API_SEMANTIC_SEARCH_COMPUTE` (or set `0`/`false`) and restart; traffic immediately reverts to `serveW8aTerminated` forwarding. No schema migration or data mutation is performed.

## Proof checklist

- [x] `internal/searchread` unit tests (`TestLoadConfig*`, `TestGrants*`, `TestOpen*`, `TestPoolEmitsSearchReadSpan`, `TestClassifyProbeRowsVerdicts`, `TestSemanticSearchUpstreamDigestsPinned`)
- [x] `internal/searchread` live PG grant & necessity proof (`TestSemanticSearchReadGrantsLive`)
- [x] `api/` hermetic compute, ZeroCore (`TestZeroCore_SemanticSearchClaim`), fail-closed 503, subtree 404, non-POST core relay, deadline 503 `Retry-After: 1`, and parity tests
- [x] `cmd/eshu-api` boot & reader runtime seam tests (`search_boot_test.go`, `search_reader_boot_seams_test.go`, `search_profile_carveout_test.go`, `boot_open_order_test.go`, `boot_lane_refusal_boot_test.go`)
- [x] `cmd/eshu-api` live PG end-to-end differential & freshness proof (`TestSemanticSearchComputeLive`)
- [x] CI registration (`live-postgres-search` + `ciworkflow` tests)
