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

## What changes

With `ESHU_API_CONTENT_FILES_SEARCH_COMPUTE` or `ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE` on,
the shared-key leg of that route is answered by the pinned coreserve library mux over the content
reader pool (`api/content_search_terminate.go`, `api/content_local.go`). It makes zero core calls,
and a missing piece answers the local 503, never a forward. Off, the default, is the core forward
byte for byte. Scoped tokens, OIDC bearers and session cookies keep relaying; no credential and a
junk cookie keep the dest 401. Subtree spellings (`<route>/x`) answer core's `404 page not found`
on both sides. Rollback is the flag; no data migrates.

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
| Grant sufficiency and per-column necessity; rerank equivalence across embedder values | `TestContentDifferentialLive` (`assertContentRequestNecessity`, `assertContentRerankEquivalence`) |
| Deterministic budget partial, plain and enveloped | `TestContentSearchDegradedLive` |
| Substring indexes not ready: 503 on both sides | `TestContentSearchDegradedLive` |
| `content` or `source_cache` revoked after boot | `TestContentSearchDegradedLive` |
| `rank_cursor` start, resume across the flag, 409 `basis_changed`, unsupported; rerank off | `TestContentSearchRankWalkLive` and the corpus rows |
| Spans, metrics, logs with request-body canaries | `TestContentFlippedTelemetryLive`, `TestContentSearchDegradedLive` |
| Request integers past `int4`: parity, no store-error record, number absent from logs, metrics, spans | `TestContentSearchCursorOverflowLive` |
| No governance-audit row | `TestContentMuxDepsCarryNoResolverOrAudit`; the live row counts are observations only |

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
- The rank walk window is the first 200 lexical rows. A change inside it answers 409; a change past
  it leaves the cursor valid. A cursor minted on one side resumes on the other.
- An unscoped entity cursor with `start_line` beyond `int4` answers 200: the library clamps it to the
  `int32` range before binding (`saturateCursorStartLine`, `internal/query/search/unscoped/entities.go`).
  A files cursor naming `start_line` is 400 before any statement.

## Signals

Each call records the dest lane span, the library `postgres.query` spans and the reader pool store
spans. The pinned library writes its own search lines (`content_search.unscoped_partial` and
`search snippet enrichment degraded to omission`) to `slog.Default`, not to the logger the mux is
built with, and eshu-api calls no `slog.SetDefault`, so they do not reach the logger eshu-api
configures. The canary scan reads `slog.Default` as well as the dest log, metrics and exported
spans.

## Not proven

- Latency and pool waits. `TestContentSearchLatencyTable` (manual, gated on
  `ESHU_CONTENT_LATENCY_PG_DSN`) is the harness; no numbers are recorded yet.
- Whether the library's content search metrics are exported by eshu-api.
- A `rank_cursor` 409 for `order_changed`; only `basis_changed` is driven.
- Query plans, large corpora and any deployed environment.
