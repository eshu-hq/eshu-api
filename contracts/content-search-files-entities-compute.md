# Content files and entities search local compute (dark)

Proof section for `eshu-hq/eshu-api#405` (`POST /api/v0/content/files/search`) and `#402`
(`POST /api/v0/content/entities/search`), epic `#69`. Design record and proof checklist:
`docs/internal/decisions/content-census.md`. Relay contract: `contracts/content-search-termination.md`.

Status: merged dark with proof; live enablement blocked.

No log-only carve-out: a request integer past `int4`, cursor `start_line` included, writes no
`postgres.store.error` record on either route (`TestContentSearchCursorOverflowLive`).

## Live enablement

Ruled condition for all four content search flags, verbatim from
<https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7403888736>:

> No content search flag (`ESHU_API_CONTENT_FILES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE`, `ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE`) is turned on in any environment until eshu-api `main` pins a `go/coreserve` tag whose parent contains the eshu-hq/eshu#12063 fix, the log carve-out section and its test are removed in that bump, and the deployed build's boot probe answers compatible against the target database's migration ledger. Until then a shared-key caller can write `ERROR` records that quote a cursor integer.

Status at coreserve v0.8.2: the pin and removal parts of that ruling are met. `go.mod` pins the
`go/coreserve/v0.8.2` tag, whose parent `96d23482bb2d` contains the eshu-hq/eshu#12063 fix, and
this bump removes the log carve-out section and its test. Once the bump is on eshu-api `main`,
only the deployed build's boot probe answering compatible against the target database's migration
ledger remains. The conditions below are separate and still apply.

Upstream defect, fixed at that parent: <https://github.com/eshu-hq/eshu/issues/12063>. These two
routes emit no such record at the current pin; the condition applies to their flags all the same.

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
and a missing piece answers the local 503, never a forward. Off, the default, runs the same
terminate handler, which since ADR-0002 Phase P8 (`#818`) writes the local 503 with zero core
contact (there is no core forward). Scoped tokens, OIDC bearers and session cookies answer the local 401 at
`contentSearchReadGate` with zero core contact (post-P8 there is no relay leg); no credential and a
junk cookie keep the dest 401. Subtree spellings (`<route>/x`) answer the reference
`404 page not found` on the ON leg with zero core or library contact
(`assertContentSubtreeParity`, `TestContentLocalSubtreeAnswersCoreNotFound`);
bare and OFF stay the local 503. Rollback is the flag; no data migrates.

The content reader pool opens only with a content flag on, a valid local embedder value, a blank or
`production` `ESHU_QUERY_PROFILE`, a shared key and a set `ESHU_API_CONTENT_READ_DSN`; the library
mux is built only after the boot probe reports the role compatible. With a content flag on, an
invalid embedder value or an `ESHU_QUERY_PROFILE` in eshu-api's environment that is neither blank
nor `production` refuses boot. With no shared key every content route answers 401. With a non-empty
`ESHU_SEMANTIC_PROVIDER_PROFILES_JSON` and the embedder unset or blank, a flipped ON route here
answers the local 503. The pool is the fourteenth of twenty-two primary-line terms (14-term prefix 55; 15-term prefix 57 with semantic search; 16-term prefix 59 with work-item evidence; 17-term prefix 61 with service-catalog; 18-term prefix 63 with Wave 2's manifest reader; 19-term prefix 65 with Wave 2's correlations reader; 20-term prefix 67 with Wave 2's incident reader; 21-term prefix 69 with the codeowners reader; full 22-term demand 71 with the compare reader against
`poolbudget.PrimaryPerReplicaShare()`, 124 under the 2026-12-05 ops-qa re-census, 53 spare, 894 of 1000 on 1+1 replicas, 965 of 1000 on 2+1 replicas).

The declared header delta (`Sunset`, `/api/v1/`) and framing delta
(`Content-Length`/`Transfer-Encoding`) in `contracts/content-point-reads-wave.md` apply to these
two routes unchanged: since ADR-0002 Phase P8 (`#818`) both the flag-off
503 leg and the flag-on local leg are local writes with no flush (OFF
via `writeError` through `writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length`
with no `Transfer-Encoding` for ordinary requests (it echoes the caller's
correlation ID — `X-Correlation-ID` or `X-Request-ID`,
whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one
pushes it past the buffer into chunked); the flag-on answer carries `Content-Length` at or below 2048
bytes of body as written and `Transfer-Encoding: chunked` above 2048
bytes — so a flag change changes status and body, and framing on large
answers only.
`TestContentSearchFlagChangeAltersStatusBodyAndPinsSmallAnswerFraming` pins the framing delta for
both, served and subtree rows.

## Proof

Live tests are in `cmd/eshu-api` and run in the `live-postgres-content` job. "Both sides" means
flag off (the locally written 503 with zero core contact, post-P8) and flag on with the core
origin unreachable.

| Checklist item | Where it is proved |
| --- | --- |
| Flags off; flag on with zero core hits; foreign-credential 401s (no relay leg post-P8); other 401s; unset DSN; subtree; `/api/v1/` and `Sunset` skew | `TestContentFlippedRoutesLive`, over the corpus rows of both routes |
| No other path reaches the library handler | `TestContentSeamFlippedRoutesOnly`, `TestContentLocalSubtreeAnswersCoreNotFound` |
| Library differential: success, 400, 404, 409, 500, selectors, repository sets, limit, offset, cursor, truncation, trailing slash | `TestContentDifferentialLive` with `content_corpus_files_search_test.go` and `content_corpus_entities_search_test.go` |
| Every row again with the envelope `Accept`: 200, the ambiguous 409 and `rank_cursor` 400s enveloped, every other status the plain bytes | `TestContentDifferentialLive`, `TestContentFlippedRoutesLive` (`content_envelope_live_test.go`) |
| 16 concurrent callers on the default pool, under `-race`, get the in-process lane's answers (the subtest keeps its pre-P8 name `get the forward's answers`; post-P8 both sides are local) (allowance below) | `TestContentFlippedRoutesLive` (`content_flipped_burst_live_test.go`) |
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
unscoped 200 rows, logs how many it saw, and still requires each row to match the in-process
reference lane at least once ("the forward" in the test's pre-P8 language; post-P8 both lanes
are local). A partial counts only if it says `truncated`, its rows are an ordered prefix of the
reference lane's page (a row may lack its snippet; the files route encodes zero rows as `null`)
and, when enveloped, its truth level is `partial` (`content_flipped_burst_budget_test.go`).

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
`postgres store statement failed`, and the failure detail goes to the `postgres.store.error` record
on the logger eshu-api configures. For a server error outside SQLSTATE class 22, such as a revoked
column, that record carries the server's severity, message and SQLSTATE. At coreserve v0.8.2 it
withholds driver text for a class 22 error and for a failure that is neither a server nor a connect
error (see the store-error record section in
`contracts/content-search-dockerfile-php-compute.md`).

core-api writes the same lines to its default logger, but at this pin it opens its pool with
`runtime.OpenPostgres`, which does not bound errors, so its snippet line carries the raw driver
text. Whether that text can quote a request value is not proven.

Collect stderr and match these lines by message. Upstream:
<https://github.com/eshu-hq/eshu/issues/12069>; it names the first and third rows only, and the
fourth calls `slog.Default` directly, so passing the mux logger down would not move it.
`TestContentSearchDefaultLoggerLive` pins the four rows and, for a revoked `content` column, the
`postgres.store.error` record's SQLSTATE `42501` and server text.

## Signals

Each call records the dest lane span, the library `postgres.query` spans and the reader pool store
spans. Some library search lines go to `slog.Default` instead (see Default-logger lines). The
canary scan reads `slog.Default` as well as the dest log, metrics and exported spans.

## Latency

`TestContentSearchLatencyTable` (manual, gated on `ESHU_CONTENT_LATENCY_PG_DSN`; no CI lane runs
it). Measured at commit `c710beb02f50ffbc14f9a11232bd849a3a377e93`. Host: 16-vCPU arm64,
go1.26.11, throwaway CI-pinned PostgreSQL 18.7 on loopback, other idle containers up. 1-minute load
2.0 to 1.9 during run 1 and 1.9 during run 2. Two runs: run 1 local lane first, run 2 relay first
(`ESHU_CONTENT_LATENCY_RELAY_FIRST=1`). Each cell is run 1 / run 2: 50 warm-up calls, then 512 timed
calls. Reference pool: 30 open / 10 idle.

```sh
ESHU_CONTENT_LATENCY_PG_DSN=... go test ./cmd/eshu-api/ \
  -run '^TestContentSearchLatencyTable$' -count=1 -v
```

| op | request | max conns | callers | local p50 ms | local p95 ms | relay p50 ms | relay p95 ms | reader WaitCount | reader WaitDuration | ref WaitCount | ref MaxIdleClosed |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 2 | 1 | 0.070 / 0.067 | 0.086 / 0.082 | 0.111 / 0.112 | 0.153 / 0.159 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 2 | 16 | 0.448 / 0.410 | 1.873 / 1.679 | 0.326 / 0.278 | 1.089 / 0.894 | 508 / 507 | 285.622ms / 262.143ms | 0 / 0 | 11 / 11 |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 4 | 1 | 0.068 / 0.068 | 0.087 / 0.084 | 0.106 / 0.108 | 0.128 / 0.133 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"repo_id":"repo-alpha","query":"hello"}` | 4 | 16 | 0.294 / 0.274 | 1.011 / 0.938 | 0.310 / 0.325 | 1.274 / 1.376 | 504 / 497 | 150.086ms / 135.61ms | 0 / 0 | 12 / 10 |
| files/search | `{"query":"hello"}` | 2 | 1 | 1.008 / 1.016 | 1.088 / 1.107 | 1.035 / 1.022 | 1.132 / 1.109 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"query":"hello"}` | 2 | 16 | 7.075 / 6.839 | 18.466 / 17.209 | 2.698 / 2.519 | 3.877 / 3.936 | 1021 / 1019 | 3.73857s / 3.414626s | 0 / 0 | 6 / 6 |
| files/search | `{"query":"hello"}` | 4 | 1 | 1.010 / 1.014 | 1.117 / 1.106 | 1.040 / 1.041 | 1.171 / 1.167 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| files/search | `{"query":"hello"}` | 4 | 16 | 3.724 / 3.918 | 8.858 / 8.994 | 2.303 / 2.472 | 3.477 / 3.415 | 1007 / 1007 | 1.595956s / 1.677312s | 0 / 0 | 6 / 6 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 2 | 1 | 0.307 / 0.304 | 0.337 / 0.326 | 0.340 / 0.349 | 0.376 / 0.392 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 2 | 16 | 1.682 / 1.842 | 6.451 / 6.511 | 0.774 / 0.701 | 1.998 / 2.421 | 510 / 508 | 1.043956s / 1.079544s | 0 / 0 | 16 / 15 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 4 | 1 | 0.311 / 0.312 | 0.342 / 0.344 | 0.353 / 0.353 | 0.455 / 0.387 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"main"}` | 4 | 16 | 0.984 / 1.029 | 3.160 / 3.010 | 0.751 / 0.769 | 1.759 / 2.472 | 504 / 494 | 480.605ms / 493.593ms | 0 / 0 | 15 / 20 |
| entities/search | `{"query":"main"}` | 2 | 1 | 0.978 / 0.981 | 1.049 / 1.058 | 1.012 / 1.049 | 1.078 / 1.147 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"query":"main"}` | 2 | 16 | 5.896 / 5.766 | 20.312 / 20.824 | 2.147 / 2.165 | 3.676 / 3.384 | 507 / 508 | 3.485882s / 3.362078s | 0 / 0 | 6 / 6 |
| entities/search | `{"query":"main"}` | 4 | 1 | 0.980 / 0.985 | 1.037 / 1.068 | 1.014 / 1.008 | 1.105 / 1.104 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"query":"main"}` | 4 | 16 | 3.158 / 3.269 | 10.180 / 10.641 | 2.157 / 2.121 | 3.377 / 3.347 | 506 / 504 | 1.528945s / 1.577752s | 0 / 0 | 6 / 6 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 2 | 1 | 0.293 / 0.293 | 0.316 / 0.315 | 0.344 / 0.353 | 0.378 / 0.379 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 2 | 16 | 1.709 / 1.551 | 5.688 / 6.410 | 0.621 / 0.735 | 1.722 / 1.920 | 507 / 507 | 997.534ms / 1.021976s | 0 / 0 | 16 / 14 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 4 | 1 | 0.295 / 0.294 | 0.328 / 0.316 | 0.336 / 0.344 | 0.370 / 0.374 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| entities/search | `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}` | 4 | 16 | 0.878 / 0.928 | 2.940 / 2.977 | 0.663 / 0.688 | 1.616 / 1.647 | 500 / 489 | 437.696ms / 452.849ms | 0 / 0 | 11 / 11 |

Sequential calls: local p50 and p95 are lower than the relay's in all 20 comparisons of each. At 16
callers local p50 and p95 are each higher than the relay's in 18 of 20 comparisons (10 of 10 on the
default 2 connections, 8 of 10 on 4); the two exceptions of each are the repository-filtered files
search on 4 connections. The worst local p95 is 20.8 ms against the relay's 3.4 ms (unscoped
entities search, 2 connections, run 2; 20.3 ms against 3.7 ms in run 1). At 16 callers every local
cell waited on its reader pool; no sequential cell did, and the reference pool (30 open, 10 idle)
never waited. Loopback relay, tiny corpus, two runs: this says nothing about production latency.

Unscoped files search that returns hits acquires a reader connection twice per call, in sequence (search,
then snippet re-read).

Pool sizing: `eshu-hq/eshu-api#720`.

## Not proven

- Production latency and pool waits.
- Whether the library's content search metrics are exported by eshu-api.
- A `rank_cursor` 409 for `order_changed`; only `basis_changed` is driven.
- Query plans, large corpora and any deployed environment.
