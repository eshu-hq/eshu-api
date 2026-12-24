# Suppression admission contract

Versioned admission-contract port for the single bounded in-API
mutation: the operator suppression upsert at
`POST /api/v0/supply-chain/impact/suppressions` (Refs
`eshu-hq/eshu#8872`). The API handler keeps the HTTP shape below and
calls this port; the core-owned Postgres store satisfies it. Canonical
mutations persist through explicit core admission; `eshu-api` never takes
a direct table handle.

## Version

`SuppressionAdmissionContractVersion = "v0"`, with the port defined as:

```go
type SuppressionAdmission = VulnerabilitySuppressionMutationStore
```

Both lines are vendored verbatim in
`contracts/upstream/suppression-wire-shapes.txt`, with the surrounding
contract comment. The frozen method set is `frozenSuppressionAdmission`
in `contracts/upstream/suppression_admission_contract_test.go`
(1 method: `UpsertVulnerabilitySuppression`).

## HTTP shape

The operator-facing POST body and the durable-commit response, vendored
verbatim in `contracts/upstream/suppression-wire-shapes.txt`:

- Request: `suppression_id`, `justification` (one of `not_affected`,
  `accepted_risk`, `false_positive`, `ignored`), RFC 3339 `authored_at`,
  optional `expires_at` (required when justification is `ignored`),
  `reason`, optional `evidence_ref`, and a `scope` carrying at least one
  discoverable identity (`cve_id`, `advisory_id`, `package_id`, `purl`,
  `repository_id`, or `subject_digest`). Source and author are absent:
  the server derives them from the authenticated mutation path.
- Response: `suppression_id`, `generation_id`, `status` (`created` or
  `unchanged`), with HTTP 201 on creation and 200 when unchanged.
- Auth: all-scopes operator authorization; browser sessions are
  rejected with 403. Unknown fields are rejected with 400.

## Enforcement

`TestSuppressionAdmissionContractIsVersioned` pins the version and the
frozen method set; `TestPostgresStoreSatisfiesAdmissionContract` proves
the core-owned Postgres mutation store satisfies the port and fails
closed with the wrapper-level guard error (never a panic) when storage
is absent. A breaking change to the admission shape must bump
`SuppressionAdmissionContractVersion` in the same diff, and this
repository records the new pin before consuming it.

## Native-dispatch pilot (arbiter ruling (a): HTTP write-through)

The suppression upsert is the pilot family for native dispatch:
`api/suppression.go` registers the explicit route inside `RequireAuth`
ahead of the generic proxy and forwards to the same core route with
method, path, query, headers (including the original `Authorization`
header), and body relayed; core bytes come back unmodified and core
re-judges every forwarded call as backstop. Dest holds the AllScopes
authorizer on the route (`TestSuppressionPilot_AuthorizerRejectsNonAllScopes`
pins the helper); see Scope honesty below for what is and is not live.

Scope honesty: dest holds the AllScopes authorizer per the dispatch
ruling, but with no scoped/session resolver the deny branch is
unreachable on the live route until one lands — the live 403s on this
route are core's, which re-judges every forwarded call as backstop. The
deny-shape test pins the contract for the resolver-landing day, not a
live path.

Audit parity: governance audit stays core-side on forwarded requests.
The in-tree suppression mutation handler at the provenance pin emits no
audit event, and dest emits none either, so this route has no audit gap.
Families whose in-tree handlers do emit audit stay on the generic relay
until a versioned audit-append contract exists. `scripts/check-parity.sh`
gates the pilot with the no-core-import proof (`go list -deps` over the
runtime packages must show no `eshu-hq/eshu` import) alongside the
403/503 wire-shape excerpt.

## Local compute (L-SUPPRESS, `eshu-hq/eshu-api#443`, P6)

Since L-SUPPRESS the dispatch above is the flag-OFF default, not
the only state. Behind the dedicated flag
`ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE` (never the read
flag), the same native route terminates locally: a second,
suppression-only pinned coreserve library mux over eshu-api's
own primary-pinned writer pool and least-privilege login role
(`internal/supplywrite`; census in
`docs/internal/decisions/supplychain-read-census.md`) runs core's own
handler and `UpsertVulnerabilitySuppression` through this same
admission port — the frozen method set and
`SuppressionAdmissionContractVersion` are unchanged, and dest
still takes no direct table handle and writes no SQL: the
library owns the store, the transaction, and every judgment
(201/200, the 400 validation set, the AllScopes/browser-session
403 at its boundary, the fixed-body store-error 500). The 403 is
a boundary judgment, not the lane's reachable one full-stack:
the dest gate admits only the shared-key bearer to the mux, and
cookie or scoped-token callers get the dest 401 on either flag
(the census records this). The request reaches the library with
its credential intact and dest pre-forges no authorizer verdict
on this lane; the pilot authorizer above is the flag-OFF
write-through's. Flag ON with no enforcement source stays
unmounted with the gate's standing 401, as the read lane; flag
ON unconfigured or probe-failed answers the local 503 and never
forwards (the mux is built only over a probed pool); invalid
writer configuration or a primary-line budget overflow refuses
the boot (the writer pool is the seventh primary-line term: 41
at the seven-term defaults, 71 across all twenty-two terms against the 124
share under the 2026-12-05 ops-qa re-census, leaving 53 per replica to
spare; previously 33). Audit parity is unchanged: the handler emits
no audit event on either dispatch, and dest emits none. P6
proof — idempotency, single-transaction atomicity,
scope-row-lock contention, least-privilege, zero core calls —
is `TestSupplyChainSuppressionsLive` in `cmd/eshu-api`.
Rollback is the suppression flag alone, restoring the pilot
write-through with no data migration (post-P8 the write-through leg
itself fails closed with the locally written 503: both
dispatches terminate locally).

Wire framing (`eshu-hq/eshu-api#716`, post-P8): since ADR-0002 Phase
P8 (`#818`) there is no relay leg that flushes as it copies, so both
flag legs are single buffered writes with no flush (OFF via
`writeError` through `writeJSON` in `suppressionWriteThrough`, ON via
the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's `X-Correlation-ID`, so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. This lane's
parity proofs compare status, headers and body through a recorder,
which is framing-neutral by design; the shared wire mechanism is pinned
over real HTTP/1.1 by `TestDispatchFallbackFramingIsContentLength`, `TestDispatchFallbackFramingFollowsSizeRule`, `TestContentLargeAnswerFramingChunked`, and `TestContentBoundaryAnswerFramingCutover`.

## Native spec, D0 backfill (satellite-design Decision 5(c))

The suppression OpenAPI fragment
(`openapi/paths/supply/chain/suppression_mutation.go`, const
`SuppressionMutation`) ports the lane's single path key
(`POST /api/v0/supply-chain/impact/suppressions`, operationId
`createVulnerabilitySuppression`) and is unioned into the served
`openapi.json` after the admin-recovery fragment. It is a line-verbatim
subset port of the pinned core file
`go/internal/query/openapi/paths/supply/chain/suppression_mutation.go`
at `ec1643d67f` (core ships the payload under the unexported const, so
only the const wrapper is dest-owned); `scripts/check-parity.sh` gates
every payload line against the pinned core sha256, and the served-spec
lossless-assembly test pins the served path object equal to the
fragment. This closes the Decision 5(c) gap the C-b ruling left open for
the pilot family. No route moves in this lane: the upsert stays on its
existing tier-C write-through dispatch (the L-SUPPRESS local-compute
flag above landed later, over the same route and served shape), and
the served-spec change is documentation of the already-dispatched
shape.

Rollback: delete the fragment file, its `doc.go` package, the
`familyPaths`/`specPrefix` entries, and the `check-parity.sh` stanza;
the served spec drops the suppression path and the gate goes back to
seven fragments, with no dispatch change.
