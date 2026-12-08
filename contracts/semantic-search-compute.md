# Contract: Semantic Search Compute (`#441` — `POST /api/v0/search/semantic`)

## Route & Credential Posture

- Flag: `ESHU_API_SEMANTIC_SEARCH_COMPUTE` (`1` / `true`, trimmed case-insensitive; OFF by default).
- When OFF, `POST /api/v0/search/semantic` and `POST /api/v0/search/semantic/` run `serveW8aTerminated`, which since ADR-0002 Phase P8 (`#818`) fails closed with the locally written 503 (no core forward).
- When ON, `w8aReadGate` retains exact ingress separation:
  - Missing or malformed credentials answer `401` with zero core or library contact.
  - Foreign credentials (scoped tokens `eshu_tok_*`, OIDC bearers, browser session cookies) answer the local `401` at `w8aReadGate` with zero core contact (post-P8 there is no relay leg).
  - Shared-key requests execute locally through the pinned `coreserve.NewCoreServeMux` without falling back to core (`AssertNoCorePath` green).
- Exact path and method confinement: `api/w8a_wave.go` registers `POST /api/v0/search/semantic` and `POST /api/v0/search/semantic/`; for shared-key callers, `POST /api/v0/search/semantic` executes in the pinned `coreserve` mux, its trailing-slash twin `POST /api/v0/search/semantic/` reaches the pinned `coreserve` mux and answers `404` matching core's exact-path mount, and `POST` subpaths beyond `/` (for example `/api/v0/search/semantic/probe`) answer `404` locally with zero library and zero core contact, while foreign credentials answer the local `401` at `w8aReadGate` with zero local library contact and zero core contact (post-P8 there is no relay leg); non-`POST` methods (for example `GET`, `PUT`, `OPTIONS`) do not match the `POST` W8a pattern and fall through to the catch-all `/api/` dispatch, which answers the locally written 503 with zero core contact (post-P8 there is no generic core relay; never invoking the local library).

## Fail-Closed Status Semantics

1. Non-shared authorization failure -> local `403`.
2. `providerProfilesBlocked` (`ESHU_SEMANTIC_PROVIDER_PROFILES_JSON` non-empty and `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER` blank) -> uniform local `503` across `keyword`, `hybrid`, and `semantic`, with zero DB, mux, core, or outbound HTTP calls.
3. `library == nil || !dbReady` (unset `ESHU_API_SEARCH_READ_DSN` or non-compatible role probe) -> permanent local `503` (no `Retry-After`) without invoking `coreserve.NewCoreServeMux` (`api/semantic_search_compute.go:122-124`).
4. Local execution exceeding the `30s` request budget with nothing written by the library -> retryable `503` with `Retry-After: 1`; if the pinned library writes its own status on context deadline (for example `500`), that library response passes through unchanged with no `Retry-After`.

## Envelope & Truth Freshness

- Supports `application/json` and `application/eshu.envelope+json` response negotiation matching `coreserve.NewCoreServeMux` byte-for-byte.
- Blank embedder: `mode: "keyword"` answers `200` (`retrieval_state: "keyword_only"`), `mode: "hybrid"` answers `200` (`retrieval_state: "hybrid_degraded"`), and `mode: "semantic"` answers `503` (`error_code: "backend_unavailable"`, `"semantic mode requires an embedder"`).
- With `local_hash` or `auto_hash` (with provider profiles withheld by `searchGateGetenv`), `pending_search_vector` degrades only `semantic` and `hybrid`:
  - `fresh` when `search_vector_build_materialization.materialized_at` is within 2 minutes and all active repository projections are `ready` with matching ready `eshu_search_vector_scope_state.projection_revision`.
  - `building` (`cause: "pending_search_vector"`) on missing watermark, unready projection, or missing/mismatched vector scope revision.
  - `stale` (`cause: "pending_search_vector"`) when `materialized_at` is older than 2 minutes.
  - `keyword` remains `fresh` throughout.

## Telemetry & Proofs

- Pool gauges and connect failures export under `pool="search_read"`.
- Store reads emit `"search read"` (`db.system="postgresql"`, `db.operation="read"`) spans.
- Live PostgreSQL proofs run under CI lane `live-postgres-search` (`-run '^TestSemanticSearch.*Live$'` across `./cmd/eshu-api/ ./internal/searchread/`) with strict fail-on-skip.

## Wire framing (`eshu-hq/eshu-api#716`, post-P8)

Since ADR-0002 Phase P8 (`#818`) there is no relay leg on these routes:
flag off fails closed with the locally written `503
backend_unavailable` and flag on serves the locally written answer — both
flag legs are local writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. The
shared fallback leg is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength` (ordinary 503 with `Content-Length`, no transfer coding) and `TestDispatchFallbackFramingFollowsSizeRule` (2048 B carries `Content-Length`, larger bodies chunk); this lane's parity tests compare
status, headers and body through a recorder, which is framing-neutral by
design.
