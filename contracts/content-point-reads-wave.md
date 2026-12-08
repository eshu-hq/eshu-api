# Wave-2 Content point reads termination contract

Versioned read-termination record for the Wave-2 Content wave (Refs
`eshu-hq/eshu#9669`, D13 tracker `eshu-hq/eshu#10491`, satellite
`eshu-hq/eshu-api#72`). This lane terminates exactly the 3 Content
point-read POSTs natively against the D0-proven terminated transport:
dest owns the route (caller gate, family authorizer, response mapping).
Pre-P8 dest called the versioned core read API as its port transport
and authz stayed atomic core-side; since ADR-0002 Phase P8 (`#818`)
there is no forwarding transport — shared-key legs answer the locally
written 503 (or the flag-on local lane) and foreign or credential-less
callers answer the local 401 at the gate, all with zero core contact.
Dest holds no table or queue handle.

Scope source: the ContentPointReadAdmission v0 pin
(`contracts/content-point-read-admission.md` at core `c987f73`, merge of
`eshu-hq/eshu#10504`): the bounded single-file content lookup, the
bounded single-file line-range slice (clamping and empty-range edges
included), and the bounded single-entity lookup by entity id behind
the content point routes.

Transport pins:

- `ContentPointReadAdmission v0`
  (`contracts/upstream/content_point_read_admission_contract_test.go`
  at the Wave-2 merge SHA, plus the
  `contracts/upstream/content-point-read-wire-shapes.txt` excerpt)
  covers all 3 wave rows — every row admits through its re-declared
  port method: `POST /api/v0/content/files/read` through
  `GetFileContent`, `POST /api/v0/content/files/lines` through
  `GetFileLines`, `POST /api/v0/content/entities/read` through
  `GetEntityContent`.

The minting rule forbids inventing pins beyond it: the list legs
(`ListRepoFiles`, `ListRepoEntities`, twins) and the scoped-entity
leg (`GetEntityContentInRepositories`) stay explicitly out per the pin
record and keep their own standing as disclosed per route below. The
search legs (`SearchFileContent`, `SearchEntityContent`, twins) were
out of this pin and relayed until the W4 lane terminated them under
their own pin (`ContentSearchReadAdmission v0`,
`contracts/content-search-termination.md`,
satellite eshu-hq/eshu-api#111) — they are not claimed here.

## Content

What this lane proves per the D-wave ruling is the required proof
list: explicit routes ahead of relay, byte-identical fragments under
`scripts/check-parity.sh`, authorizer + deny-shape tests with the
scope-honesty label, byte-parity dispatch/conformance tests
terminated-vs-terminated against the ON-library differential (including the
line-range slicing-edge bodies the pin shape requires), the no-core-import
check, extended `viaNative`/`viaRelay` telemetry, the satellite latency
evidence (terminated-vs-terminated ratios — no same-shape relay baseline
survives: the baseline was the file-search proxy route until the W4 lane
terminated it, then the wave-mounted impact change-surface POST via
foreign-bearer explicit relay (`BenchmarkContentRelayRead` (pre-P8 name),
pinned by `TestContentRelayLegStaysRelayed` (pre-P8 name) — change-surface has since
terminated natively in the impact lane's Wave-3, so the shared-key
shape runs terminated-vs-terminated —
`docs/content-latency.md`), and this
contract section with rollback.

## Production binding

Pre-P8 design record (preserved for the D-wave ruling diff): since
ADR-0002 Phase P8 (`#818`) there is no forwarding edge — every leg
answers locally (shared-key unflagged POSTs the local 503, flag-on
POSTs the local library answer, foreign and credential-less callers
the local 401 at the gate), so the streaming/forwarding verbs below
describe history, not live legs.

- Transport: the existing versioned core HTTP read API
  (`CoreReadContractsVersion v0`), bounded client (30s, no redirect,
  no retry; no dest-side byte budget — pre-P8 `forwardToCore`
  streamed the body unbounded; the transport no longer exists),
  forwarded credential and negotiation headers,
  guaranteed correlation ID, fail-closed local 503 (permanent, never
  `Retry-After`) when the lane is unmounted.
- Envelope negotiation (eshu-hq/eshu-api#66): success shape stays
  core-owned. Pre-P8 the edge forwarded the caller `Accept` verbatim
  and relayed the core bytes verbatim — it never wrapped a flat core
  answer into `{data, truth}`. Dest-synthesized errors stay
  envelope-aware via `writeError`.
- Trust model: dest's only constructible identity is the shared key,
  which core maps to AllScopes. The dest authorizer allows it; pre-P8
  core re-judged every forwarded call as backstop (tenant scope,
  permission catalog, governance mode). Dest adds no handler
  validation and emits no audit: request/response semantics stay
  core-owned. Scoped tokens receive only granted repositories per the
  pin fragments; an ungranted selector is core's not-found. Post-P8
  the dest gate answers those classes with the local 401 instead of
  relaying them for core judgment.
- Reads emit no governance audit events on either path: the in-tree
  content handlers gate on the repository grant but never append, so
  there is no audit write to keep atomic; idempotency is the POST
  repeat check in the conformance matrix.

## Local compute (dark, epic eshu-hq/eshu-api#69)

Each of the 3 routes also has a content compute flag
(`ESHU_API_CONTENT_FILES_READ_COMPUTE`, `ESHU_API_CONTENT_FILES_LINES_COMPUTE`,
`ESHU_API_CONTENT_ENTITIES_READ_COMPUTE`; eshu-hq/eshu-api#404, #403,
#401), off by default. Off runs the same terminate handler above,
which since ADR-0002 Phase P8 (`#818`) writes the local 503 with zero
core contact (there is no forward leg). On,
the shared-key leg is answered by the pinned coreserve library mux over
the content reader pool (`api/content_local.go`,
`cmd/eshu-api/content_boot.go`). It makes zero core calls, and a missing
piece answers the local 503, never a forward. Foreign-credential and
credential-less callers answer the local 401 at the gate with zero core
contact (post-P8 there is no relay leg), unchanged. The design record,
the files/lines panic carve-out and the live proof list are in
`docs/decisions/content-census.md`; the point-read latency results are
in `docs/decisions/content-census-point-read-latency.md`. Rollback for
local compute is the flag.

Live enablement also requires core-api on the production profile
(`ESHU_QUERY_PROFILE` unset or `production`): the content mux answers
as `production` and never reads that variable, so with core on any
other profile every enveloped answer differs from core's in
`truth.profile`. eshu-api cannot see core's environment, so this is an
enablement condition, not a runtime check. With any content flag on,
an `ESHU_QUERY_PROFILE` in eshu-api's own environment that is neither
blank nor `production` refuses boot.

Latency and pool condition: before any content flag goes on live,
record on #69 the chosen `ESHU_API_CONTENT_READ_MAX_CONNS` with
pool-budget arithmetic showing it fits after the read-only re-census,
and a harness run at that ceiling, at expected peak concurrent content
callers per replica, on a representative corpus, giving local and
relay p50/p95 and reader `WaitCount`/`WaitDuration` per operation
([ruling](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7406221563)).

Declared header delta (proved by `TestContentFlippedRoutesLive`, its
`v1 alias` and `sunset skew` subtests). Since ADR-0002 Phase P8
(`#818`) there is no flag-off forward on the shared-key leg: flag off
answers the locally written 503 with zero core contact. On
`/api/v0/` every answer on both flag legs carries eshu-api's own
`Deprecation: true` and `Sunset`: the deprecation middleware is
outer (`api/router.go:303-313`, `api/deprecation.go:33-48`), so it
sets both headers before the handler runs — including on the
locally written OFF 503 — and the flag-on lane answers dest's
configured `Sunset` (`V0SunsetFromEnv`, default
`api.DefaultV0Sunset`), never core's. The sunset-skew subtest sets
core-api's date to a different value and still requires the local
lane to answer dest's default (`gotOn.Sunset ==
api.DefaultV0Sunset` with zero core calls), so only dest's
`ESHU_API_V0_SUNSET_DATE` affects the local lane — no core/dest
agreement is required (post-P8 there is no relay leg, so no leg
carries core-api's `Sunset`; the reference-mux comparison in
`assertContentSunsetSkew` is modulo `Sunset`). On `/api/v1/` the alias strip
writer (`api/v1alias.go:19-93`) removes both headers from every
answer on every leg, relayed legs included, so `/api/v1/` callers
carry neither header whether a flag is on or off (pinned by the
`v1 alias` subtest: OFF and ON v1 answers carry neither). Follow-up:
`eshu-hq/eshu-api#715`. Subtree spellings (`<route>/x`) answer the reference
standard `404 page not found` on the ON leg with no core or library
contact, while bare and OFF stay the local 503 (`assertContentSubtreeParity`).

Declared framing delta (proved by
`TestContentFlagChangeAltersStatusBodyAndPinsSmallAnswerFraming`,
`TestContentLargeAnswerFramingChunked`,
`TestContentBoundaryAnswerFramingCutover`,
`TestDispatchFallbackFramingIsContentLength`,
`TestDispatchFallbackFramingFollowsSizeRule`, and
`TestDispatchFallbackHeadFramingCarriesNoTransferCoding`). In this
contract "byte for byte" covers status, body and every response header
except the message-framing fields `Content-Length` and
`Transfer-Encoding` (`Date`, which differs between any two responses, is
not compared either). Since ADR-0002 Phase P8 (`#818`) there is no relay
leg that flushes as it copies (`api/dispatch.go` is the local `503
backend_unavailable` fallback): flag off fails closed with a locally
written 503 and flag on serves the locally written answer — both
flag legs are local writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). Over HTTP/1.1 net/http
frames each leg by the size of that one buffered write, in body bytes as
`writeJSON` wrote them: `Content-Length` with no `Transfer-Encoding` at
or below 2048 bytes, `Transfer-Encoding: chunked` with no
`Content-Length` above 2048 bytes (2049 B and up — exactly 2048 B still
carries `Content-Length`). The flag-off 503 carries `Content-Length`
for ordinary requests, but it echoes the caller's correlation ID
(`X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed per
`api/auth.go` `CorrelationID`), so a very long correlation id pushes
that same 503 past the buffer and it goes out chunked. On this axis a flag change
changes status and body, and changes framing on large (above 2048 B)
local answers — and only there.

## Per-family record

Scope-honesty label (content family): the dest authorizer covers the
shared-key (AllScopes) identity only. Scoped tokens, OIDC bearers, and
browser sessions answer the local 401 at the wave gate with zero core
contact (post-P8 there is no relay leg; `contentReadGate` is
`requireAuthGate`, exactly `RequireAuth` with unified auth OFF) —
until the D8 session resolver lands under `ESHU_API_UNIFIED_AUTH=1`,
which resolves them in-process, never via core. The deny branch
(`allScopes=false`) is pinned for that day and unreachable on live
routes.

| Family | Routes | Serve | Authorizer note |
| --- | --- | --- | --- |
| Content | 3 POSTs (`content/files/read`, `content/files/lines`, `content/entities/read`) | wave-gated terminate (post-P8: local 503 / local 401, no relay leg) | shared-key allow |

Cookie rule (D2 follow-up lesson, shared with the D3/D4/D6 and Wave-1
gates): post-P8 no credential class relays. A Cookie member named
`eshu_session` (or `__Host-eshu_session`, the two names the core
caller-credential reader accepts) answers the local 401 at the wave
gate like any other foreign credential, with zero core contact; any
other Cookie content is junk, not a browser session, and likewise
stays dest-401 with zero core contact.

Known divergences (disclosed, not hidden):

- No wave route stays relay: all 3 pinned POSTs terminate. The
  remaining out-of-pin legs stay out with no wire change: the list
  legs and the scoped-entity leg were never served here and keep
  their own standing until a deliberate pin covers them. (The search
  legs left the relay with the W4 lane —
  `contracts/content-search-termination.md`.)
- Non-POST spellings of the 3 paths are not registered: a keyless GET
  keeps the standing 401 at the key gate; a keyed GET falls through to
  the catch-all `/api/` dispatch, which answers the locally written
  503 with zero core contact (post-P8 there is no generic relay and
  no core method judgment).
- An unconfigured lane answers the permanent local 503 on terminated
  routes — the standing fail-closed rule, uniform across native lanes.

## Spec posture

The Wave-2 fragment is a line-verbatim subset port of the pinned core
content fragment: the 3 point-read entries land in
`openapi/paths/search/content_point_reads.go` (const
`ContentPointReads`) and assemble right after the ask entry. The core
file carries the lane entries mid-list with separator commas — not a
paths-closing entry shaped like the Compare fragment — so the subset
concatenates without re-shaping and no disclosed absence is recorded.
The core file's search entries shipped with the W4 lane in
`openapi/paths/search/content_search.go`
(`contracts/content-search-termination.md`); the point-read entries
land under distinct keys, so the assembled document carries no
duplicate path key. The lane adds
the two schemas its entries reference (`FileContent`,
`EntityContent`), ported line-verbatim into `openapi/components.json`
from the pinned core components source. No fragment carries a
`\"security\": []` public-route marker: all 3 are authed reader-port
reads, and the posture test (`TestSetupSpecPosture`) is unaffected —
the only served marker stays the permanently-public login-picker entry
(`GET /api/v0/auth/providers`).

## Rollback

Single-commit revert: remove the `s.registerContentPointReads(mux)`
call in `api/router.go` (with `api/content_wave.go`,
`api/content_terminate.go`, and their tests); the 3 routes fall
through to the catch-all `/api/` dispatch, which answers the locally
written 503 (post-P8 there is no generic byte-relay to revert to and
no relay leg to keep serving from core). Zero state change (core
untouched, no durable dest state, no data migration). The served spec
drops the 3 keys with the fragment. Verify by re-running the lane
conformance suite against the reverted tree: the ahead-of-relay
assertions go red (routes leave the native lane for the catch-all
503) while every other suite stays green. No Plan A rehearsal is
consumed by this rollback — it removes a local lane, not durable
state.
