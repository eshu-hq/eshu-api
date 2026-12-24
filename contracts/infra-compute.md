# Infra Wave 2C local compute (dark)

Contract and proof summary for the four Wave 2C `infra` D4-wave routes
(`eshu-hq/eshu-api#235`, `#236`, `#428`, `#429`; epic `#69`). Design and
census record: `docs/internal/decisions/infra-census.md`.

Status: merged dark (all four `ESHU_API_INFRA_*_COMPUTE` flags default
OFF); pinned to `go/coreserve v0.9.1` (parent
`v0.0.0-20261205232949-4670f146b535`); live enablement gated on the
prerequisites below.

## Scope

Independently flag-gated (`1` or `true`, case-insensitive, trimmed):

- `GET /api/v0/infra/resources/count` (`#235`, `ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE`) — dual-store (`infraread` PG + `graphread` Neo4j)
- `GET /api/v0/infra/resources/inventory` (`#236`, `ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE`) — dual-store (`infraread` PG + `graphread` Neo4j)
- `POST /api/v0/infra/relationships` (`#428`, `ESHU_API_INFRA_RELATIONSHIPS_COMPUTE`) — Neo4j-only (zero PG)
- `POST /api/v0/infra/resources/search` (`#429`, `ESHU_API_INFRA_RESOURCES_SEARCH_COMPUTE`) — Neo4j-only (zero PG)
- Plus their `/api/v1/infra/...` aliases, trailing-slash `404` spellings,
  and `HEAD` on the GET routes (`#235`, `#236`).

Sibling D4 `infra` routes: `POST /api/v0/relationships/catalog` (`#433`,
`ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE`) and `POST
/api/v0/relationships/edges` (`#434`,
`ESHU_API_RELATIONSHIPS_EDGES_COMPUTE`) are wired dark-by-default over
`graphread` (`"relationships graph read"`, `30s`
`WaveComputeRequestBudget` with `Retry-After: 1` `503` on expiry,
fail-closed `503` unconfigured, flag-OFF rollback to `serveD4Terminated`;
census `docs/internal/decisions/relationships-census.md`); `/api/v0/ecosystem/overview`
(`#219`) and `/api/v0/ecosystem/graph-summary` (`#407`) are wired
dark-by-default behind `ESHU_API_ECOSYSTEM_COMPUTE` (census
`docs/internal/decisions/ecosystem-census.md`).

## Behavioral contract

1. **Flags OFF (default):** byte-identical to `serveD4Terminated`.
   Neither `internal/infraread` nor `internal/graphread` opens, and
   `ESHU_API_INFRA_READ_*` env vars are unread.
2. **Neo4j-only isolation (`#428`, `#429`):** enabling only
   `ESHU_API_INFRA_RELATIONSHIPS_COMPUTE` and/or
   `ESHU_API_INFRA_RESOURCES_SEARCH_COMPUTE` NEVER reads
   `ESHU_API_INFRA_READ_DSN` or `ESHU_API_INFRA_READ_MAX_CONNS`,
   reserves zero PostgreSQL pool budget, and opens zero PostgreSQL pools.
3. **Fail-closed readiness gates:**
   - `#235` and `#236` require BOTH `dbReady && graphReady`. If either
     PostgreSQL (`ESHU_API_INFRA_READ_DSN` unset or non-compatible boot
     probe) or Neo4j (`ESHU_API_GRAPH_READ_URI` unset) is unready, both
     lanes stay unwired and fail closed locally with `503` (no
     `Retry-After`, zero core-origin calls; never silently degrading to
     a full-graph scan).
   - `#428` and `#429` require `graphReady`. If Neo4j is unconfigured,
     both lanes stay unwired and fail closed locally with `503` (zero
     core-origin calls).
4. **Search fulltext safety (`#429`):** both muxes pin
   `GraphBackend: coreserve.GraphBackendNeo4j`, `GraphDriven: false`,
   and an empty `Getenv` allowlist (`ESHU_INFRA_SEARCH_KEY_READ` off),
   guaranteeing zero `fulltext.Readiness.Watch` background goroutines
   and keeping all search Cypher compatible with
   `graphread/cypher_scan.go`.
5. **Auth matrix (via untouched `d4ReadGate`):**
   - Shared-key Bearer: served locally with zero core-origin HTTP hits,
     `via="native"`, `outcome="local_ok"`, `core_latency_ms=0`.
   - Non-key Bearer (scoped token, OIDC) and session cookies
     (`eshu_session`, `__Host-eshu_session`): local `401` at `d4ReadGate`
     with zero core contact (post-P8 there is no relay leg), never
     touching the local mux.
   - Missing credential or junk cookie: dest `401` with zero core
     contact.
   - Empty server `ESHU_API_KEY`: fails closed unwired — `401` externally
     at `d4ReadGate` (zero core contact), with local
     `503 backend_unavailable` (`details.reason="unconfigured"`) applying
     only to direct terminal calls.
6. **Request budget:** `WaveComputeRequestBudget` (`30s`). Budget expiry
   before headers are written answers retryable `503` with
   `Retry-After: 1` (`outcome="local_retryable_503"`).
7. **Boot & pool-budget contract:**
   - `internal/infraread` reserves the 26th primary-line slot
     (`poolbudget.InfraReadDefaultMaxConns = 2`; full 26-consumer
     `PrimaryDefaultDemand() = 79 <= 124`, `45` spare on `1 + 1`
     replicas) at most once per `*boot` via `reservePrimaryLinePool`
     when `#235` or `#236` is ON with `ESHU_API_INFRA_READ_DSN` set.
   - Non-blank `ESHU_QUERY_PROFILE` other than `production`, unparseable
     `ESHU_API_INFRA_READ_DSN`, `ESHU_API_INFRA_READ_MAX_CONNS` without
     DSN or out of range, primary-line budget overflow, or invalid graph
     config refuses boot without echoing secrets.
8. **`#69` shared-key identity-lookup / zero-audit carve-out:**
   `ScopedTokenResolver: nil` and `GovernanceAudit: nil` exclude the
   three documented identity-store / audit edge cases from core parity.
9. **Rollback:** unset the `ESHU_API_INFRA_*_COMPUTE` flag(s).

## Proof coverage

| Guarantee | Test |
|---|---|
| Zero-core runtime, `DefaultTransport` tripwire, `via="native"`, `outcome="local_ok"`, `core_latency_ms=0`, auth matrix, `HEAD`, sibling isolation, budget `503` + `Retry-After: 1`, micro-benchmarks | `api/infra_zero_test.go` |
| Differential parity across `#235,#236,#428,#429` (200 plain/envelope, 400, 404, `/api/v1/`, trailing slash, `HEAD`, real `graphread.QueryRunner` scanner zero-findings check) | `api/infra_parity_test.go` |
| Boot wirers, all-OFF zero-touch, `#428/#429` zero-PG isolation, `#235/#236` single-pool/mux memoization, dual-store fail-closed gates, refusals, zero `fulltext.Readiness.Watch` goroutines, `"infra graph read"` span | `cmd/eshu-api/infra_boot_test.go` |
| Least-privilege 3-table / 11-column manifest, config redaction, span emission, PG 18 OID probe unit tests, 19-file upstream SHA-256 pin lock at `go/coreserve v0.9.1` (`4670f146b535`) | `internal/infraread/*_test.go` |
| Live PG 18 role probe, superuser & read-only refusals, Probe column necessity sweep, `ReadModelReady` SQL and 9-column `infra_resource_entities` grouped aggregate `SELECT` checks (`label`, `kind`, `resource_type`, `data_type`, `service_kind`, `provider`, `environment`, `resource_service`, `resource_category`) plus ungranted `repo_id` & write `42501` denials, absent/view checks | `internal/infraread.TestInfraReadProbeLive` (`live-postgres` CI) |

## Live enablement prerequisites

1. Provision `eshu_api_infra_read` with `internal/infraread.Grants()`
   before setting `ESHU_API_INFRA_READ_DSN` for `#235`/`#236`.
2. Shared `ESHU_API_GRAPH_READ_*` consent covers **the QA environment
   only** for `#235/#236/#428/#429`; **production is not granted**.
3. Verify pre-live environment parity: `ESHU_QUERY_PROFILE`
   (unset/`production`), `ESHU_API_V0_SUNSET_DATE`,
   `ESHU_SCOPED_TOKENS_FILE` (shared key absent), and
   `ESHU_INFRA_SEARCH_KEY_READ` (off on core-api for `#429` parity).
4. Capture live PG 18 (`#235`/`#236`) and Neo4j
   (`#235`/`#236`/`#428`/`#429`) QA flag-ON verification confirming zero
   core-origin HTTP calls, PostgreSQL `"infra read"` spans (`#235`/`#236`),
   and Neo4j `"infra graph read"` spans (with recorded owner sign-off
   for `#235/#236/#428/#429` in `internal/graphread/doc.go`) before
   enabling any flag live.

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
