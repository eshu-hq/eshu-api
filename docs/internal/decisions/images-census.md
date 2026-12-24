# Container images read census (epic #69, P0)

P0 record, Cypher audit, and binding `arbiter-eshu` rulings for
`GET /api/v0/images` (`eshu-hq/eshu-api#231`) and
`GET /api/v0/images/tag-history` (`eshu-hq/eshu-api#232`), part of epic `#69`,
taken against `eshu-api` `HEAD` `a95e405`. Both routes reside in frozen
`w8bNarrowWave` (`api/w8bnarrow_wave.go:123-124`, `Family: "images"`,
`Serve: w8bNarrowServeGated`) behind `w8bNarrowReadGate`
(`api/w8bnarrow_terminate.go:117`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under that `eshu/go` module unless noted
otherwise.

## 1. Classification — Strictly Neo4j-only (0 PG, 0 `poolbudget`)

| Issue | Route | Capability | Handler (`pin: internal/query/`) | Store class | Lane & env flag |
|---|---|---|---|---|---|
| `#231` | `GET /api/v0/images` | `platform_impact.container_image_list` | `(*ImageHandler).listImages` (`images.go:96-214`) | Neo4j only | `WaveLaneImages` / `ESHU_API_IMAGES_COMPUTE` |
| `#232` | `GET /api/v0/images/tag-history` | `platform_impact.container_image_tag_history` | `(*TagHistoryHandler).listTagHistory` (`tag_history.go:102-226`) | Neo4j only | `WaveLaneImagesTagHistory` / `ESHU_API_IMAGES_TAG_HISTORY_COMPUTE` |

Both routes are already mounted by `coreserve.NewCoreServeMux`
(`pin: internal/query/serve_router.go:381-385`). Neither handler reads
PostgreSQL (`CoreServeDeps.DB: nil`, zero `poolbudget` delta). Keeping
`GraphDriven: false` guarantees `startCoreInfraSearchKeyRead` never spawns an
uncancelled background `Readiness.Watch` goroutine.

## 2. Binding `arbiter-eshu` rulings

1. **Strictly Neo4j-only via shared `graphread.QueryRunner`:** Derive from the
   shared `*graphread.QueryRunner` with `WithCoreCallerDeadline()` (reusing the
   existing semaphore slots and driver pool; `DB: nil`, zero `poolbudget`
   delta, `GraphDriven: false`).
2. **Wave compute lane registration:** Register both lanes in
   `api/wave_compute_lanes.go` and `api/wave_compute_table.go` (each default
   OFF, `WaveComputeRequestBudget = 30 * time.Second`, `Retry-After: 1` on
   local budget expiry). Both rows already route through `w8bNarrowWaveTerminal`
   -> `waveComputeTerminal` (`api/wave_compute_terminal.go:61-79`), leaving
   `w8bNarrowWave` and `w8bNarrowReadGate` untouched.
3. **Mandatory `!graphReady` fail-closed `503`:** When a lane flag is ON and
   the graph runner is unwired or `!graphReady`, the compute seam MUST fail
   closed with local `503` (no `Retry-After`, never falling back to core relay).
4. **`TagHistoryHandler.Cursors == nil` is safe for shared-key callers:**
   Unscoped and shared-key `AllScopes` callers use `UnsealedCursorVersion` (`2`)
   and never invoke the DEK sealer. Scoped callers never cross the local lane
   (explicit relay on `w8bNarrowReadGate`).
5. **Graph-read consent (`internal/graphread/doc.go`):** Update
   `internal/graphread/doc.go` in Wave 2 to record `ESHU_API_IMAGES_COMPUTE`
   and `ESHU_API_IMAGES_TAG_HISTORY_COMPUTE` before any live flag-ON enablement.

## 3. Neo4j Cypher census (6 read-only single-clause statements)

All 6 reachable Cypher templates are pure single-clause `MATCH ... RETURN`
reads compatible with `graphread.QueryRunner` and scan clean under
`internal/graphread/cypher_scan.go` with zero write tokens:

| Template | Source (`pin: internal/query/`) | Route | Scope |
|---|---|---|---|
| `imageListCypher` | `images.go:37-56` | `#231` | All callers (`(:ContainerImage)`, `ORDER BY img.digest, img.uid SKIP $offset LIMIT $limit`) |
| `FirstPageCypher` | `taghistory/page.go:87-92` | `#232` | First page over `(:ContainerImageTagObservation {image_ref: $image_ref})` |
| `AfterKeyCypher` | `taghistory/page.go:107-115` | `#232` | Keyset continuation after timestamped key (plus null tail) |
| `NullTailCypher` | `taghistory/page.go:119-125` | `#232` | Keyset continuation inside null `first_observed_at` tail |
| `OffsetCypher` | `taghistory/page.go:132-138` | `#232` | `SKIP $offset LIMIT $limit` for unscoped / `AllScopes` callers |
| `BuiltFromCypher` | `taghistory/builtfrom.go:93-97` | `#232` | Scoped callers only (`(:ContainerImage)-[:BUILT_FROM]->(:Repository)`) |

## 4. Wire contract and error-shape parity

- **`#231` (`GET /api/v0/images`):**
  - Query params: optional `digest`, `repository_id`, `tag`, `limit` `[1, 200]`
    (default `50`), `offset >= 0`.
  - `200 OK` via `WriteSuccess` (`images`, `count`, `limit`, `offset`,
    `truncated`, optional `next_cursor`).
  - `400 Bad Request` via `WriteError` (plain JSON, ignores `Accept`).
  - `503`/`504` via `WriteGraphReadError` (`Accept` envelope-aware,
    `Retry-After: 2` on `503`); `500` via `tracing.WriteServerFailure` (plain).
- **`#232` (`GET /api/v0/images/tag-history`):**
  - Query params: required `repository_id` (must carry `oci-registry://`
    prefix) and `tag`; optional `limit` `[1, 200]` (default `50`), `offset >= 0`,
    and `cursor` (mutually exclusive with `offset`).
  - `400 Bad Request` via `WriteError` (plain JSON, ignores `Accept`).
  - `503`/`504` via `WriteGraphReadError` (`Accept` envelope-aware,
    `Retry-After: 2` on `503`); `404` on trailing slash (`/api/v0/images/tag-history/`).

## 5. Auth matrix and rollback

- **Auth (`w8bNarrowReadGate`):** Shared-key Bearer -> local compute (flag ON)
  or core forward (flag OFF); foreign Bearer or session cookie -> explicit
  relay (`viaRelay`); keyless, junk cookie, or empty `apiKey` -> local `401`.
- **Rollback:** Unset `ESHU_API_IMAGES_COMPUTE` and/or
  `ESHU_API_IMAGES_TAG_HISTORY_COMPUTE`; each route returns independently to
  `serveW8bNarrowTerminated` with zero DB or schema impact.
