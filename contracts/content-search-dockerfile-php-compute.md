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
  a cursor carried to another query, repeats every corpus row under the
  envelope `Accept` header, and finds no opaque cursor in logs, metrics or
  spans.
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

`TestContentEntityPagesLatencyTable` (manual, gated on
`ESHU_CONTENT_LATENCY_PG_DSN`). No numbers are recorded here: a separate
pass measures on a quiet machine.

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

  `ESHU_QUERY_PROFILE` is unset or `production` on core-api; otherwise every enveloped content answer differs from core's in `truth.profile`.

Proof: `TestContentStoreErrorLogCarveOutLive`.
