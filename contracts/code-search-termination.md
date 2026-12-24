# Code-search relay-leg termination

W4 Code search 2, terminated (Refs `eshu-hq/eshu#9669`, satellite
`eshu-hq/eshu-api#113`). `POST /api/v0/code/search` and
`POST /api/v0/code/symbols/search` terminate dest-side inside the W4
wave gate, ahead of the generic proxy.

## Pin

`CodeSearchReadAdmission v0`, recorded in
`contracts/code-search-read-admission.md` at the W4 base
(`e504e328a7`, the verified core HEAD; pins minted at `330828359a`,
merge of `eshu-hq/eshu#10540`). The lane consumes only this narrow
pin: the graph lane (`Run`) plus the eight content-reader legs
(`SearchEntityNames`, `SearchSymbols`, `SearchCodeCandidates`,
`SearchEntitiesByName`, `SearchEntityContent`,
`SearchEntitiesByNameAnyRepo`, `SearchEntityContentAnyRepo`,
`ListRepoEntitiesByIDs`) — the exact 9 re-declared methods, with
`RunSingle` sealed OUT. The lane cites no other pin, and no other
family may cite this pin as coverage. There is deliberately no
`WithReadStore` constructor on this pin: dest serves the reads through
the existing graph reader plus the guarded Postgres content reader,
the same pair `cmd/api` wiring builds today; any other backend pairing
needs a new arbiter ruling. The grant checks (`codeGrantAccessFilter`,
`codeContentGrantScope`), the repository selector, the fixed failure
messages, the hybrid rerank, the semantic overlay (`entitysemantics`
summaries), and `QueryProfile` stay handler behavior, not port shape —
core judges them on the forwarded call.

## Serving

- Shared-key (`AllScopes`) callers terminate on the native lane:
  the family authorizer (`authorizeCodeSearchSharedKey`) runs first,
  then post-P8 the unconfigured terminated lane answers local 503
  with zero core contact. Agreement with the `/api/` dispatch
  catch-all is pinned by
  `TestCodeSearchTerminatedMatchesUnconfigured503` across both
  negotiated shapes, both routes, and every driven body shape.
- Credential classes dest cannot resolve fail closed locally at the
  wave gate with 401, zero core contact, and nil relay dispatches
  (post-P8 there is no relay lane; under `ESHU_API_UNIFIED_AUTH=1`
  they resolve locally):
  - scoped API tokens (`Bearer [REDACTED]`, any non-key bearer),
  - OIDC bearers (`Bearer eyJ...` carrying an OIDC `iss`),
  - browser sessions (`eshu_session` / `__Host-eshu_session`
    cookies)
  (`TestCodeSearchWaveUnresolvableIdentitiesFailClosed401`).
- Credential-less callers — and junk-cookie carriers, per the D2
  follow-up lesson — get the standing dest 401 with zero core
  contact. No public carve-out exists in this lane: the routes stay
  inside RequireAuth, keyless callers keep the 401, and no
  public-registration change rides this lane.

## D0 / wiring evidence

- `TestCodeSearchWaveFrozen`: the wave is exactly the two pinned code
  search POSTs; nothing else may enter it silently. The table is a NEW
  wave, never an extension of `codeFlowWave`: the W6a flow pin covers
  flow reads only. Consuming this pin for content routes or any other
  `/code/*` route is a NO-GO (arbiter W4 ruling).
- `TestCodeSearchWaveRegisteredNative` (+ slash spellings): shared-key
  calls file their dispatch on the native lane (`viaNative`,
  `local_503` when unconfigured) ahead of the `/api/` dispatch
  catch-all, with zero core contact.
- `TestCodeSearchAuthorizerCountersPinned`: one allow judgment on
  the `code_search` family per terminated call; the deny branch stays
  observable (`TestCodeSearchDenyBranchShapePinned` pins its 403
  shape with zero core contact).
- Resilience: dead-core single-attempt 503, pre-cancel and mid-flight
  cancellation without retry, and a 16-caller parallel probe (one
  forward per caller).
- Latency: `BenchmarkCodeSearchTerminatedPOST` vs
  `BenchmarkCodeSearchOffPOST` bound the gate + authorizer overhead;
  post-P8 both legs answer locally with zero core contact (see
  `docs/internal/code-search-latency.md` for the measured run).
- Spec scope: the routes mount natively, but their Decision 5(c)
  fragments stay core-side for this lane; mounted 201 -> 203,
  disclosed absences 31 -> 33.

## Spec posture

The two search POSTs mount natively, but their Decision 5(c)
fragments stay core-side for this lane. The entries live in two core
files — `go/internal/query/openapi/paths/code/routes.go` (the
`/code/search` entry, first-in-file in a seven-key block) and
`go/internal/query/openapi/paths/code/symbols.go` (the
`/code/symbols/search` entry, first-in-file in a five-key block) —
and they reference schemas the served document does not carry yet
(`CodeSearchResponse`, `SymbolSearchResponse`, `RankCursorConflict`).
Porting one entry without its referenced blocks, or re-shaping a
satellite subset across two fragments, would break the verbatim-port
rule `scripts/check-parity.sh` gates — so, like the gap-04 Compare
and W6a Code-flow relay-leg lanes, the routes are disclosed spec
absences (pinned by `TestSpec_CodeSearchStaysDisclosedAbsent`),
not a port. A follow-up spec-port lane claims both keys when it ports
the two entries entry-shaped with their referenced schemas at a pinned
base; until then the served document is unchanged by this lane.

## Rollback

Revert-to-relay: remove the `s.registerCodeSearchWave(mux)` call in
`routes()` (or the wave/gate/terminate/test files with this
contract), and the two code search POSTs return to the generic relay
behind RequireAuth. The spec absences stay disclosed either way (the
routes leave the mounted set with the lane); no data migrates, and no
other family moves.
