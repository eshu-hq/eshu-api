# Entities local compute (dark)

Contract and proof summary for the `entities` entity-wave routes
(`eshu-hq/eshu-api#220` `GET /api/v0/entities/{entity_id}/context`,
`#408` `POST /api/v0/entities/resolve`; epic `#69`). Design and census
record: `docs/internal/decisions/entities-census.md`.

Status: merged dark (`ESHU_API_ENTITIES_COMPUTE` default OFF); live
enablement gated on provisioning `eshu_api_entity_read` and recording
graph-read owner consent.

## Scope

Flag-gated (`ESHU_API_ENTITIES_COMPUTE=1|true`, case-insensitive, trimmed):

- `GET /api/v0/entities/{entity_id}/context` (`#220`)
- `POST /api/v0/entities/resolve` (`#408`)
- Plus their `/api/v1/entities/*` aliases and trailing-slash `404` spellings.

Explicitly out of scope:

- All other `entityWave` rows (the four Wave 1 `services` routes, `#280`,
  workloads, and investigations) remain untouched on `api/entity_wave.go`
  (`TestEntityWaveFrozen`).

## Behavioral contract

1. **Flag OFF (default):** byte-identical to `serveEntityTerminated`.
   Neither `internal/entityread` nor `internal/graphread` opens for
   this lane, and `ESHU_API_ENTITY_READ_*` env vars are unread.
2. **Flag ON — Auth matrix (via untouched `entityReadGate`):**
   - Shared-key Bearer: served locally by pinned `coreserve.NewCoreServeMux`
     (`coreserve v0.9.3`, parent `v0.0.0-20261206054943-17d640193f8d`)
     with zero core-origin HTTP calls.
   - Non-key Bearer (scoped token, OIDC) and browser session cookies
     (`eshu_session`, `__Host-eshu_session`): local `401` at
     `entityReadGate` with zero core contact (post-P8 there is no relay
     leg), never touching the local entities mux.
   - Missing credential, junk cookie, or empty server `ESHU_API_KEY`:
     dest `401` with zero core contact.
3. **Strict dual-store readiness gate:**
   - `coreserve.NewCoreServeMux` is built ONLY when BOTH `graphReady == true`
     and `dbReady == true` (`GraphBackend: GraphBackendNeo4j`,
     `GraphDriven: false`, `Profile: "production"`, `ScopedTokenResolver: nil`,
     `GovernanceAudit: nil`, empty `Getenv`).
   - Local serving requires ALL of `library != nil`,
     `graphReady == true`, and `dbReady == true`
     (`api/entities_compute.go:162`); otherwise shared-key
     callers receive permanent dest local `503` (no `Retry-After`, zero
     core contact — preventing upstream silent nil-Neo4j / nil-Content fallback).
4. **Request budget and deadline handling:**
   - Every local entities request runs under `EntitiesRequestBudget`
     (`30s`, matching `dispatchTimeout` and `< serverWriteTimeout`).
   - If the budget expires before the library writes headers, dest
     answers retryable `503` with `Retry-After: 1`
     (`outcome="local_retryable_503"`).
5. **Boot and pool-budget contract:**
   - Joins `internal/poolbudget/primary.go` as the **30th** primary-line
     consumer (`EntityReadConns = 2`, `PrimaryDefaultDemand() = 87 <= 124`,
     `37` spare; `926/1000` on 1+1 replicas; a hypothetical 2+1 surge share
     of 82 refuses at `87 > 82` / `1013/1000` while 82 passes at `998/1000`)
     via `postServicesPrimaryLineTerms` and `b.wave5PrimaryPools`.
   - Non-blank `ESHU_QUERY_PROFILE` other than `"production"`, unparseable
     `ESHU_API_ENTITY_READ_DSN`, `ESHU_API_ENTITY_READ_MAX_CONNS` without
     DSN or out of range, or primary-line budget exhaustion refuses boot
     cleanly without echoing secrets.
   - `entity_read_pool` registers its drain closer and reuses
     `existingPostServicesTelemetry` before building its own.

## Proof coverage

| Guarantee | Test |
|---|---|
| `entityWave` frozen & W5 lane file hygiene | `api.TestEntityWaveFrozen`, `api.TestW5LaneFileHygiene` |
| Cypher scanner `CALL () {` + bare `\r` comment fix + `ForEntitiesLane` | `internal/graphread` `TestCypherWriteFindings_CallAndStartCorrections`, `TestForEntitiesLane*`, `TestQueryRunner_ForEntitiesLane` |
| AST & runtime zero-core boundary + auth + readiness + budget + flag-OFF control | `api/entities_zero_test.go` |
| Differential parity for `#220` & `#408` over real `ForEntitiesLane()` | `api.TestEntitiesDifferentialParity` |
| Upstream SHA-256 lock (34 files at `coreserve v0.9.3` / `17d640193f8d`) + 4-table / 22-column (2 JSONB-probed: `content_entities.metadata`, `ingestion_scopes.payload`) / 2-function manifest + live PG 18 proof | `internal/entityread` (`grants_pin_test.go`, `TestEntityReadLive`) |
| Boot wiring, 30-term `poolbudget` boundary, Wave 5 telemetry reuse, closer order | `cmd/eshu-api/entities_boot_test.go`, `boot_lane_refusal_boot_test.go`, `boot_open_order_test.go` |
| Live dual-store PG 18 + Neo4j combined parity (`CALL ()` anchor + PG fallback + `#408` + `42501` + flag-OFF control) | `cmd/eshu-api.TestEntitiesCombinedLive` (`live-impact` CI) |

## Wire framing (`eshu-hq/eshu-api#716`, post-P8)

Since ADR-0002 Phase P8 (`#818`) there is no relay leg on these routes:
flag off fails closed with the locally written `503
backend_unavailable` and flag on serves the locally written answer — both
flag legs are local writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. HEAD is the exception: it carries neither `Transfer-Encoding` nor a body — `Content-Length` the buffered write produced at or below 2048 bytes, and neither `Content-Length` nor `Transfer-Encoding` above 2048 bytes (net/http never chunks a HEAD response). The
shared fallback leg is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength` (ordinary 503 with `Content-Length`, no transfer coding) and `TestDispatchFallbackFramingFollowsSizeRule` (2048 B carries `Content-Length`, larger bodies chunk); this lane's parity tests compare
status, headers and body through a recorder, which is framing-neutral by
design.
