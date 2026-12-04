# Content files and entities search local compute (dark)

Proof section for `eshu-hq/eshu-api#405` (`POST /api/v0/content/files/search`) and `#402`
(`POST /api/v0/content/entities/search`), epic `#69`. Design record and proof checklist:
`docs/decisions/content-census.md`. Relay contract: `contracts/content-search-termination.md`.

Status: merged dark with proof; live enablement blocked.

No log-only carve-out: a request integer past `int4`, cursor `start_line` included, writes no
`postgres.store.error` record on either route (`TestContentSearchCursorOverflowLive`).

## Live enablement

Ruled condition for all four content search flags, verbatim from
<https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7403888736>:

> No content search flag (`ESHU_API_CONTENT_FILES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE`, `ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE`) is turned on in any environment until eshu-api `main` pins a `go/coreserve` tag whose parent contains the eshu-hq/eshu#12063 fix, the log carve-out section and its test are removed in that bump, and the deployed build's boot probe answers compatible against the target database's migration ledger. Until then a shared-key caller can write `ERROR` records that quote a cursor integer.

Upstream defect: <https://github.com/eshu-hq/eshu/issues/12063>. These two routes emit no such
record at the current pin; the condition applies to their flags all the same.

Enablement also requires: `ESHU_QUERY_PROFILE` is unset or `production` on core-api; otherwise every enveloped content answer differs from core's in `truth.profile`.

Latency and pool condition: before any content flag goes on live, record on #69 the chosen
`ESHU_API_CONTENT_READ_MAX_CONNS` with pool-budget arithmetic showing it fits after the read-only
re-census, and a harness run at that ceiling, at expected peak concurrent content callers per
replica, on a representative corpus, giving local and relay p50/p95 and reader
`WaitCount`/`WaitDuration` per operation
([ruling](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7406221563)). Do not enable
`ESHU_API_CONTENT_FILES_SEARCH_COMPUTE` or `ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE` at a ceiling
where that run shows local p95 above the relay's unless the owner accepts that on #69.

## What changes

With `ESHU_API_CONTENT_FILES_SEARCH_COMPUTE` or `ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE` on,
the shared-key leg of that route is answered by the pinned coreserve library mux over the content
reader pool (`api/content_search_terminate.go`, `api/content_local.go`). It makes zero core calls,
and a missing piece answers the local 503, never a forward. Off, the default, is the core forward
byte for byte. Scoped tokens, OIDC bearers and session cookies keep relaying; no credential and a
junk cookie keep the dest 401. Subtree spellings (`<route>/x`) answer core's `404 page not found`
on both sides. Rollback is the flag; no data migrates.

The content reader pool opens only with a content flag on, a valid local embedder value, a blank or
`production` `ESHU_QUERY_PROFILE`, a shared key and a set `ESHU_API_CONTENT_READ_DSN`; the library
mux is built only after the boot probe reports the role compatible. With a content flag on, an
invalid embedder value or an `ESHU_QUERY_PROFILE` in eshu-api's environment that is neither blank
nor `production` refuses boot. With no shared key every content route answers 401. With a non-empty
`ESHU_SEMANTIC_PROVIDER_PROFILES_JSON` and the embedder unset or blank, a flipped ON route here
answers the local 503. The pool is the fourteenth primary-line term (demand 55 of a share of 33 at
the sibling defaults).

The declared header delta (`Sunset`, `/api/v1/`) and framing delta
(`Content-Length`/`Transfer-Encoding`) in `contracts/content-point-reads-wave.md` apply to these
two routes unchanged. `TestContentSearchFlagChangeAltersOnlyFraming` pins the framing delta for
both, served and subtree rows.

## Proof

Live tests are in `cmd/eshu-api` and run in the `live-postgres-content` job. "Both sides" means
flag off (the forward to a reference core origin) and flag on with the core origin unreachable.

| Checklist item | Where it is proved |
| --- | --- |
| Flags off; flag on with zero core hits; relayed credentials; 401s; unset DSN; subtree; `/api/v1/` and `Sunset` skew | `TestContentFlippedRoutesLive`, over the corpus rows of both routes |
| No other path reaches the library handler | `TestContentSeamFlippedRoutesOnly`, `TestContentLocalSubtreeAnswersCoreNotFound` |
| Library differential: success, 400, 404, 409, 500, selectors, repository sets, limit, offset, cursor, truncation, trailing slash | `TestContentDifferentialLive` with `content_corpus_files_search_test.go` and `content_corpus_entities_search_test.go` |
| Every row again with the envelope `Accept`: 200, the ambiguous 409 and `rank_cursor` 400s enveloped, every other status the plain bytes | `TestContentDifferentialLive`, `TestContentFlippedRoutesLive` (`content_envelope_live_test.go`) |
| 16 concurrent callers on the default pool, under `-race`, get the forward's answers (allowance below) | `TestContentFlippedRoutesLive` (`content_flipped_burst_live_test.go`) |
| Grant sufficiency and per-column necessity; rerank equivalence across embedder values | `TestContentDifferentialLive` (`assertContentRequestNecessity`, `assertContentRerankEquivalence`) |
| Deterministic budget partial, plain and enveloped | `TestContentSearchDegradedLive` |
| Substring indexes not ready: 503 on both sides | `TestContentSearchDegradedLive` |
| `content` or `source_cache` revoked after boot | `TestContentSearchDegradedLive` |
| `rank_cursor` start, resume across the flag, 409 `basis_changed`, unsupported; rerank off | `TestContentSearchRankWalkLive` and the corpus rows |
| The library lines on the default logger, with closed attribute sets | `TestContentSearchDefaultLoggerLive` |
| Spans, metrics, logs with request-body canaries | `TestContentFlippedTelemetryLive`, `TestContentSearchDegradedLive` |
| Request integers past `int4`: parity, no store-error record, number absent from logs, metrics, spans | `TestContentSearchCursorOverflowLive` |
| No governance-audit row | `TestContentMuxDepsCarryNoResolverOrAudit`; the live row counts are observations only |

Burst allowance: an unscoped search runs under a clock (the walk's work budget, and on files the
snippet re-read's statement timeout), so under load one of those rows may answer a declared budget
partial, or the same page without snippets. The burst accepts only those two answers, only on
unscoped 200 rows, logs how many it saw, and still requires each row to match the forward at least
once. A partial counts only if its rows are an ordered prefix of the forward's page (a row may lack
its snippet) and, when enveloped, its truth level is `partial`
(`content_flipped_burst_budget_test.go`).

## Library behaviour behind these rows

Both sides answer the same; these are the pinned library's answers, not choices made here. The
tests assert statuses and parity; the default and zero clamps are read from the pinned source.

- `limit` above 200 is clamped to 200 and answers 200; `limit` 0 or negative is the default 50.
- `offset` 10000 answers 200 and 10001 answers 400. A negative offset is 0.
- `budget_ms` is accepted on the unscoped files search from 100 to 10000. Outside that range, not an
  integer, or with a repository filter is 400. Any `budget_ms` on entities search is 400.
- A spent budget is 200 with `partial` and `truncated`, and truth level `partial` when enveloped.
  Files also carries `documents_not_searched`.
- The unscoped files search checks both substring readiness functions, and entities only the first:
  with the lowercase trigram index dropped, files answers 503 and entities 200.
- A failed snippet re-read answers 200 without `match_snippet` and `match_line`.
- With the envelope `Accept`, 200, the ambiguous-selector 409 and the `rank_cursor` refusals
  (400 and the window 409) are enveloped. Every other 400, the 404, the 500 and the
  index-not-ready 503 answer the same bytes as without it.
- The rank walk window is the first 200 lexical rows. A change inside it answers 409; a change past
  it leaves the cursor valid. A cursor minted on one side resumes on the other.
- An unscoped entity cursor with `start_line` beyond `int4` answers 200: the library clamps it to the
  `int32` range before binding (`saturateCursorStartLine`, `internal/query/search/unscoped/entities.go`).
  A files cursor naming `start_line` is 400 before any statement.

## Default-logger lines

At this pin the core serve mux does not pass its logger to the content reader
(`internal/query/serve_router.go` applies `WithInstruments` and no `WithUnscopedSearch`), so these
library lines bypass eshu-api's JSON logger. They go to the process default logger, which eshu-api
does not replace: plain text on stderr.

| Message (level) | Attributes | Source in `internal/query` |
| --- | --- | --- |
| `unscoped content search returned a partial result` (INFO) | `event_name` = `content_search.unscoped_partial`, `reason`, `budget_ms`, `elapsed_ms`, `overrun_ms`, `rows_scanned_in_order`, `rows_matched`, `documents_not_searched`, `tail_ran`, `tail_cancelled`, `progressed`, `steps_cancelled`, `ended_in` | `search/unscoped/telemetry.go` |
| `unscoped entity search returned a partial result` (INFO) | `event_name` = `content_search.unscoped_entity_partial` and the same keys without `documents_not_searched` | `search/unscoped/telemetry.go` |
| `search snippet enrichment degraded to omission` (WARN) | `snippet_rows`, `snippet_enriched`, `error`. Not written when the re-read ends on its statement timeout | `content_reader_search_snippets.go` |
| `scoped_search_context_deadline` (WARN) | `operation`, `pattern_class`, `elapsed_ms`, `limit`, `offset`. A repository-filtered search that ends past the request deadline | `content_reader_search_page.go` |

None carries the search pattern. `budget_ms`, `limit` and `offset` reflect request values.

The snippet line's `error` is not driver text in eshu-api: its content reader pool is bounded
(`coreserve.NewBoundedConnector`), so a driver failure reads as a fixed text such as
`postgres store statement failed`, and the driver detail goes to the `postgres.store.error` record
on the logger eshu-api configures. core-api writes the same lines to its default logger, but at
this pin it opens its pool with `runtime.OpenPostgres`, which does not bound errors, so its snippet
line carries the raw driver text. Whether that text can quote a request value is not proven.

Collect stderr and match these lines by message. Upstream:
<https://github.com/eshu-hq/eshu/issues/12069>; it names the first and third rows only, and the
fourth calls `slog.Default` directly, so passing the mux logger down would not move it.
`TestContentSearchDefaultLoggerLive` pins the four rows.

## Signals

Each call records the dest lane span, the library `postgres.query` spans and the reader pool store
spans. Some library search lines go to `slog.Default` instead (see Default-logger lines). The
canary scan reads `slog.Default` as well as the dest log, metrics and exported spans.

## Latency

`TestContentSearchLatencyTable` (manual, gated on `ESHU_CONTENT_LATENCY_PG_DSN`; no CI lane runs
it). Measured at commit `1ffa3b76f6fa52b6e5dd1f5cf1ea2498bca4d168`. Host: 16-vCPU arm64,
go1.26.11, throwaway CI-pinned PostgreSQL 18.7 on loopback. The host was shared with other work:
1-minute load 9.3 to 10.8 during run 1 and 10.8 to 9.8 during run 2. Two runs: run 1 local lane
first, run 2 relay first (`ESHU_CONTENT_LATENCY_RELAY_FIRST=1`). Each cell is run 1 / run 2: 50
warm-up calls, then 512 timed calls. Reference pool: 30 open / 10 idle.

```sh
ESHU_CONTENT_LATENCY_PG_DSN=... go test ./cmd/eshu-api/ \
  -run '^TestContentSearchLatencyTable$' -count=1 -v
```

| op | request | max conns | callers | local p50 ms | local p95 ms | relay p50 ms | relay p95 ms | reader WaitCount | reader WaitDuration | ref WaitCount | ref MaxIdleClosed |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 2 | 1 | 0.122 / 0.068 | 0.205 / 0.114 | 0.153 / 0.113 | 0.281 / 0.175 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 2 | 16 | 0.791 / 0.441 | 3.044 / 2.036 | 0.478 / 0.374 | 3.129 / 2.656 | 504 / 504 | 491.491ms / 297.602ms | 0 / 0 | 10 / 14 |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 4 | 1 | 0.103 / 0.070 | 0.146 / 0.116 | 0.135 / 0.118 | 0.237 / 0.176 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 4 | 16 | 0.500 / 0.319 | 2.312 / 1.057 | 0.475 / 0.380 | 2.565 / 1.807 | 492 / 498 | 284.385ms / 160.459ms | 0 / 0 | 9 / 12 |
| files/search | `{"query":"hello"}` | 2 | 1 | 1.284 / 1.095 | 1.646 / 1.383 | 1.199 / 1.104 | 1.494 / 1.384 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"query":"hello"}` | 2 | 16 | 8.062 / 7.636 | 21.086 / 19.380 | 3.313 / 3.375 | 5.920 / 5.993 | 1015 / 1012 | 4.169612s / 3.905474s | 0 / 0 | 6 / 6 |
| files/search | `{"query":"hello"}` | 4 | 1 | 1.160 / 1.104 | 1.528 / 1.453 | 1.249 / 1.110 | 1.656 / 1.398 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"query":"hello"}` | 4 | 16 | 4.653 / 4.049 | 10.194 / 10.146 | 3.752 / 3.282 | 7.548 / 5.495 | 1005 / 1006 | 1.955702s / 1.790539s | 0 / 0 | 6 / 6 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 2 | 1 | 0.346 / 0.332 | 0.534 / 0.440 | 0.422 / 0.362 | 0.655 / 0.485 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 2 | 16 | 1.880 / 1.788 | 8.580 / 7.005 | 1.020 / 1.093 | 4.282 / 2.802 | 509 / 508 | 1.22316s / 1.132265s | 0 / 0 | 14 / 18 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 4 | 1 | 0.402 / 0.321 | 1.230 / 0.441 | 0.398 / 0.362 | 0.533 / 0.527 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 4 | 16 | 1.070 / 1.038 | 3.535 / 3.233 | 0.992 / 0.919 | 3.296 / 2.144 | 496 / 499 | 533.232ms / 500.962ms | 0 / 0 | 16 / 17 |
| entities/search | `{"query":"main"}` | 2 | 1 | 1.335 / 0.994 | 2.280 / 1.144 | 1.567 / 1.053 | 4.070 / 1.244 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"query":"main"}` | 2 | 16 | 9.473 / 5.650 | 36.961 / 22.262 | 6.767 / 2.666 | 11.782 / 3.992 | 510 / 503 | 6.036131s / 3.412691s | 0 / 0 | 6 / 6 |
| entities/search | `{"query":"main"}` | 4 | 1 | 1.168 / 0.978 | 1.449 / 1.057 | 1.188 / 1.034 | 1.490 / 1.172 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"query":"main"}` | 4 | 16 | 3.581 / 3.131 | 11.003 / 10.452 | 2.850 / 2.280 | 4.802 / 4.026 | 504 / 491 | 1.726316s / 1.515634s | 0 / 0 | 6 / 6 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 2 | 1 | 0.312 / 0.294 | 0.402 / 0.332 | 0.378 / 0.348 | 0.496 / 0.393 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 2 | 16 | 1.824 / 1.695 | 6.681 / 5.858 | 0.963 / 0.695 | 4.380 / 2.560 | 504 / 510 | 1.066198s / 1.011877s | 0 / 0 | 16 / 13 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 4 | 1 | 0.314 / 0.294 | 0.426 / 0.323 | 0.401 / 0.341 | 0.754 / 0.393 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 4 | 16 | 0.987 / 0.908 | 3.171 / 3.070 | 1.008 / 0.732 | 4.099 / 2.753 | 494 / 494 | 478.794ms / 440.013ms | 0 / 0 | 18 / 18 |

Sequential calls: local p50 is lower than the relay's in 18 of 20 comparisons and local p95 in 17
of 20; every exception but one p95 cell is in run 1. At 16 callers local p50 is higher than the
relay's in 18 of 20 comparisons (10 of 10 on the default 2 connections, 8 of 10 on 4) and local p95
in 15 of 20 (8 of 10 and 7 of 10). The worst local p95 is 37.0 ms against the relay's 11.8 ms
(unscoped entities search, 2 connections, run 1; 22.3 ms against 4.0 ms in run 2). At 16 callers
every local cell waited on its reader pool; no sequential cell did, and the reference pool (30
open, 10 idle) never waited. Loopback relay, tiny corpus, a loaded host, two runs: this says
nothing about production latency.

Unscoped files search that returns hits acquires a reader connection twice per call, in sequence (search,
then snippet re-read).

Pool sizing: `eshu-hq/eshu-api#720`.

## Not proven

- Production latency and pool waits.
- Whether the library's content search metrics are exported by eshu-api.
- A `rank_cursor` 409 for `order_changed`; only `basis_changed` is driven.
- Query plans, large corpora and any deployed environment.
