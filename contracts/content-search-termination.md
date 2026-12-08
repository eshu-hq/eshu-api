# W4 Content search relay-leg termination

W4 Content search 4, terminated (Refs `eshu-hq/eshu#9669`, satellite
`eshu-hq/eshu-api#111`). `POST /api/v0/content/files/search`,
`/entities/search`, `/dockerfile-installs/search`, and
`/php-config/search` terminate dest-side inside the W4 wave gate, ahead
of the generic proxy.

## Pin

`ContentSearchReadAdmission v1`, bumped from `v0` (`e504e328a7`,
the verified W4 core HEAD; pins minted at `330828359a`, merge of
`eshu-hq/eshu#10540`) to `v1` at `b0ace498de8c` (core
`eshu-hq/eshu#12314`, recorded in
`contracts/upstream/content-search-read-wire-shapes.txt` and
`contracts/upstream/content_search_read_admission_contract_test.go`;
the original `v0` core pin record in
`contracts/content-search-read-admission.md` stays byte-pinned verbatim
to `$SRC_SHA_W4` / `e504e328a7`). The lane consumes only this narrow
pin: the four routes' bounded reads ride `SearchFiles`,
`SearchEntities`, `SearchFileContent`, `SearchFileContentAnyRepo`,
`SearchFilesUnscoped`, `SearchFilesGrouped`, `SearchFilesUnordered`,
`SearchEntityContent`, `SearchEntityContentAnyRepo`,
`SearchEntitiesUnscoped`, `SearchDockerfileInstallEntities`, and
`SearchPHPConfigEntities` — the exact 12 re-declared methods (adding
`SearchFilesGrouped` for `group_by="repo_id"` and
`SearchFilesUnordered` for `order="unordered"` on
`POST /api/v0/content/files/search` under `#12314`). The lane cites no
other pin, and no other family may cite this pin as coverage. The
grant check (plus the repository selectors), the fixed failure
messages, `QueryProfile`, and the hybrid/semantic rerank stay handler
behavior, not port shape — core judges them on the forwarded call.

## Serving

- Shared-key (`AllScopes`) callers terminate on the native lane:
  the family authorizer (`authorizeContentSearchSharedKey`) runs first,
  then the call crosses the versioned port transport
  (`forwardToCore` on the native lane) with method, path, query,
  body, negotiation headers, and credential intact; core bytes come
  back unmodified. Byte parity with the generic relay is pinned by
  `TestContentSearchTerminatedMatchesRelayByteForByte` across the
  fragment's documented outcomes (200 found and empty, 400
  malformed/validation, 403 grant-denied, 404, fixed-message 500,
  store-unavailable 503, retryable 503 with `Retry-After`, 504
  deadline, unfollowed redirect) in both negotiated shapes, for all
  four routes and every driven body shape (scoped, multi-repo, and
  unscoped file/entity shapes; package and directive/mode shapes).
- Credential classes dest cannot resolve relay explicitly until
  D8-grade parity, and core judges them there:
  - scoped API tokens (`Bearer [REDACTED]`, any non-key bearer),
  - OIDC bearers (`Bearer eyJ...` carrying an OIDC `iss`),
  - browser sessions (`eshu_session` / `__Host-eshu_session`
    cookies). The explicit relay carries the caller's credential,
  method, path, query, and body to the same core route untouched;
  dest invents no 401, 403, 404, or 500 for these classes
  (`TestContentSearchWaveRelayExplicitForUnresolvableIdentities`).
- Credential-less callers — and junk-cookie carriers, per the D2
  follow-up lesson — get the standing dest 401 with zero core
  contact. No public carve-out exists in this lane: the routes stay
  inside RequireAuth, keyless callers keep the 401, and no
  public-registration change rides this lane.

## Local compute (dark, epic eshu-hq/eshu-api#69)

`files/search` and `entities/search` each have a content compute flag
(`ESHU_API_CONTENT_FILES_SEARCH_COMPUTE`,
`ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE`; eshu-hq/eshu-api#405, #402),
off by default. Off is the locally written `503 backend_unavailable`
(post-P8 there is no forward leg: `serveContentSearchTerminated` fails
closed). On, the
shared-key leg of that route no longer reaches core:
`contracts/content-search-files-entities-compute.md` is the record. The
other two search routes ride the same terminated 503 when their flags
are off.

Wire framing (`eshu-hq/eshu-api#716`, post-P8): both flag legs are
single buffered writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's `X-Correlation-ID`, so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. The
small-answer half is pinned over real HTTP/1.1 per route by
`TestContentSearchFlagChangeAltersStatusBodyAndPinsSmallAnswerFraming`
and `TestContentEntityPageSearchesAlterStatusBodyAndPinSmallAnswerFraming`,
and the large-answer half by `TestContentLargeAnswerFramingChunked` and
the exact cutover by `TestContentBoundaryAnswerFramingCutover`.

## D0 / wiring evidence

- `TestContentSearchWaveFrozen`: the wave is exactly the four pinned
  search POSTs; nothing else may enter it silently. The table is a NEW
  wave, never an extension of Wave-2 `contentWave`: the point-read pin
  covers point reads only, and the Wave-2 parity hygiene ban keeps
  search symbols out of the point-read files.
- `TestContentSearchWaveAheadOfRelay` (+ slash spellings): shared-key
  calls file their dispatch on the native lane ahead of the generic
  proxy, with request bodies forwarded intact across scoped,
  multi-repo, unscoped, and selector shapes.
- `TestContentSearchAuthorizerCountersPinned`: one allow judgment on
  the `content` family per terminated call; the deny branch stays
  observable (`TestContentSearchDenyBranchShapePinned` pins its 403
  shape with zero core contact).
- Resilience: dead-core single-attempt 503, pre-cancel and mid-flight
  cancellation without retry, and a 16-caller parallel probe (one
  forward per caller).
- Latency: `BenchmarkContentSearchTerminatedPOST` vs
  `BenchmarkContentSearchRelayPOST` bound the gate + authorizer
  overhead; both legs do one server-side fetch (see
  `docs/content-search-latency.md` for the measured run).
- Spec scope: the routes mount natively and serve natively; mounted
  201 -> 205, served +4, disclosed absences unchanged at 31.

## Spec posture

The four search POSTs mount natively AND serve natively in this lane:
their Decision 5(c) fragment ports entry-shaped. The pinned core file
`go/internal/query/openapi/paths/search/content.go` carries the lane
entries mid-list with separator commas, so the
`openapi/paths/search/content_search.go` subset concatenates without
re-shaping (gated line-verbatim in `scripts/check-parity.sh` at
`$SRC_SHA_V099` / `b0ace498de8c` for `#12314`, originally `$SRC_SHA_W4`);
the point-read entries already shipped with the Wave-2
lane from the same file. No disclosed absence is recorded — the W4
lane is the port lane, not a relay-leg lane like gap-04 Compare or W6a
Code-flow.

The port also vendors the schemas the search entries reference that
the document did not already carry, each line-verbatim from its pinned
core source at the same base: `EntityContentSearchResponse` (from
`go/internal/query/openapi/components_entity_search.go`, with its
`RankWalk` reference), `RankWalk` (from
`go/internal/query/openapi/components_rank_walk.go`), and the
`RankCursorConflict` response (from
`go/internal/query/openapi/components_responses.go`). `FileContent`,
`EntityContent`, and the envelope responses already shipped with
earlier lanes.

## Rollback

Revert-to-relay: remove the `s.registerContentSearchWave(mux)` call in
`routes()` (or the wave/gate/terminate/test files with this
contract), and the four search POSTs return to the generic relay
behind RequireAuth. The served fragment and its three component blocks
leave with the lane (they are the lane's port, not shared surface); no
data migrates, and no other family moves.
