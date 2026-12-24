# Entity termination (W5 satellite record)

Refs eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#97. This lane
terminates all 9 W5 entity legs natively ahead of the generic
relay. Wave-2 terminated the last 2: the context fallback leg (owed
satisfier landed core-side as `entity/content/fallback.Builder`,
#10745 + #10779) and the investigations service leg (owed pin
extension landed in the 27->30 pin, #10747). With all dark local
compute flags OFF (default), all 9 legs fail closed with the locally
written `503 backend_unavailable` (post-P8 there is no forward
transport to core: `serveEntityTerminated` via `writeError` through
`writeJSON`); when `ESHU_API_ENTITIES_COMPUTE` (`#220`, `#408`, dark by
default) is ON, shared-key callers on `POST /api/v0/entities/resolve`
and `GET /api/v0/entities/{entity_id}/context` serve locally through
pinned `coreserve.NewCoreServeMux` (`internal/entityread` + shared
`internal/graphread`, zero core calls; see
`contracts/entities-compute.md`).

## Pin

`EntityReadAdmission v0` (extended Mint A, 30 re-declared methods),
recorded satellite-side in contracts/entity-read-admission.md plus the
vendored upstream copies (contracts/upstream/entity_read_admission.go,
contracts/upstream/entity_read_admission_contract_test.go, byte-identical
at core `9bf29e53`) and the wire-shapes excerpt
(contracts/upstream/entity-read-wire-shapes.txt, rebuilt from the new
pin). Enforcement:
`scripts/check-parity.sh` (`SRC_SHA_W5ENTITY30` block) plus the
core-side frozen method-set test, satisfiability witness, seeded
re-signed rejection, and production-store mirror.

## Terminated (7)

| Route | Family | Gate |
|---|---|---|
| `POST /api/v0/entities/resolve` | entities | entityReadGate (terminated local 503 with `ESHU_API_ENTITIES_COMPUTE` OFF post-P8, local compute when ON — see `contracts/entities-compute.md`) |
| `GET /api/v0/workloads/{workload_id}/context` | workloads | entityReadGate |
| `GET /api/v0/workloads/{workload_id}/story` | workloads | entityReadGate |
| `GET /api/v0/services/{service_name}/context` | service_intel | entityReadGate |
| `GET /api/v0/services/{service_name}/story` | service_intel | entityReadGate |
| `GET /api/v0/services/{service_name}/api-surface/endpoints` | service_intel | entityReadGate |
| `GET /api/v0/services/{service_name}/downstream-consumers` | service_intel | entityReadGate |

The wave gate (api/entity_wave.go, served by api/entity_terminate.go)
answers every credential shape: a valid shared key terminates on the
native lane; a foreign credential class (scoped token, OIDC bearer,
session cookie) fails closed with local 401 and zero core contact
(post-P8 there is no relay lane; under `ESHU_API_UNIFIED_AUTH=1` it
resolves locally);
credential-less callers — and junk-cookie carriers — get the standing
401 with zero core contact. The family authorizer
(authorizeEntitySharedKey) allows only the shared-key (AllScopes)
identity dest can construct; on the flag-OFF terminated path (post-P8
there is no forward path: `serveEntityTerminated` answers the local
503), core re-judges nothing — both legs are local. On the flag-OFF
terminated path, the only dest-synthesized
errors on the terminated path are the gate 401, the future-resolver
family 403 ("all-scopes operator authorization is required"), and the
permanent local 503 when no core origin is configured (never
Retry-After).

Wire framing (`eshu-hq/eshu-api#716`, post-P8): both flag legs are
single buffered writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's `X-Correlation-ID`, so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. This
lane's parity proofs compare status, headers and body through a
recorder, which is framing-neutral by design; the shared wire mechanism
is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength`, `TestDispatchFallbackFramingFollowsSizeRule`, `TestContentLargeAnswerFramingChunked`, and `TestContentBoundaryAnswerFramingCutover`. When `ESHU_API_ENTITIES_COMPUTE` is ON, shared-key
callers on `POST /api/v0/entities/resolve` and
`GET /api/v0/entities/{entity_id}/context` serve locally through
pinned `coreserve.NewCoreServeMux` (`internal/entityread` + shared
`internal/graphread`, zero core calls), adding permanent local 503
(no `Retry-After`) when either required store is unready and
retryable local 503 (`Retry-After: 1`, `outcome="local_retryable_503"`)
if the `30s` `EntitiesRequestBudget` expires before headers are
written (see `contracts/entities-compute.md`).

## Terminated in Wave-2 (was: held on relay)

| Route | Standing | Owed item (met) |
|---|---|---|
| `GET /api/v0/entities/{entity_id}/context` | native (shared-key gate; terminated local 503 with `ESHU_API_ENTITIES_COMPUTE` OFF post-P8, local compute when ON — see `contracts/entities-compute.md`) | satisfier `entity/content/fallback.Builder` merged core-side (#10745 + #10779); the pin freezes its two exercised reads |
| `GET /api/v0/investigations/services/{service_name}` | native (shared-key gate; terminated local 503 with `ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE` OFF post-P8, local compute when ON — see `contracts/investigations-compute.md`) | pin extension 27->30 merged core-side (#10747): `ListRepoEntitiesByTypes`, `RepositoryReadModelSummary`, `SearchFileReferenceAnyRepo` |

When `ESHU_API_ENTITIES_COMPUTE` (`#220`, `#408`, dark by default) is OFF,
`POST /api/v0/entities/resolve` and `GET /api/v0/entities/{entity_id}/context`
fail closed with the locally written 503 (`serveEntityTerminated`, zero
core calls — post-P8 there is no forward transport); when ON, shared-key
callers serve locally through pinned `coreserve.NewCoreServeMux`
(`internal/entityread` + shared `internal/graphread`, zero core calls),
while foreign credential classes fail closed with local 401 (zero core
contact) and keyless/bad-key callers keep dest `401` (see
`contracts/entities-compute.md`).

When `ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE` (`#242`, dark by default)
is OFF, `GET /api/v0/investigations/services/{service_name}` fails closed
with the locally written 503 (zero core calls — post-P8 there is no
forward transport); when ON, shared-key callers serve locally through
pinned `coreserve.NewCoreServeMux` (`internal/impactread` +
`internal/graphread`, zero core calls), while foreign credential classes
fail closed with local 401 (zero core contact) and keyless/bad-key
callers keep dest `401` (see
`contracts/investigations-compute.md`).

Pinning: TestEntityWaveFrozen (all 9 rows gated),
TestEntityWaveRegisteredNative (native lane filed explicitly),
TestEntityContextTerminatedNatively and
TestEntityInvestigationsTerminatedNatively (shared-key native,
local 503 when compute is OFF), TestEntityContextForeignBearerFailClosed401
(foreign classes get local 401 with zero core contact and nil relay
dispatches, never the catch-all), and the
nil-core 503 leg in TestEntityTerminatedAs_NilCore503.

## Dual-pin cite

The W5c-e impact deployment-trace enrichment legs
(trace-deployment-chain, deployment-config-influence) require this pin
alongside ImpactReadAdmission for their TraceContext leg, which pulls
the F-A service-story closure through the root adapter. The cite is
recorded in both pins; silent reliance is forbidden, and no other
route may cite this pin as coverage.

## Proofs

- Frozen wave: TestEntityWaveFrozen (entity_conformance_test.go).
- Native registration: TestEntityWaveRegisteredNative.
- Parity & fail-closed: TestEntityByteParity (post-P8 local 503 on
  both negotiated shapes, zero core contact),
  TestEntityScopedEmptyGrantFailClosed401 (scoped bearer fails closed
  with local 401, zero core contact, and nil relay dispatches).
- Authorizer + deny shape: TestEntityDenyBranchShapePinned (documented
  family 403, both shapes, zero core contact), foreign-credential
  fail-closed and junk-cookie suites, empty-key fail-closed, nil-core
  503.
- Latency: BenchmarkEntityTerminatedRead vs
  BenchmarkImpactOffRead (fail-closed local-401 off-path reference;
  the entity relay bench retired with the last hold row), bounded by
  scripts/measure-w5-latency.sh (1.50 budget) and wired into
  .github/workflows/read-latency.yml; numbers in docs/internal/w5-latency.md.
- Spec: the 9 routes mount explicitly (all 9 native) and
  stay disclosed-absent until the follow-up spec-port lane
  (api/spec_scope_test.go, openapi/spec_w5_test.go).

## Scope honesty

On the flag-OFF terminated path there is no core-side behavior to pin:
the leg answers the local 503 with zero core contact, so grant checks,
the repository selector, fixed core failure messages, and QueryProfile do
not run. When `ESHU_API_ENTITIES_COMPUTE` is ON, shared-key
`#220`/`#408` execution
runs locally in pinned `coreserve.NewCoreServeMux` (`internal/entityread`
+ shared `internal/graphread`, zero core calls; see
`contracts/entities-compute.md`). No suppression leg exists on these
routes; the Decision 2 parity obligation stays on the supply-chain
legs this pin does not touch. No serialization, no worker or batch
reduction anywhere in this lane.

## Rollback

- **Entities local compute (`ESHU_API_ENTITIES_COMPUTE`):** unset
  `ESHU_API_ENTITIES_COMPUTE`. `POST /api/v0/entities/resolve` and
  `GET /api/v0/entities/{entity_id}/context` fail closed with the local
  503 on `serveEntityTerminated` (post-P8 there is no forward transport
  to return to), with zero data or schema migration.
- **Full W5 entity termination wave:** remove the
  `s.registerEntityWave(mux)` call in routes() (or this lane's files):
  all 9 routes return to the generic relay behind RequireAuth. No data
  migrates and no other family moves.
