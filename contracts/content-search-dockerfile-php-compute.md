# Content dockerfile-installs and php-config search: local compute (#400, #406)

Proof section of leaf PR-3b (epic `eshu-hq/eshu-api#69`) for
`POST /api/v0/content/dockerfile-installs/search` and
`POST /api/v0/content/php-config/search`. The termination contract of the
two routes stays `contracts/content-search-termination.md`; the design
ruling, read surface, grants and carve-outs are in
`docs/decisions/content-census.md`.

## Switch and rollback

`ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE` and
`ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE`, both off by default. Off is
the forward, byte for byte. On, the shared-key leg is answered by the
pinned coreserve library mux over the content reader pool
(`api/content_local.go`) with zero core calls, and a missing piece answers
the local 503, never a forward. The relay legs and the dest 401 do not
change. Rollback for local compute is the flag.

The declared header and framing deltas of
`contracts/content-point-reads-wave.md` ("Local compute (dark, ...)") hold
for these two routes: `/api/v1/` callers lose `Deprecation` and `Sunset`
with a flag on (`eshu-hq/eshu-api#715`), and `Content-Length` and
`Transfer-Encoding` differ.

## Proof

Live tests in `cmd/eshu-api`, run by `live-postgres-content`; corpora in
`content_corpus_dockerfile_installs_test.go` and
`content_corpus_php_config_test.go`, every row with its expected status.

- Flags off, flag on with core unreachable, subtree spellings, `/api/v1/`
  alias, Sunset skew, relayed credentials, local 401s, unset DSN:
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
- Wire framing: `TestContentEntityPageSearchesAlterOnlyFraming`.
- No governance-audit row: the wiring guarantee is
  `TestContentMuxDepsCarryNoResolverOrAudit`; the live counts are
  observations.
- Signals: `TestContentFlippedTelemetryLive` (lane span, library
  `postgres.query` spans, reader `content read` store spans, `local_ok`
  series, request-body canaries over logs, metrics and spans). The one
  exception is the log carve-out below.
- Panics: no corpus row panics the pinned library on either route.

## Latency

`TestContentEntityPagesLatencyTable` (manual, gated on `ESHU_CONTENT_LATENCY_PG_DSN`; no CI lane
runs it). Host: 16-vCPU arm64, go1.26.11, throwaway CI-pinned PostgreSQL 18 on loopback, measured at
an earlier commit of this branch, before later restacks; this leaf's own production code
(`api/content_search_terminate.go`) is unchanged since, but the lower layer's boot code has changed
(the findings and package-registry readers now open before the content reader, and the content
joint check sums fourteen terms), so the binary is not the one measured; the cells were not re-measured. 1-minute load
2.3-2.8, other idle containers up. Two runs: run 1 local lane first, run 2 relay first
(`ESHU_CONTENT_LATENCY_RELAY_FIRST=1`). Each cell is run 1 / run 2: 50 warm-up calls, then 512 timed
calls. Reference pool: 30 open / 10 idle.

```sh
ESHU_CONTENT_LATENCY_PG_DSN=... go test ./cmd/eshu-api/ \
  -run '^TestContentEntityPagesLatencyTable$' -count=1 -v
```

| op | max conns | callers | local p50 ms | local p95 ms | relay p50 ms | relay p95 ms | reader WaitCount | reader WaitDuration | ref WaitCount | ref MaxIdleClosed |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| dockerfile-installs/search | 2 | 1 | 0.064 / 0.062 | 0.082 / 0.077 | 0.109 / 0.108 | 0.144 / 0.141 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| dockerfile-installs/search | 2 | 16 | 0.416 / 0.393 | 1.453 / 1.603 | 0.266 / 0.311 | 1.748 / 1.399 | 510 / 508 | 251.126ms / 255.246ms | 0 / 0 | 12 / 13 |
| dockerfile-installs/search | 4 | 1 | 0.063 / 0.064 | 0.077 / 0.078 | 0.108 / 0.106 | 0.140 / 0.128 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| dockerfile-installs/search | 4 | 16 | 0.242 / 0.272 | 0.895 / 0.978 | 0.293 / 0.297 | 1.099 / 1.340 | 501 / 497 | 128.994ms / 139.376ms | 0 / 0 | 10 / 12 |
| php-config/search | 2 | 1 | 0.060 / 0.060 | 0.074 / 0.077 | 0.103 / 0.106 | 0.133 / 0.131 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| php-config/search | 2 | 16 | 0.400 / 0.424 | 1.486 / 1.380 | 0.293 / 0.230 | 1.139 / 0.689 | 499 / 509 | 242.034ms / 239.649ms | 0 / 0 | 12 / 6 |
| php-config/search | 4 | 1 | 0.061 / 0.060 | 0.080 / 0.076 | 0.104 / 0.102 | 0.131 / 0.128 | 0 / 0 | 0s / 0s | 0 / 0 | 0 / 0 |
| php-config/search | 4 | 16 | 0.266 / 0.247 | 0.850 / 0.822 | 0.345 / 0.305 | 1.465 / 1.583 | 500 / 497 | 129.809ms / 123.586ms | 0 / 0 | 12 / 11 |

Sequential calls: local p50 is lower than the relay's on both routes at 2 and 4 connections. At 16
callers on the default 2 connections the relay's p50 is lower than the local lane's on both routes;
at 4 connections local p50 and p95 are lower on both. The local lane queues on its reader pool; the
reference pool (30 open, 10 idle) never waited. Loopback relay, tiny corpus, two runs: this says
nothing about production latency.

Pool sizing: `eshu-hq/eshu-api#720`.

## Live enablement

Neither flag goes on in any environment until both conditions below hold.
They outlive the log carve-out: its own live-enablement block below is a
further condition that ends with that section.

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

## Log carve-out: a cursor `start_line` past `int4`

Declared difference on the flag, logs only. Status, headers and body equal
the forward's: a fixed 500 on both sides.

- **Trigger.** A cursor `start_line` larger than 2147483647 on either
  route (the dockerfile-installs cursor object, or the decoded php-config
  cursor). pgx refuses to encode the argument, before PostgreSQL sees it.
- **eshu-api, flag on.** The pinned bounded connector
  (`coreserve.NewBoundedConnector`) writes one `postgres.store.error`
  record at level `ERROR`, with an empty `postgres_store.sqlstate`, whose
  `postgres_store.error` is the driver text and quotes the number. With no
  SQLSTATE the connector cannot demote it to `WARN`, so a shared-key
  caller can write `ERROR` records at will.
- **core-api, the forward.** At the pin core-api's content pool is not
  bounded (`cmd/core-api/main.go` opens `OpenPostgres`), so core holds the
  same number in its `postgres.query` span exception event and writes no
  store record.
- **Bounds.** Only that integer is exposed. It appears in no other log
  attribute or record, no metric and no exported span of eshu-api; span
  error texts are the connector's `postgres store statement failed`; no
  string value of the request reaches any of them.
- **Point reads.** `files/read`, `files/lines` (`start_line` and
  `end_line` past `int4`) and `entities/read` do not share it: none passes
  a request integer to SQL.
- **End.** An upstream fix, outside this repository:
  [eshu-hq/eshu#12063](https://github.com/eshu-hq/eshu/issues/12063). The
  proof asserts the number IS in the record, so the pin bump that scrubs it
  turns the test red and this section goes with it.
- **Live enablement.** Binding
  [eshu-api#69 ruling](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7403888736),
  verbatim; the fix is
  [eshu-hq/eshu#12063](https://github.com/eshu-hq/eshu/issues/12063):

  > No content search flag (`ESHU_API_CONTENT_FILES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE`, `ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE`) is turned on in any environment until eshu-api `main` pins a `go/coreserve` tag whose parent contains the eshu-hq/eshu#12063 fix, the log carve-out section and its test are removed in that bump, and the deployed build's boot probe answers compatible against the target database's migration ledger. Until then a shared-key caller can write `ERROR` records that quote a cursor integer.

Proof: `TestContentStoreErrorLogCarveOutLive`.
