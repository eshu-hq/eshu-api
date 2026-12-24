# Content dockerfile-installs and php-config search: local compute (#400, #406)

Proof section of leaf PR-3b (epic `eshu-hq/eshu-api#69`) for
`POST /api/v0/content/dockerfile-installs/search` and
`POST /api/v0/content/php-config/search`. The termination contract of the
two routes stays `contracts/content-search-termination.md`; the design
ruling, read surface, grants and carve-outs are in
`docs/internal/decisions/content-census.md`.

## Switch and rollback

`ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE` and
`ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE`, both off by default. Off runs
the same terminate handler, which since ADR-0002 Phase P8 (`#818`) writes
the local 503 with zero core contact (there is no forward leg). On, the shared-key leg is answered by the
pinned coreserve library mux over the content reader pool
(`api/content_local.go`) with zero core calls, and a missing piece answers
the local 503, never a forward. Foreign-credential and credential-less
callers answer the local 401 at the gate with zero core contact (post-P8
there is no relay leg), unchanged. Rollback for local compute is the flag.

The declared header and framing deltas of
`contracts/content-point-reads-wave.md` ("Local compute (dark, ...)") hold
for these two routes: `/api/v1/` answers carry neither `Deprecation`
nor `Sunset` on any leg — flag-off 503 or flag-on local answer
(`eshu-hq/eshu-api#715`; `api/v1alias.go:19-93` strips both headers
from every `/api/v1/` answer, pinned by the `v1 alias` subtest) — and
since ADR-0002 Phase P8
(`#818`) both the flag-off 503 leg and the flag-on local leg are local
writes with no flush (OFF via `writeError` through `writeJSON`, ON via
the local library lane): the flag-off 503
carries `Content-Length` with no `Transfer-Encoding` for ordinary
requests (it echoes the caller's correlation ID — `X-Correlation-ID`
or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) —
so a very long one pushes it past the buffer into chunked), while the
flag-on answer carries
`Content-Length` at or below 2048 bytes of body as written and
`Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes
status and body, and framing on large answers only.

## Proof

Live tests in `cmd/eshu-api`, run by `live-postgres-content`; corpora in
`content_corpus_dockerfile_installs_test.go` and
`content_corpus_php_config_test.go`, every row with its expected status.

- Flags off, flag on with core unreachable, subtree spellings, `/api/v1/`
  alias, Sunset skew, foreign-credential 401s (no relay leg post-P8), local 401s, unset DSN:
  `TestContentFlippedRoutesLive`.
- Library differential over the manifest role, trailing slash included:
  `TestContentDifferentialLive`.
- dockerfile-installs rows: package trimming, the 256-byte cap (ASCII and
  two-byte runes), spaces and control characters, `limit` -1, 0, 1, 50,
  51, `repo_id` with `repo_ids`, cursor shape, the scope-hash mismatch on
  package and on repository, 404 and 409 selectors, store errors.
- php-config rows: exactly one of `directive` or `mode`, directive and
  mode validation (credential-shaped names included), `limit` -1, 0, 1,
  200, 201, the opaque cursor's 2048-byte cap, encoding, shape and binding
  to the query, 404 and 409 selectors, store errors.
- Paging and negotiation: `TestContentEntityPagesLive` walks
  `next_cursor` to the last page with equal answers on every page, refuses
  a cursor carried to another query, takes a 2048-byte php-config cursor
  and refuses 2049 and 2050 bytes as `cursor too long`, repeats every
  corpus row under the envelope `Accept` header, and finds no opaque
  cursor in logs, metrics or spans.
- Envelope and concurrency: `TestContentFlippedRoutesLive` runs every row
  plain and with the envelope `Accept`. The 200 and the ambiguous 409 come
  back enveloped; the 400, 404 and 500 equal the plain answer. It then
  replays every flipped route's rows, both shapes, from 16 concurrent
  callers on the default reader pool. Neither route has a time budget or a
  partial answer, so no row is excluded.
- Wire framing: `TestContentEntityPageSearchesAlterStatusBodyAndPinSmallAnswerFraming`.
- No governance-audit row: the wiring guarantee is
  `TestContentMuxDepsCarryNoResolverOrAudit`; the live counts are
  observations.
- Signals: `TestContentFlippedTelemetryLive` (lane span, library
  `postgres.query` spans, reader `content read` store spans, `local_ok`
  series, request-body canaries over logs, metrics and spans). The
  canaries include a cursor `start_line` past `int4` on both routes; see
  the store-error record below.
- Panics: no corpus row panics the pinned library on either route.

## Latency

`TestContentEntityPagesLatencyTable` (manual, gated on `ESHU_CONTENT_LATENCY_PG_DSN`; no CI lane
runs it). Measured at commit `de6e267119f7`, before this branch was rebased; no non-test Go
file of this leaf has changed since (its non-test Go patch is identical), and `main` gained the
files and entities search flip underneath it. The cells were not re-measured. Host: 16-vCPU
arm64, go1.26.11, throwaway CI-pinned PostgreSQL 18 on loopback, other idle containers up.
1-minute load 3.0 at the start of both runs and 2.9 at the end of the second (5-minute load 4.9-5.0),
with no other test binary running when either started. Two runs: run 1 local lane first, run 2
relay first (`ESHU_CONTENT_LATENCY_RELAY_FIRST=1`). Each cell is run 1 / run 2: 50 warm-up calls,
then 512 timed calls. Reference pool: 30 open / 10 idle.

```sh
ESHU_CONTENT_LATENCY_PG_DSN=... go test ./cmd/eshu-api/ \
  -run '^TestContentEntityPagesLatencyTable$' -count=1 -v
```

| op | max conns | callers | local p50 ms | local p95 ms | relay p50 ms | relay p95 ms | reader WaitCount | reader WaitDuration | ref WaitCount | ref MaxIdleClosed |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| dockerfile-installs/search | 2 | 1 | 0.063 / 0.062 | 0.078 / 0.076 | 0.106 / 0.108 | 0.142 / 0.150 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| dockerfile-installs/search | 2 | 16 | 0.381 / 0.401 | 1.486 / 1.560 | 0.273 / 0.281 | 1.874 / 1.347 | 509 / 508 | 239.385ms / 246.954ms | 0 / 0 | 9 / 10 |
| dockerfile-installs/search | 4 | 1 | 0.063 / 0.063 | 0.080 / 0.077 | 0.107 / 0.104 | 0.133 / 0.128 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| dockerfile-installs/search | 4 | 16 | 0.293 / 0.255 | 0.942 / 0.867 | 0.309 / 0.340 | 1.263 / 1.174 | 504 / 492 | 138.879ms / 124.532ms | 0 / 0 | 10 / 10 |
| php-config/search | 2 | 1 | 0.058 / 0.058 | 0.071 / 0.072 | 0.101 / 0.100 | 0.129 / 0.126 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| php-config/search | 2 | 16 | 0.407 / 0.383 | 1.459 / 1.424 | 0.321 / 0.306 | 1.399 / 1.819 | 510 / 502 | 241.983ms / 234.825ms | 0 / 0 | 10 / 10 |
| php-config/search | 4 | 1 | 0.061 / 0.059 | 0.074 / 0.069 | 0.102 / 0.103 | 0.138 / 0.128 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| php-config/search | 4 | 16 | 0.246 / 0.253 | 0.899 / 0.834 | 0.303 / 0.305 | 1.496 / 1.375 | 491 / 492 | 129.503ms / 123.501ms | 0 / 0 | 11 / 11 |

Sequential calls: local p50 and p95 are lower than the relay's on both routes at 2 and 4
connections. At 16 callers on 4 connections local p50 and p95 are also lower on both routes. At 16
callers on the default 2 connections the relay's p50 is lower than the local lane's on both routes
in both runs above, and the p95 order differs between runs. That p50 order is not stable: an earlier
relay-first run at the same commit (1-minute load 1.9), left out of the table with its pair because
the other run of that pair overlapped another test binary, had the relay higher there (p50 0.518
against 0.420 ms and 0.557 against 0.409 ms). The local lane queues on its reader pool at 16
callers; the reference pool (30 open, 10 idle) never waited. Loopback relay, tiny corpus: this says
nothing about production latency.

Pool sizing: `eshu-hq/eshu-api#720`.

## Live enablement

Neither flag goes on in any environment until both conditions below hold,
and until the ruled condition in the store-error section below is met.

- **Core profile.** `ESHU_QUERY_PROFILE` is unset or `production` on
  core-api; otherwise every enveloped content answer differs from core's
  in `truth.profile`.
- **Latency and pool.** Before any content flag goes on live, record on
  #69 the chosen `ESHU_API_CONTENT_READ_MAX_CONNS` with pool-budget
  arithmetic showing it fits after the read-only re-census, and a harness
  run at that ceiling, at expected peak concurrent content callers per
  replica, on a representative corpus, giving local and relay p50/p95 and
  reader `WaitCount`/`WaitDuration` per operation
  ([ruling](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7406221563)).

## Store-error record: a cursor `start_line` past `int4`

This was a declared log carve-out at coreserve v0.8.1 and earlier. It
ended with the coreserve v0.8.2 pin (parent `96d23482bb2d`, which
contains the eshu-hq/eshu#12068 fix for
[eshu-hq/eshu#12063](https://github.com/eshu-hq/eshu/issues/12063)), and
its section and its test, `TestContentStoreErrorLogCarveOutLive`, were
removed in that bump.

- **Trigger.** A cursor `start_line` larger than 2147483647 on either
  route (the dockerfile-installs cursor object, or the decoded php-config
  cursor). pgx refuses to encode the argument, before PostgreSQL sees it.
  Status, headers and body equal the forward's: a fixed 500 on both
  sides (`TestContentOverflowStoreRecordLive`).
- **eshu-api, flag on.** The pinned bounded connector still writes one
  `postgres.store.error` record, now at `WARN` (a statement that fails
  client-side), and its `postgres_store.error` withholds the driver
  text: `driver error text withheld; types=...`. On eshu-api the number
  reaches no dest log line, metric or exported span.
- **core-api, the forward.** At the pin core-api's content pool is not
  bounded (`cmd/core-api/main.go` opens `OpenPostgres`), so core holds
  the number in its `postgres.query` span exception event on the forward
  and eshu-api writes no store record.
- **Proof.** Both routes' telemetry canaries carry that cursor, so
  `TestContentFlippedTelemetryLive` fails if the number reaches any dest
  log line, metric or exported span. At the v0.8.1 parent it fails on both
  routes (`logs carry the request-body value "424242"`); at v0.8.2 it
  passes. `TestContentOverflowStoreRecordLive` pins the record itself:
  exactly one `postgres.store.error` per request, `WARN`, empty
  SQLSTATE, text starting `driver error text withheld; types=`. At the
  v0.8.1 parent it fails on both routes (level `ERROR`, the number in
  the text). It also fails if the 500 body carries the number or a
  string value of the request, or if a span `exception.message` in the
  call's window is not the connector's fixed `postgres store statement
  failed` (the handler may prefix it). It fails too if the forward
  writes a store record on eshu-api, or if no `postgres.query` exception
  event of the harness reference, which stands for core-api, holds the
  number.
  `TestContentPointReadOverflowLive` is the proof for the point reads
  below.
- **Point reads.** `files/lines` (`start_line` and `end_line` past `int4`,
  answering `200` with at least one `postgres.query` span) plus `files/read`
  and `entities/read` (which reject unknown `start_line`/`end_line` fields
  pre-SQL with `400` under `v0.9.7` / `eshu#12278` strict JSON decoding and
  emit zero `postgres.query` spans) write no store record, and the number
  reaches no dest log line, `slog.Default` line, metric or span.
- **Live enablement.** Binding
  [eshu-api#69 ruling](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7403888736),
  verbatim:

  > No content search flag (`ESHU_API_CONTENT_FILES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE`, `ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE`) is turned on in any environment until eshu-api `main` pins a `go/coreserve` tag whose parent contains the eshu-hq/eshu#12063 fix, the log carve-out section and its test are removed in that bump, and the deployed build's boot probe answers compatible against the target database's migration ledger. Until then a shared-key caller can write `ERROR` records that quote a cursor integer.

  This bump pins the `go/coreserve/v0.8.2` tag (eshu-hq/eshu
  d798d26acc), whose parent contains the fix, and removes the section
  and its test. Once it is on eshu-api `main`, the open part is the
  deployed build's boot probe answering compatible against the target
  database's ledger (446 migrations at this pin).
