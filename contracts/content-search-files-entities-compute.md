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
it). Host: 16-vCPU arm64, go1.26.11, throwaway CI-pinned PostgreSQL 18 on loopback, measured at an
earlier commit of this branch, before later restacks; this leaf's own production code
(`api/content_search_terminate.go`) is unchanged since, but the lower layer's boot code has changed
(the findings and package-registry readers now open before the content reader, and the content
joint check sums fourteen terms), so the binary is not the one measured; the cells were not re-measured. 1-minute load
1.1-1.3, other idle containers up. Two runs: run 1 local lane first, run 2 relay first
(`ESHU_CONTENT_LATENCY_RELAY_FIRST=1`). Each cell is run 1 / run 2: 50 warm-up calls, then 512 timed
calls. Reference pool: 30 open / 10 idle.

```sh
ESHU_CONTENT_LATENCY_PG_DSN=... go test ./cmd/eshu-api/ \
  -run '^TestContentSearchLatencyTable$' -count=1 -v
```

| op | request | max conns | callers | local p50 ms | local p95 ms | relay p50 ms | relay p95 ms | reader WaitCount | reader WaitDuration | ref WaitCount | ref MaxIdleClosed |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 2 | 1 | 0.069 / 0.067 | 0.087 / 0.083 | 0.110 / 0.112 | 0.134 / 0.145 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 2 | 16 | 0.487 / 0.441 | 1.673 / 1.715 | 0.366 / 0.365 | 2.438 / 1.544 | 510 / 507 | 283.029ms / 276.397ms | 0 / 0 | 13 / 13 |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 4 | 1 | 0.067 / 0.067 | 0.085 / 0.081 | 0.107 / 0.111 | 0.140 / 0.137 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 4 | 16 | 0.268 / 0.250 | 0.953 / 0.805 | 0.325 / 0.324 | 1.407 / 1.279 | 496 / 505 | 135.677ms / 124.073ms | 0 / 0 | 12 / 12 |
| files/search | `{"query":"hello"}` | 2 | 1 | 1.016 / 0.998 | 1.131 / 1.084 | 1.032 / 1.017 | 1.167 / 1.130 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"query":"hello"}` | 2 | 16 | 6.868 / 7.080 | 17.374 / 17.309 | 2.594 / 2.554 | 3.811 / 3.958 | 1021 / 1015 | 3.554165s / 3.617673s | 0 / 0 | 6 / 6 |
| files/search | `{"query":"hello"}` | 4 | 1 | 1.004 / 0.998 | 1.123 / 1.108 | 1.010 / 1.010 | 1.153 / 1.124 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"query":"hello"}` | 4 | 16 | 3.876 / 3.962 | 8.828 / 8.537 | 2.486 / 2.516 | 3.707 / 3.960 | 1000 / 1014 | 1.641243s / 1.666087s | 0 / 0 | 6 / 6 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 2 | 1 | 0.311 / 0.311 | 0.363 / 0.336 | 0.356 / 0.344 | 0.410 / 0.394 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 2 | 16 | 1.721 / 1.659 | 6.479 / 6.571 | 0.741 / 0.793 | 2.058 / 2.005 | 505 / 509 | 1.07315s / 1.040451s | 0 / 0 | 15 / 14 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 4 | 1 | 0.305 / 0.310 | 0.332 / 0.333 | 0.348 / 0.348 | 0.381 / 0.397 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 4 | 16 | 0.979 / 0.994 | 3.094 / 3.166 | 0.689 / 0.774 | 2.295 / 2.090 | 503 / 501 | 475.892ms / 480.771ms | 0 / 0 | 16 / 17 |
| entities/search | `{"query":"main"}` | 2 | 1 | 0.971 / 0.999 | 1.068 / 1.135 | 1.009 / 1.001 | 1.134 / 1.115 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"query":"main"}` | 2 | 16 | 5.691 / 5.605 | 20.145 / 19.205 | 2.077 / 2.158 | 3.235 / 3.423 | 505 / 506 | 3.276385s / 3.430552s | 0 / 0 | 6 / 6 |
| entities/search | `{"query":"main"}` | 4 | 1 | 0.960 / 0.964 | 1.090 / 1.082 | 0.997 / 0.993 | 1.134 / 1.081 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"query":"main"}` | 4 | 16 | 3.153 / 3.079 | 9.440 / 10.122 | 2.070 / 2.172 | 3.337 / 3.553 | 497 / 504 | 1.480174s / 1.465265s | 0 / 0 | 6 / 6 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 2 | 1 | 0.296 / 0.297 | 0.329 / 0.339 | 0.344 / 0.360 | 0.372 / 0.409 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 2 | 16 | 1.654 / 1.561 | 6.560 / 6.708 | 0.740 / 0.837 | 2.678 / 2.353 | 510 / 504 | 1.032587s / 1.006118s | 0 / 0 | 22 / 15 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 4 | 1 | 0.297 / 0.299 | 0.324 / 0.332 | 0.335 / 0.352 | 0.361 / 0.383 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 4 | 16 | 0.953 / 0.919 | 2.877 / 3.082 | 0.692 / 0.655 | 2.027 / 1.826 | 501 / 496 | 454.486ms / 454.151ms | 0 / 0 | 15 / 13 |

Sequential calls: local p50 is lower than or equal to the relay's. At 16 callers on the default 2
connections the local lane is slower than the relay on files and entities search (p50 higher in 18
of 20 comparisons across 2 and 4 connections; worst cell p95 20.1 ms against 3.2 ms, unscoped
entities search). The local lane queues on its reader pool; the reference pool (30 open, 10 idle)
never waited. Loopback relay, tiny corpus, two runs: this says nothing about production latency.

Unscoped files search that returns hits acquires a reader connection twice per call, in sequence (search,
then snippet re-read).

Pool sizing: `eshu-hq/eshu-api#720`.

## Not proven

- Production latency and pool waits.
- Whether the library's content search metrics are exported by eshu-api.
- A `rank_cursor` 409 for `order_changed`; only `basis_changed` is driven.
- Query plans, large corpora and any deployed environment.
