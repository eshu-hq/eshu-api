# Content census — proof checklist evidence (#400-#406)

Companion to [`content-census.md`](content-census.md), "Proof checklist". The numbers below are the
checklist boxes in order. Live tests are `TestContent*Live` in `cmd/eshu-api`, run by the
`live-postgres-content` job; the other tests are hermetic.

| Box | State | Evidence |
| --- | --- | --- |
| 1 Flags off, source and builder uncalled | ticked | `TestApplyContentComputeOffReadsOnlyTheFlags`; `TestContentSeamFlagOffIsByteIdentical`; the `./api/` and `./cmd/eshu-api/` suites |
| 2 Zero core hits; store-query spans | ticked | `TestContentFlippedRoutesLive`, `TestContentFlippedTelemetryLive`, both over all seven routes |
| 3 Relayed credentials; local 401 | ticked | `TestContentFlippedRoutesLive` |
| 4 No other path to the library handler | ticked | `TestContentSeamOnlyTheSevenPathsReachTheLibrary`, `TestContentLocalSubtreeAnswersCoreNotFound` |
| 5 Live differential | ticked | `TestContentDifferentialLive`, `TestContentSearchDegradedLive`, `TestContentSearchRankWalkLive` (rank walk, rerank off). The harness drops the `Date` header and zeroes the 32-hex `correlation_id`, as the box now says |
| 6 Grants sufficient; no write; necessity | ticked | `TestContentReaderLive`; `assertContentRequestNecessity` inside `TestContentDifferentialLive` |
| 7 Local 503, never a forward | ticked | unset DSN: `TestContentFlippedRoutesLive`; superuser, read-only primary, missing grant, revoked `EXECUTE` refused at boot: `TestContentReaderLive`; standby is hermetic only (`internal/contentread` pool test); `TestApplyContentComputeReaderMissingLeavesLibraryUnset` |
| 8 Panic carve-out | ticked | `TestContentFilesLinesPanicLive` |
| 9 Line-range edges in the matrix | ticked | `content_corpus_files_lines_test.go`, run by `TestContentDifferentialLive` |
| 10 Newline-terminated panic case | ticked | `TestContentFilesLinesPanicLive` |
| 11 Recovered panic signals; abort after write | ticked | `TestContentLocalContainsLibraryPanicBeforeWrite`, `TestContentLocalAbortsOnLibraryPanicAfterWrite` |
| 12 p50/p95 and pool waits at 2 and 4 | ticked | recorded by hand, no CI lane, each at its own commit: [point reads](content-census-point-read-latency.md), [files and entities](../../../contracts/content-search-files-entities-compute.md#latency), [dockerfile-installs and php-config](../../../contracts/content-search-dockerfile-php-compute.md#latency) |
| 13 No body values in spans, metrics, logs | ticked | Scope: eshu-api's own spans, metrics and logs. `TestContentFlippedTelemetryLive`, whose canaries include a cursor `start_line` past `int4` on dockerfile-installs and php-config; `TestContentOverflowStoreRecordLive` (that cursor's store record is `WARN` with the driver text withheld); `TestContentPointReadOverflowLive` (the point reads); `TestContentSearchCursorOverflowLive` (files and entities search). The former log carve-out ended at coreserve v0.8.2 (eshu-hq/eshu#12068 withholds the driver text): [store-error record](../../../contracts/content-search-dockerfile-php-compute.md#store-error-record-a-cursor-start_line-past-int4) |
| 14 No governance-audit row | ticked | `TestContentMuxDepsCarryNoResolverOrAudit`; live row counts are observations |
| 15 Flag off restores the forward | ticked | `TestContentSeamFlagOffIsByteIdentical`, `TestContentFlippedRoutesLive` |
| 16 Job runs and fails on skip | ticked | `.github/workflows/ci.yml`, job `live-postgres-content`, a `ci-complete` need |

## Point reads proof (PR-2: #404, #403, #401)

Moved verbatim from `content-census.md`; section names it quotes ("Env mirroring", "Panic
containment", "Declared framing delta") are there or where it says.

Live tests in `cmd/eshu-api`, run by `live-postgres-content`. Each per-operation corpus is
`content_corpus_<op>_test.go`, and every row names its expected status.

- Flags off: `TestContentFlippedRoutesLive` sets each flag to `false`. Each row forwards once,
  matches a server with no content wiring byte for byte, and builds no library.
- Flag on with core unreachable: the same test shows every row comes from the library, with zero
  core contact and the same status, headers and body as the forward, `Deprecation: true` and
  `Sunset` asserted on both (framing excepted: see "Declared framing delta" in
  `contracts/content-point-reads-wave.md`). Rollback is the exact inverse of the flag for `/api/v0/`
  with equal `ESHU_API_V0_SUNSET_DATE` only; see the declared delta under "Env mirroring".
- Subtree spellings: the wave registers each twin as a subtree pattern, so `POST <route>/x` and
  `<route>/x/y` reach the local lane. It answers core's standard `404 page not found` (net/http's
  `text/plain` body and `X-Content-Type-Options: nosniff`) without reaching the library, byte for
  byte what the forward relays (framing excepted: see "Declared framing delta" in
  `contracts/content-point-reads-wave.md`) (`TestContentFlippedRoutesLive` subtree subtest,
  `TestContentDifferentialLive` every-flag-on subtest, `TestContentLocalSubtreeAnswersCoreNotFound`
  for every route in the table, search routes included).
- Credentials: scoped token, OIDC bearer and session cookie relay once with core's bytes. No
  credential and a junk cookie get the dest 401 with no core or library contact.
- Unset DSN: the route answers the local 503 with no `Retry-After` and no forward.
- No governance-audit row on the local lane: the guarantee is
  `TestContentMuxDepsCarryNoResolverOrAudit` (the dest mux is built with no audit appender). The
  live counts in `TestContentFlippedRoutesLive` and `TestContentDifferentialLive` are observations
  only: the manifest role holds no `INSERT`, so a wired appender would pass them too.
- Library differential: `TestContentDifferentialLive` covers success, 400 (malformed, empty,
  wrong type, missing field), 404, selector forms (id, padded id, name, slug, the `repo_name`,
  `path` and `local_path` payload keys, the `repository:` and `repo://` canonical prefixes, which
  run no lookup), a `remote_url` selector that does not match (404), a failed selector lookup
  (500, a NUL byte PostgreSQL refuses), 409 ambiguous selector and line ranges. Its shared-key
  subtest checks the library 401 parity on every route. Line ranges cover clamps on both ends, `end_line ==
  start_line - 1`, `start_line >= split count + 1`, `start_line = line_count + 1` inside a
  newline-terminated file, the empty file, the unterminated file and the trailing-slash twin. The
  pinned library mux does not register the twin, so both sides answer it 404. The point reads' 500
  rows are NUL bytes PostgreSQL refuses.
- Envelope negotiation: every corpus row runs twice in the library differential and the flipped
  route proof, plain and with `Accept: application/eshu.envelope+json`. At the pin, 200 and the
  ambiguous-selector 409 answer the envelope; the library's 400, 404 and 500 stay plain whatever
  `Accept` says (the files/lines panic 500 is eshu-api's own writer, which does negotiate). The
  `/api/v1/` alias runs one enveloped row per status.
- Concurrency: `TestContentFlippedRoutesLive` replays every flipped route's rows, plain and
  enveloped, from 16 concurrent callers on the default reader pool under `-race`, matching each
  answer to the forward's.
- Panic carve-out: `TestContentFilesLinesPanicLive` pins that the reference panics on five rows,
  including `start_line = line_count + 1` on the newline-terminated file. On those rows the local
  lane answers the fixed 500 with zero core contact, one counter row, one log line and one span
  error each. Flag off answers the relay's 503.
- Signals: `TestContentFlippedTelemetryLive` checks the lane span per call, the library's exported
  `postgres.query` spans, the reader pool's `content read` store spans (`internal/storespans`,
  recorded through the request context) and the native `local_ok` series. No request-body canary
  value reaches logs, metrics or any span exported while the route served.
- Panic signals in exported spans: the pinned library's own `postgres.query` span ends under the
  panic (see "Panic containment" for the tracer provider setting). `TestContentFilesLinesPanicLive`
  fails on any exception event, panic text or request line value in any span exported while the
  local lane served the panic rows.
- Error-path spans: the library calls `span.RecordError` on store errors. Core's bounded connector
  reduces them to the fixed `postgres store statement failed`. The telemetry proof sends NUL-byte
  canary bodies that take that path and scans every exported span.
  `TestContentOverflowStoreRecordLive` pins the fixed text on the past-`int4` 500 of the
  dockerfile-installs and php-config searches.
- Latency and pool waits: `TestContentPointReadsLatencyTable` results are in [`content-census-point-read-latency.md`](content-census-point-read-latency.md).
