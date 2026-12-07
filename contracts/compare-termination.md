# Compare relay-leg termination

Gap-04 deliberate later pin, terminated (Refs `eshu-hq/eshu#9669`,
satellite `eshu-hq/eshu-api#72`). `POST
/api/v0/compare/environments` terminates dest-side inside the
Compare wave gate, ahead of the generic proxy.

## Pin

`CompareReadAdmission v0`, recorded in
`contracts/compare-read-admission.md` at the core merge
(`eshu-hq/eshu#10425`). The lane consumes only this narrow pin:
the route's workload and environment-snapshot graph reads ride
`Run`/`RunSingle` and its service-evidence content reads ride
`ListRepoFiles`/`GetFileContent`. The lane cites no shared-port
pin, and no other family may cite this pin as coverage. The grant
check (`RepositoryAccessFilterFromContext` plus the repo grant
comparison) and the fixed failure messages stay handler behavior,
not port shape — core judges them on the forwarded call.

## Serving

- Shared-key (`AllScopes`) callers terminate on the native lane:
  the family authorizer (`authorizeCompareSharedKey`) runs first,
  then the call crosses the versioned port transport
  (`forwardToCore` on the native lane) with method, path, query,
  body, negotiation headers, and credential intact; core bytes come
  back unmodified. Byte parity with the generic relay is pinned by
  `TestCompareTerminatedMatchesRelayByteForByte` across the
  fragment's documented outcomes (200, 400, 403, 404, fixed-message
  500, graph-deadline 504, retryable 503 with `Retry-After`,
  unfollowed redirect) in both negotiated shapes.
- Credential classes dest cannot resolve relay explicitly until
  D8-grade parity, and core judges them there:
  - scoped API tokens (`Bearer sc_...`, any non-key bearer),
  - OIDC bearers (`Bearer eyJ...` carrying an OIDC `iss`),
  - browser sessions (`eshu_session` / `__Host-eshu_session`
    cookies). The explicit relay carries the caller's credential, method, path,
  query, and body to the same core route untouched; dest invents no
  401, 403, 404, or 500 for these classes
  (`TestCompareWaveRelayExplicitForUnresolvableIdentities`).
- Credential-less callers — and junk-cookie carriers, per the D2
  follow-up lesson — get the standing dest 401 with zero core
  contact. No public carve-out exists in this lane: the route stays
  inside RequireAuth, keyless callers keep the 401, and no
  public-registration change rides this lane.

## D0 / wiring evidence

- `TestCompareWaveFrozen`: the wave is exactly the one pinned
  Compare POST; nothing else may enter it silently.
- `TestCompareWaveAheadOfRelay` (+ slash spelling): a shared-key
  call files its dispatch on the native lane ahead of the generic
  proxy, with the request body forwarded intact.
- `TestCompareAuthorizerCountersPinned`: one allow judgment on the
  `compare` family per terminated call; the deny branch stays
  observable (`TestCompareDenyBranchShapePinned` pins its 403
  shape with zero core contact).
- Spec scope: the route is a mounted native operation; mounted
  173 -> 174, disclosed absences 10 -> 11.

## Spec posture

`openapi/paths/status/compare.go` is ported and served in the assembled
OpenAPI document, pinned by `openapi/spec_compare_test.go`
(`TestSpec_ServesCompareWave`), `api/compare_openapi_test.go`, and
`scripts/check-parity.sh`. Because `openapi/paths/status/compare.go` is
byte-parity-gated to upstream core (`scripts/check-parity.sh:2523-2550`),
its pre-existing "no configuration 503" sentence stays pinned to upstream
until the upstream spec updates, while the flag-ON readiness gate returns
a permanent `503` without `Retry-After` as documented in
`docs/reference/configuration.md` and this contract.

## Dark local-compute flip (`POST /api/v0/compare/environments`, #399)

Behind `ESHU_API_COMPARE_COMPUTE` (epic `#69`, Option A in
`docs/decisions/compare-census.md`), `compareWaveTerminal` selects
`serveCompareEnvironmentsRouted` for `POST /api/v0/compare/environments`
while keeping `compareReadGate` untouched:

- **`ESHU_API_COMPARE_COMPUTE` OFF (default):** delegates directly to
  `serveCompareTerminated` (post-P8: the locally written `503
  backend_unavailable`, no core forward); opens neither
  the graph source nor the compare reader pool.
- **`ESHU_API_COMPARE_COMPUTE` ON:** shared-key calls serve locally
  through the pinned `coreserve.NewCoreServeMux` (`v0.9.0`) over the
  shared `graphread.QueryRunner` (default parent-first caller-deadline classification) and the
  probed `internal/compareread` pool (8 column `SELECT` grants on
  `public.content_files`, explicitly omitting `content_lower`; 22nd and
  final primary-line `poolbudget` term, `71 <= 124`, `53` spare), with
  zero core-origin
  HTTP calls. The seam fails closed with permanent dest local `503` (no
  `Retry-After`) unless `s.core != nil && library != nil && graphReady
  && dbReady`, closing both the nil-Neo4j panic trap and the silent
  nil-DB `inferred` -> `unsupported` downgrade trap in pinned
  `CompareHandler`. Calls are bounded by the 30 s
  `CompareRequestBudget` (`Retry-After: 1` local `503` on silent expiry).
- Foreign credentials (non-key Bearer, session cookies) keep relaying
  explicitly on `viaRelay`; credential-less and junk-cookie callers keep
  taking dest `401`.
- **Wire framing (`eshu-hq/eshu-api#716`, post-P8):** since ADR-0002
  Phase P8 (`#818`) there is no relay leg that flushes as it copies, so
  both flag legs are single buffered writes with no flush (OFF via
  `writeError` through `writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's `X-Correlation-ID`, so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. This lane's parity proofs compare
  status, headers and body through a recorder, which is framing-neutral
  by design; the shared wire mechanism is pinned over real HTTP/1.1 by
  `TestDispatchFallbackFramingIsContentLength`, `TestDispatchFallbackFramingFollowsSizeRule`, `TestContentLargeAnswerFramingChunked`, and `TestContentBoundaryAnswerFramingCutover`.
- Rollback to relay-leg termination is unsetting
  `ESHU_API_COMPARE_COMPUTE`.

## Rollback

Revert-to-relay: remove the `s.registerCompareWave(mux)` call in
`routes()` (or the wave/gate/terminate/test files with this
contract), and re-add Compare to the D6 disclosed relay lists
(`TestD6RelayedRoutesStayRelay`, `d6RelayedSpecKeys`) and the
spec-omission lists this lane edited. The Compare POST returns to
the generic relay behind RequireAuth; the spec absence stays
disclosed either way. No data migrates and no other family moves.
