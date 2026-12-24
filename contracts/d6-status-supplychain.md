# D6 Status + SupplyChain reads termination contract

Versioned read-termination record for the D6 wave (Refs
`eshu-hq/eshu#9669`, part of `eshu-hq/eshu#6707`). This lane terminates
the 32 pinned read routes natively against the D0-proven terminated
transport: dest owns the route (caller gate, family authorizer,
response mapping). Pre-P8 dest called the versioned core read API as
its port transport and authz stayed atomic core-side; since ADR-0002
Phase P8 (`#818`) there is no forwarding transport — shared-key legs
answer the locally written 503 (or the flag-on local lane) and foreign
or credential-less callers answer the local 401 at the gate, all with
zero core contact. Dest holds no table or queue handle.

Scope source: `go/cmd/api/CUTOVER_OWNERSHIP.md` at the D6 pin commit
(`6b66e6b23efe226970b4571c955aed1dc42f987a`, merge of
`eshu-hq/eshu#10303`): the Status read rows admitting through
StatusReadAdmission v0 and the SupplyChain read rows admitting
through SupplyChainReadAdmission v0. Phase-2 scope source: the
StatusExtraReadAdmission v0 pin
(`go/internal/query/status_extra_read_admission.go` at
`0ab602df5cda205dc326a44fae02c383c5a653b3`, merge of
`eshu-hq/eshu#10405`, gap 03 phase 2): the live-activity leg on
`status/operations` and the retirements leg on both index spellings.
Compare carried its own deliberate later pin and terminated in its
gap-04 lane (see `contracts/compare-termination.md`); the
suppressions mutation row stays out via SuppressionAdmission.

Transport pins:

- `StatusReadAdmission v0`
  (`contracts/upstream/status_read_admission_contract_test.go` at the
  D6 pin) covers the 12 Status wave rows — every row's snapshot read
  admits through `status.Reader` (`ReadStatusSnapshot`,
  `ReadStatusSnapshotFiltered`).
- `SupplyChainReadAdmission v0`
  (`contracts/upstream/supply_read_admission_contract_test.go` at the
  D6 pin) covers the 17 SupplyChain wave rows — every row admits
  through the frozen family-owned reader ports (SBOM/attestation,
  container-image, security-alert, impact finding/aggregate/explain/
  readiness, advisory catalog/evidence stores, plus the
  runtime-inventory filters).
- `StatusExtraReadAdmission v0`
  (`contracts/upstream/status_extra_read_admission_contract_test.go`
  at the phase-2 pin) covers the 3 extra-port Status legs — the
  live-activity leg admits through
  `LiveActivityReader.ReadLiveActivity` (the bounded,
  separately-queried in-flight work-item read model) and the
  retirements leg admits through
  `status.IndexRetirementReader.ReadRetirementSummary` (the tombstone
  aggregate behind the `repository_retirements` block).

The minting rule forbids inventing pins beyond these three: Compare
admits only through the shared graph/content ports and needs a
deliberate later pin with arbiter review; the suppressions mutation
row stays the Never-satellite survivor via SuppressionAdmission
(already pinned; pre-P8 its dispatch was the tier-C write-through
lane — post-P8 there is no write-through, only the local 503 — and
its dispatch later gained the L-SUPPRESS local-compute flag recorded
below, under the same admission contract).

## Status

Termination claims stay provisional until the arbiter re-reviews the
D0 evidence (blocker B1). What this lane proves per the D-wave ruling
is the required proof list: explicit routes ahead of relay,
byte-identical fragments under `scripts/check-parity.sh`, authorizer +
deny-shape tests with scope-honesty labels, byte-parity
dispatch/conformance tests terminated-vs-terminated against the ON-library
differential (including the suppression-state filtering cases the Decision 2
split requires), the no-core-import check, extended `viaNative`/`viaRelay`
telemetry, the satellite latency gate with terminated-vs-terminated
before/after numbers, and this contract section with rollback.

## Production binding

Pre-P8 design record (preserved for the D-wave ruling diff): since
ADR-0002 Phase P8 (`#818`) there is no forwarding edge — every leg
answers locally (shared-key unflagged rows the local 503, flag-on
rows the local library answer, foreign and credential-less callers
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
  answer into `{data, truth}`. Where core renders flat (its `WriteJSON`
  reads), an envelope-negotiated caller still receives the flat shape
  with truth inline (`result_limits`, pagination, group fields);
  where core negotiates (its `WriteSuccess` routes), the envelope
  flows through untouched. Dest invents no truth levels (it holds no
  read model); dest-synthesized errors stay envelope-aware via
  `writeError`.
- Trust model: dest's only constructible identity is the shared key,
  which core maps to AllScopes. The dest authorizer allows it; pre-P8
  core re-judged every forwarded call as backstop (tenant scope,
  permission catalog, governance mode) — which was also where the
  live 403s and mode-dependent denials came from. Dest adds no handler
  validation and emits no audit: request/response semantics stay
  core-owned.
- Reads emit no governance audit events on either path: the in-tree
  query handlers gate on permission features but never append, so there
  is no audit write to keep atomic; idempotency is the GET repeat
  check in the conformance matrix.

## Per-family record

Scope-honesty label (all families): the dest authorizer covers the
shared-key (AllScopes) identity only. Scoped tokens, OIDC bearers, and
browser sessions answer the local 401 at the wave gate with zero core
contact (post-P8 there is no relay leg; `d6ReadGate` is
`requireAuthGate`, exactly `RequireAuth` with unified auth OFF) —
until the D8 session resolver lands under `ESHU_API_UNIFIED_AUTH=1`,
which resolves them in-process, never via core. The deny branch
(`allScopes=false`) is pinned for that day and unreachable on live
routes.

| Family | Routes | Serve | Authorizer note |
| --- | --- | --- | --- |
| Status | 15 GETs (`collector-readiness`, `collectors`, `ingesters`, `ingesters/{ingester}` in legacy and `/status/` spellings, plus `status/pipeline`, `status/collector-readiness`, `status/freshness-causality`, `status/operator-control-plane`, `status/semantic-extraction`, plus phase-2 `status/operations`, `status/index`, `index-status`) | wave-gated terminate (post-P8: local 503 / local 401, no relay leg) | shared-key allow |
| SupplyChain | 17 GETs (`supply-chain/advisories`, `advisories/evidence`, `container-images/identities` + `count` + `inventory`, `impact/explain`, `impact/findings` + `count` + `inventory`, `sbom-attestations/attachments` + `count` + `inventory`, `security-alerts/reconciliations` + `count` + `inventory`, `vulnerabilities/{advisory_id}`, `vulnerability-scanner/contract`) | wave-gated terminate (post-P8: local 503 / local 401, no relay leg) | shared-key allow |

Compute pilot (L-SCAN, `eshu-hq/eshu-api#311`): behind
`ESHU_API_SUPPLY_CHAIN_COMPUTE`, the scanner-contract route's
shared-key class is served by the pinned coreserve library mux
in-process (`api/supplychain_compute.go`,
`cmd/eshu-api/supplychain_boot.go`) with zero core-origin HTTP
calls for the request — the handler is static, so the mux needs
no store. The static RouteClaim (`api/supplychain_compute_test.go`)
certifies the flag-ON local sub-closure only; the runtime proofs
through `Handler()` (`api/supplychain_compute_test.go`,
`api/supplychain_parity_test.go`) bind pattern → registration →
flag, and the rest of the claim rests on the handler being static.
Serving needs no configured core origin (there is no origin knob; the
local 503 fires when the lane is unmounted, like the sibling lanes):
zero core-origin calls for the request, not core-independence.
Flag OFF is the locally written `503 backend_unavailable` (post-P8 there
is no D6 forward leg); flag ON with no
enforcement source at boot leaves the lane unmounted, never the
relay — with an empty key callers get the gate's standing 401
before any terminal runs, so the unconfigured local 503 is a
defense-in-depth terminal state pinned by unit test, not a
production path; foreign credential classes keep the explicit
relay. The other 16 SupplyChain rows answer `serveD6Terminated`'s
local 503 with zero core contact until their leaves land. Rollback
is the one boolean; no state changes.

Wire framing (`eshu-hq/eshu-api#716`, post-P8): since ADR-0002 Phase
P8 (`#818`) the flag-OFF leg on the flipped SupplyChain routes is the
locally written `503 backend_unavailable`, not the D6 forward — both
flag legs are single buffered writes with no flush (OFF via
`writeError` through `writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. HEAD is the exception: it carries neither `Transfer-Encoding` nor a body — `Content-Length` the buffered write produced at or below 2048 bytes, and neither `Content-Length` nor `Transfer-Encoding` above 2048 bytes (net/http never chunks a HEAD response). This lane's parity proofs
(`api/supplychain_parity_test.go`,
`api/supplychain_advisory_parity_test.go`) compare status, headers and
body through a recorder, which is framing-neutral by design; the shared
wire mechanism is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength`, `TestDispatchFallbackFramingFollowsSizeRule`, `TestContentLargeAnswerFramingChunked`, and `TestContentBoundaryAnswerFramingCutover`.

Advisory leaf (L-ADV, `eshu-hq/eshu-api#295`, `#296`, `#310`):
behind the same flag, `GET supply-chain/advisories`,
`advisories/evidence`, and `vulnerabilities/{advisory_id}` serve
the shared-key class through the same in-process library mux,
built over the supply-chain reader pool (`internal/supplyread`,
`cmd/eshu-api/supplychain_reader_boot.go`) that
`NewCoreServeMux` turns into the advisory catalog and evidence
stores, with zero core-origin HTTP calls for the request. A
DB-nil mux answers these routes with the library's store-down
500, so the seam gates them on the boot's store-ready verdict:
flag ON without a probed reader leaves the scanner route serving
locally while the three advisory routes answer the lane's local
503 at boot, never the relay and never the 500 (that claim is
boot-time only: a grant revoked after a ready boot answers the
library's store-down 500 at request time, exactly as core
answers it); flag OFF is the locally written `503 backend_unavailable`
(post-P8, no D6 forward leg). The mux
mirrors the operator's catalog-rollup and impact-winners gate
settings from dest's own environment (exactly those two keys),
so both read models resolve as core-as-configured resolves
them. The one disclosed selector divergence rides this leaf:
the mux carries no graph, so a graph-only `repository_id`
selector 404s here where core's graph fallback resolves it —
concretely a `remote_url` selector, which the content catalog
read never matches and only the graph lookup on `r.remote_url`
resolves; ambiguity only the graph fallback would find likewise
degrades from its structured 409 to that 404, while
catalog-found ambiguity keeps the 409. Proofs: the seam matrix and RouteClaims
(`api/supplychain_advisory_compute_test.go`), hermetic
differential parity (`api/supplychain_advisory_parity_test.go`),
and the live least-privilege differential against the
owner-backed library mux (`cmd/eshu-api/supplychain_advisory_live_test.go`);
the grant census is `docs/internal/decisions/supplychain-read-census.md`.
The other 13 SupplyChain rows answer `serveD6Terminated`'s local 503
with zero core contact until their leaves land. Rollback is still the
one boolean.

Container-image leaf (L-CIMG, `eshu-hq/eshu-api#297`, `#298`,
`#299`): behind the same flag and store-ready gate,
`GET supply-chain/container-images/identities`,
`identities/count`, and `identities/inventory` serve the
shared-key class through the same in-process library mux over
the same reader pool — `NewCoreServeMux` builds the
container-image identity and aggregate stores from it — with
zero core-origin HTTP calls for the request. Flag ON without a
probed reader answers these routes with the lane's local 503 at
boot (never the relay, never the library's store-down 500);
flag OFF is the locally written `503 backend_unavailable` (post-P8, no
D6 forward leg). The stores read only
the security-invoker view
`container_image_identity_current_supports`; the boot probe
admits that one named view only with `security_invoker=true`,
name-exclusively (the named object cannot pass as a table, and
no other census name can pass as a view), and the role holds
the view columns plus every underlying
column the view definition touches (census:
`docs/internal/decisions/supplychain-read-census.md`). Deployment
order is part of the contract: the probe judges the union
census of every landed leaf, so grant first, deploy second —
upgrading the binary before re-granting the shared reader role
leaves *all* store-backed supply routes (the advisory reads
included) on the local 503 until the role is re-granted and
the process restarted. No read-model gate
beyond the two already mirrored reaches these handlers (traced
at the pin; the filter is unchanged). The L-ADV graph-only
selector divergence applies identically to
`source_repository_id` here. Proofs: the seam matrix and
RouteClaims (`api/supplychain_container_compute_test.go`),
hermetic differential parity
(`api/supplychain_container_parity_test.go`), and the live
least-privilege differential over both arms of the view,
including the revoke-one-column necessity sweep over this
leaf's new census columns and the seeded definer-view and
table-masquerade probe boots
(`cmd/eshu-api/supplychain_container_images_live_test.go`). The
other 10 SupplyChain rows answer `serveD6Terminated`'s local 503 with
zero core contact until their leaves land. Rollback is still the one
boolean.

Impact leaf (L-IMPACT, `eshu-hq/eshu-api#300`, `#301`, `#302`,
`#303`): behind the same flag and store-ready gate,
`GET supply-chain/impact/explain`, `impact/findings`,
`impact/findings/count`, and `impact/inventory` serve the
shared-key class through the same in-process library mux over
the same reader pool — `NewCoreServeMux` builds the impact
finding, aggregate, grouped-inventory, explanation, and
readiness stores from it — with zero core-origin HTTP calls for
the request. Eleven wired routes total (one static plus ten
store-backed). Flag ON without a probed reader answers these
routes with the lane's local 503 at boot (never the relay, never
the library's store-down 500); flag OFF runs `serveD6Terminated`,
which since ADR-0002 Phase P8 (`#818`) is the locally written 503
with zero core contact (no D6 forward remains). The winners gate these routes were built for resolves
through the same filtered getenv: with it on, the findings,
aggregate, and grouped reads serve from
`supply_chain_impact_canonical_winners` under its maintainer
watermark and the per-support table (granted calls, image
references, the precise supplement, and every accepted
explain), and both not-ready shapes are the library's own 503
envelopes; the grouped dimensions refuse gate-off calls with
that 503 by design. The rollup gate reaches no impact handler.
Two graph divergences ride this leaf: a findings or explain
page carrying a subject digest reaches the kubernetes runtime
probe, which answers its graph-unavailable retryable 503 on
this graph-less mux where core-with-graph answers 200
(digest-free pages never plan it), and the `repository_id`
selector keeps the L-ADV graph-only 404 divergence. The census
also gains its second schema (`eshu_security.role_policy_state`,
judged by the same boot probe with schema-qualified verdict
names outside `public`); the advisory-vector scanner chain is
deliberately not granted — it sits only in planner-eliminated
dead branches at this pin, settled by the necessity sweep (see
the census). Proofs: the seam matrix and RouteClaims
(`api/supplychain_impact_compute_test.go`), hermetic
differential parity (`api/supplychain_impact_parity_test.go`),
and the live least-privilege differential over both gate
states including suppression outcomes, the explain shapes, and
the revoke-one-column necessity sweep
(`cmd/eshu-api/supplychain_impact_live_test.go` and siblings);
the grant census is `docs/internal/decisions/supplychain-read-census.md`.
The other 6 SupplyChain rows answer `serveD6Terminated`'s local 503
with zero core contact until their leaves land. Rollback is still the
one boolean.

Suppression leaf (L-SUPPRESS, `eshu-hq/eshu-api#443`, P6 — not a
D6 wave entry; recorded here because this contract carried the
row): behind its own flag
(`ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE`, never the read
flag), `POST supply-chain/impact/suppressions` serves the
shared-key class through a second, suppression-only in-process
library mux over its own primary-pinned writer pool —
`NewCoreServeMux` builds the suppression mutation store from it
— with zero core-origin HTTP calls for the request. Eighteen
wired supply-chain operations total (the seventeen reads plus
this one write). Flag ON without a probed writer leaves the
lane unconfigured at boot, so the route answers the local 503
at request time (never the relay, never the library's nil-store
answer — the mux is built only over a probed pool);
flag OFF runs the terminated handler, which since ADR-0002 Phase P8
(`#818`) is the locally written 503 with zero core contact (no
tier-C write-through remains). The auth
judgment is the library's whole (no dest pre-forge; core's
handler 403s non-AllScopes and browser-session callers itself).
Neither read-model gate reaches the upsert — the writer census
is gate-independent (n/a per gate). The writer pool is the
seventh primary-line term (41 at the seven-term defaults, 71 across all
twenty-two terms against the 124 share under the 2026-12-05 ops-qa
re-census, leaving 53 per replica to spare; previously 33). Proofs: the seam
matrix, only-this-route guard, RouteClaim, and DefaultTransport
tripwire (`api/supplychain_suppression_compute_test.go`),
hermetic differential parity
(`api/supplychain_suppression_parity_test.go`), and the live
P6 proof — idempotency, single-transaction atomicity,
scope-row-lock contention, least-privilege, and the
revoke-one-column necessity sweeps
(`cmd/eshu-api/supplychain_suppressions_live_test.go` and
siblings); the grant census is
`docs/internal/decisions/supplychain-read-census.md`. Rollback is the
suppression flag alone.

Cookie rule (D2 follow-up lesson, shared with the D3/D4 gates): post-P8
no credential class relays. A Cookie member named `eshu_session` (or
`__Host-eshu_session`, the two names the core caller-credential reader
accepts) answers the local 401 at the wave gate like any other foreign
credential, with zero core contact; any other Cookie content is junk,
not a browser session, and likewise stays dest-401 with zero core
contact.

Known divergences (disclosed, not hidden):

- Phase-2 termination (gap 03 phase 2, `StatusExtraReadAdmission v0`):
  `status/operations` terminates on its live-activity leg and
  `index-status` + `status/index` terminate on their retirements leg.
  Termination is route-granular over the versioned HTTP read API, and
  since ADR-0002 Phase P8 (`#818`) every leg answers
  `serveD6Terminated`'s local 503 with zero core contact: the unpinned
  legs on the terminated routes (Neo4j repository counts on both index
  spellings, the narration-posture override readback and env-derived
  config where they apply) answer the local 503 like every other
  unflagged row — pre-P8 they rode a terminated forward as
  core-served bytes, which no longer exists.
- The three former extra-port Status aspects
  (`status/governance`, `status/answer-narration`,
  `status/hosted-readiness`) terminated in the W8a lane (see
  `contracts/w8a-termination.md`): governance on its new
  `StatusGovernanceReadAdmission v0` Summary leg plus the v0 snapshot
  leg, hosted-readiness on its new `StatusHostedReadinessReadAdmission
  v0` graph legs plus the v0 snapshot leg, answer-narration on
  `StatusReadAdmission v0` alone (`NarrationPosture` is a handler func
  field, not a port — dest-supplied via `coreserve.BuildAsk` on the
  flag-on local lane under `ESHU_API_STATUS_COMPUTE=1`, and core-side
  only (the flag-off leg is the locally written 503, never a
  forward).
  They left the D6 relay disclosure when the W8a lane mounted them
  natively with their fragments disclosed core-side.
- The `investigations/supply-chain/impact/packet` read terminated in
  the W5 packet lane (see
  `contracts/supply-chain-impact-packet-termination.md`): it admits
  through `SupplyChainImpactPacketReadAdmission v0` (the two reducer
  reads plus the shared selector closure the D6 SupplyChain pin
  explicitly excluded). Pre-P8 the writer `ImpactPacketResponder` and
  the composers stayed core-side by design under the forward
  transport; post-P8 there is no forward transport, so that
  core-side statement is history — the terminated lane answers
  locally with zero core contact.
- Compare (`POST /api/v0/compare/environments`) terminated in its
  gap-04 lane (see `contracts/compare-termination.md`): it admitted
  only through the shared graph/content ports, never through
  `status.Reader`, until the deliberate later pin —
  `CompareReadAdmission v0`, recorded in
  `contracts/compare-read-admission.md` at the core merge
  (`eshu-hq/eshu#10425`) — re-declared the four reads in a
  Compare-scoped shape with no shared-port pin, and the termination
  lane consumed that pin with byte-parity dispatch/conformance proof.
  The shared-key lane terminates; scoped/OIDC/session classes answer
  the local 401 at the gate with zero core contact (post-P8 there is
  no relay leg — `compareReadGate` is `requireAuthGate`; the "relays
  until D8" wording is pre-P8 history).
- The suppressions mutation row stays out of this read wave (the
  Decision 2 survivor via SuppressionAdmission, not a read port).
  Pre-P8 its dispatch was the tier-C write-through; since ADR-0002
  Phase P8 (`#818`) the default (flag off) is the locally written 503
  with zero core contact (no write-through remains), and since
  L-SUPPRESS (`eshu-hq/eshu-api#443`, P6), flag ON is local compute
  behind `ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE` — a second
  suppression-only library mux over the writer pool in
  `internal/supplywrite`, census in
  `docs/internal/decisions/supplychain-read-census.md`. The D6 wave entries
  and this contract's read rows are unchanged by that leaf.
- Decision 2 proof obligation: parity exercises suppression-state
  filtering (`suppression_state`, `include_suppressed` on the
  findings list/count/inventory legs; `provider_state`,
  `reconciliation_status` on the reconciliation legs), and the
  forwarded-filter test pins only the OFF leg's local 503s (one
  `503 backend_unavailable` per filter; no query arrives anywhere).
  ON-lane filter intactness is pinned by the suppression matrix in
  `api/supplychain_impact_parity_test.go` against the standalone
  library mux.
- Session-dependent aspects answer the local 401 at the gate with zero
  core contact post-P8; scoped/browser identity classes relay only in
  pre-P8 history (until D8-grade parity lands a local resolver).
- The status reads fragment ports only the seven snapshot lane
  entries from the shared `routes.go` core file — never the
  governance, answer-narration, hosted-readiness (W8a-terminated with
  fragments disclosed core-side), or mux-level openapi.json keys
  sharing that file. The phase-2 index
  entries ride the line-verbatim `StatusExtraReads` subset from the
  same file at the phase-2 merge, and the operations entry rides the
  whole-file byte-identical `Operations` port.
- The two finding fragments ride dest-owned exported wrappers
  (`ImpactFindings`, `ImpactExplain`) over the core unexported consts
  and share the byte-identical `runtime_context.go` sibling.
- The served document gains the `CoordinatorSource` and
  `TerraformStateSource` schemas the terminated status entries
  reference; both blocks are line-verbatim from the pinned core
  components source.
- Unconfigured origin answers the permanent local 503 on terminated
  routes where core nil-safe handlers would answer zero-defaults —
  the standing fail-closed rule, uniform across native lanes.

## Spec posture

No D6 fragment carries a `"security": []` public-route marker: the
only served marker stays the permanently-public login-picker entry
(`GET /api/v0/auth/providers`), and the posture test matches the
marker shape (`"security":[]` re-marshaled) rather than the bare word.
The D6 fragments add no new `security` keys; the next lane that ports
another public-marked fragment revisits that test again instead of
landing silently.

## Rollback

Single-commit revert: remove the D6 wave registrations in
`api/router.go`; the routes fall through to the catch-all `/api/`
dispatch, which answers the locally written 503 (post-P8 there is no
generic byte-relay to revert to and no relay leg to keep serving
from core). Zero state change (core untouched, no durable dest
state, no data migration). The served spec drops the D6 keys with the
fragments. Verify by re-running the lane conformance suite against
the reverted tree: the ahead-of-relay assertions go red (routes
leave the native lane for the catch-all 503) while every other
suite stays green. No Plan A rehearsal is consumed by this
rollback — it removes a local lane, not durable state.
