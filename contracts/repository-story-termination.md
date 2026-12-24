# Repository story termination (W5 satellite record)

Refs eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#97. This lane
terminates the W5f story single natively ahead of the generic relay,
superseding the retired D4 relay leg.

## Pin

`RepositoryStoryReadAdmission v0` (15 re-declared methods), recorded
satellite-side in contracts/repository-story-read-admission.md plus the
vendored upstream copies
(contracts/upstream/repository_story_read_admission.go,
contracts/upstream/repository_story_read_admission_contract_test.go,
byte-identical at core `76240fda9f`) and the wire-shapes excerpt
(contracts/upstream/repository-story-read-wire-shapes.txt).
Enforcement: `scripts/check-parity.sh` (`SRC_SHA_W5ENTITYIMPACT`
block) plus the core-side frozen method-set test, satisfiability
witness, seeded re-signed rejection, and production-store mirror.

## Terminated (1)

| Route | Family | Gate |
|---|---|---|
| `GET /api/v0/repositories/{repo_id}/story` | repositories | storyReadGate |

The supersession: the story GET rode the explicit D4 relay leg
(d4RelayLegs, carried by TestD4StoryRelayLegOnGenericProxy) while
its spec entry waited on the schema.EvidenceBoundaries helper port.
That port has since landed — openapi/schema/evidence_boundaries.go
exists and openapi/paths/repository/repository_story.go
interpolates schema.EvidenceBoundaries into the served document
(asserted by openapi/spec_w5_test.go, parity-gated in
scripts/check-parity.sh, row-7 RepositoryStory fragment) — so this
lane retires the relay leg with nothing left disclosed:
d4RelayLegs is empty, the relay test is replaced by a supersession
note pointing here, and the route terminates natively behind the
story pin. Minting a whole-Repositories pin
to cover this route would retroactively widen D4, which stays
forbidden; the impact packet single rides its own pin and neither
route may cite the other's pin.

The wave gate answers every credential shape per the entity/impact
lane rule; the family authorizer (authorizeStorySharedKey) allows only
the shared-key (AllScopes) identity; the only dest-synthesized errors
are the gate 401, the future-resolver family 403, the permanent local
503s (no Retry-After: nil core origin, or unready graph/reader under
ESHU_API_REPOSITORIES_COMPUTE), and — when ESHU_API_REPOSITORIES_COMPUTE
is on — the retryable 503 with Retry-After on request-budget expiry
(pinned by TestRepositoriesStoryLocalAsMatrix).

Wire framing (`eshu-hq/eshu-api#716`, post-P8): since ADR-0002 Phase
P8 (`#818`) there is no relay leg that flushes as it copies, so both
flag legs are single buffered writes with no flush (OFF via
`writeError` through `writeJSON` in `serveStoryTerminated`, ON via the
local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's `X-Correlation-ID`, so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. This lane's
parity proofs compare status, headers and body through a recorder,
which is framing-neutral by design; the shared wire mechanism is pinned
over real HTTP/1.1 by `TestDispatchFallbackFramingIsContentLength`, `TestDispatchFallbackFramingFollowsSizeRule`, `TestContentLargeAnswerFramingChunked`, and `TestContentBoundaryAnswerFramingCutover`.

## Proofs

- Frozen wave: TestStoryWaveFrozen (story_conformance_test.go).
- Native registration: TestStoryWaveRegisteredNative (native lane
  filed with local 503 when unconfigured, zero core contact) — this is
  the green side of the retired relay test's RED.
- Parity & fail-closed: TestStoryByteParity,
  TestStoryScopedEmptyGrantFailClosed401 (scoped bearer fails closed
  with local 401, zero core contact, and nil relay dispatches).
- Authorizer + deny shape: TestStoryDenyBranchShapePinned,
  foreign-credential fail-closed and junk-cookie suites, empty-key
  fail-closed, nil-core 503.
- Latency: BenchmarkStoryTerminatedRead, bounded by
  scripts/measure-w5-latency.sh; numbers in docs/internal/w5-latency.md.
- Spec bijection: the mounted story route has its served entry
  (fragment served, no missing mount) — the bijection closes at
  this record time, not in the pin.

## Rollback

Remove the `s.registerStoryWave(mux)` call in routes() (or this
lane's files): the story GET returns to the generic relay behind
RequireAuth. The served spec fragment stays served either way. No data
migrates and no other family moves.
