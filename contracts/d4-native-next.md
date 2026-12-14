# D4 Native-next reads termination contract

Versioned read-termination record for the D4 wave (Refs
`eshu-hq/eshu#9669`, part of `eshu-hq/eshu#6707`). This lane terminates
the 45 Native-next read routes natively against the D0-proven
terminated transport: dest owns the route (caller gate, family
authorizer, response mapping). Pre-P8 dest called the versioned core
read API as its port transport and authz stayed atomic core-side (see
the amendment below for the documentation reads); since ADR-0002 Phase
P8 (`#818`) there is no forwarding transport — shared-key legs answer
the locally written 503 (or the flag-on local lane) and foreign or
credential-less callers answer the local 401 at the gate, all with
zero core contact. The repositories story GET
terminated natively in the W5 story lane (`storyWave`, superseding the
pre-P8 D4 relay leg) and is
a terminated route, not a relay leg (see the relay-leg disclosure
below).

Scope source: `go/cmd/api/CUTOVER_OWNERSHIP.md` at the D2 lane base
(17feac86e0): the CICD, Documentation, Infra, PackageRegistry,
Repositories, Evidence, InvestigationWorkflows, and Playbooks read rows
(Compare deferred past this lane — it terminated in its gap-04 lane,
see `contracts/compare-termination.md` — so no Compare route
terminates here). Excluded
and staying out of this lane (disclosed, not silent; post-P8 nothing
stays relay — unmounted routes answer the catch-all local 503):

- the supply-chain, drift, and services packets sharing the
  investigations file: only the deployable-unit entry ports this lane.
- the mux-health entry sharing the repository routes file: dest serves
  `/health` from its own probe with a dest-owned shape.

(The repositories story GET was excluded here until this record's
relay-leg update: its spec entry interpolates the shared
`schema.EvidenceBoundaries` helper, which has no line-verbatim port
without a core import (forbidden), so the route fell through to the
catch-all dispatch at the time; it has since terminated natively in the W5
story lane — see the relay-leg disclosure below.)

Transport pin: `CoreReadContractsVersion v0`
(`contracts/upstream/api_boundary.go` at the provenance pin) covers
every D4 family — all 45 rows are `read`-channel rows on reader ports
only (`db.ReadStore`, graph `GraphQuery`, `ContentStore`) per the
ownership map, so no per-family admission alias is minted or needed
here (D1 minted family pins for the admin reads only). The minting
rule forbids inventing one; the pin-gate record for this lane is
"v0 present core-side and recorded satellite-side, no family alias
required, none invented".

## Amendment: six documentation reads can serve locally

Findings drive, documentation family (`eshu-hq/eshu-api#213`-`#218`;
epic `eshu-hq/eshu-api#69`), under the binding arbiter ruling in
`docs/decisions/documentation-census.md`, gives six wave rows a second
terminal behind `ESHU_API_DOCUMENTATION_COMPUTE` (default off, read
once at boot):

- `GET /api/v0/documentation/evidence-packets/{packet_id}/freshness`
- `GET /api/v0/documentation/facts`
- `GET /api/v0/documentation/findings`
- `GET /api/v0/documentation/findings/count`
- `GET /api/v0/documentation/findings/inventory`
- `GET /api/v0/documentation/findings/{finding_id}/evidence-packet`

The wave table, the route registrations, and the wave gate do not
change. The documentation case of `d4FamilyTerminal`
(`api/d4_family_terminal.go`) hands these six entries, and so the slash
twins registered with them, to their flag switch
(`documentationWaveTerminal`, `api/findings_documentation.go`); with
with the flag off the switch runs `serveD4Terminated`, which since
ADR-0002 Phase P8 (`#818`) fails closed with the locally written 503
(no core forward).

With the flag on, a shared-key call to one of these GETs is answered by
the pinned `coreserve` library mux over the findings reader pool
(`internal/findingsread`), with zero core calls. All six are
PostgreSQL-only; none has a graph leg. The lane never falls back to
core. Zero core calls is not core independence: the flag-on lane still
needs its reader pool ready — but there is no core origin to configure.
The call keeps one
shared-key authorizer judgment (the findings lane's, the same rule and
deny message as `authorizeD4SharedKey`) and runs under a 30 s request
budget.

HEAD rides the GET patterns: Go's `ServeMux` matches HEAD to a
`GET ...` registration, so the flag switch of these six serves HEAD too.
With the flag on, a shared-key HEAD is answered locally with the GET's
status, an empty body, and zero core calls. With the flag off there is
no forward to differ from: post-P8 the OFF branch is `serveD4Terminated`,
the locally written 503, so the HEAD answer is that 503 with an empty
body. Framing on both legs follows the lane rule
(`eshu-hq/eshu-api#716`): net/http strips the HEAD body but keeps the
`Content-Length` the buffered write produced at or below 2048 bytes;
above 2048 bytes a HEAD answer carries neither `Content-Length` nor
`Transfer-Encoding` (net/http never chunks a HEAD response).
`TestDocumentationParityHead` pins the status and empty body over real
wire; `TestDispatchFallbackHeadFramingCarriesNoTransferCoding` pins the
framing half on the same single-write production path.

One auth difference from core: core-api builds its auth chain over its
database (`cmd/core-api/main.go`, `internal/core/auth/scoped_token.go`),
so its middleware resolves the Bearer against the identity tables
before it compares the shared key (`internal/query/auth.go`,
`authMiddlewareWithRoutePolicy`; these paths are in the pinned
`github.com/eshu-hq/eshu/go` module). The local lane builds its chain
with no database (`cmd/eshu-api/supplychain_boot.go`), so it has no
such resolver. When that identity lookup fails, core refuses a
shared-key call and the local lane still answers it. Core answers 503
`identity store temporarily unavailable` for the failures it classes as
an outage (`internal/scopedtoken/identity.go`,
`identityStoreOutageClass`: SQLSTATE class 53, an expired deadline, or
a bad connection, among others) and 401 for the rest, a refused
connection on core-api's unbounded pool included.
`TestFindingsLaneSkipsTheIdentityStoreCoreConsults` (`cmd/eshu-api/`)
pins this over the pinned library.

Errors on the local terminal:

- Lane unconfigured (flag off): the local 503, no `Retry-After`.
- Library not mounted or reader not probed: the local 503, no
  `Retry-After`.
- The request budget expires and the library returned without writing:
  the 503 with `Retry-After: 1`. A PostgreSQL statement the budget
  cancels answers the library's fixed 500 instead.
- Everything else is the library's own answer, with the statuses and
  shapes recorded in the census "Error shapes".

What the sections below say about the versioned core transport, authz
re-judged core-side, unmodified core bytes, and dest holding no store
handle or adding no handler validation is pre-P8 history for these six;
with the flag off, post-P8 every leg answers locally with zero core
contact (shared-key the local 503, foreign and credential-less the
local 401 at the gate — there is no relay leg). With the flag on, a shared-key call instead runs core's
library handlers inside `eshu-api` over a `SELECT`-only reader role:
the library re-authenticates the presented credential in-process; core is not asked,
and the local lane appends no read-authz audit rows. Foreign credential
classes answer the local 401 at the gate either way, and credential-less callers keep the
401. This amendment moves no other wave row. It mints no per-family
admission pin: the local terminal rides the pinned `coreserve` module,
and `TestPinnedDocumentationSources` (`internal/findingsread`) fails
when the censused sources change. The repositories rows' own flag-on
terminals are outside this amendment
(`docs/decisions/repositories-census.md`).

The census records one behavior copied from core unchanged:
`findings/count` and `findings/inventory` have no generation predicate,
unlike the list route.

Proofs, in `api/`:
`TestDocumentationSelectorClaimsExactlyTheSixRoutes`,
`TestDocumentationPatternsPinTheirTerminals`,
`TestServeD4TerminatedIgnoresDocumentationPatterns`,
`TestDocumentationSwitchLeavesOtherD4FamiliesForwarding` (pre-P8 name),
`TestDocumentationFlagOffForwardsByteForByte` (pre-P8 name),
`TestFindingsOnOriginFreeLocal200`,
`TestDocumentationNotReadyNeverRelays`,
`TestDocumentationDispatchOutcomes`,
`TestZeroCore_DocumentationClaims`, `TestDocumentationProofRead`,
`TestDocumentationFlagOnRelayPreservation` (pre-P8 name),
`TestDocumentationEmptyAPIKeyFailsClosed`,
`TestDocumentationOnUsesNoDefaultClient`, `TestDocumentationParity`,
`TestDocumentationParityStatusClasses`,
`TestDocumentationParityStoreFailure`,
`TestDocumentationParityRelayClasses` (pre-P8 name),
`TestDocumentationParityHead`, and
`TestDocumentationBudgetExpiresInPostgresLeg`. The live PostgreSQL
proof is `TestDocumentationReaderLive` (`cmd/eshu-api/`). The parity
suites compare the ON leg against the standalone library mux (the OFF
leg asserts the local 503; the test origin the helper spins up is never
wired into the serving path); neither is a live-core proof. Rollback is unsetting the
flag; no data migrates. Merging the lane does not authorize live
enablement: the census "Live-enablement blockers" still apply.

## Status

Termination claims stay provisional until the arbiter re-reviews the
D0 evidence (blocker B1). What this lane proves per the D-wave ruling
is the required proof list: explicit routes ahead of relay,
byte-identical fragments under `scripts/check-parity.sh`, authorizer +
deny-shape tests with scope-honesty labels, byte-parity
dispatch/conformance tests terminated-vs-terminated against the ON-library
differential, the no-core-import check, extended `viaNative`/`viaRelay`
telemetry, the satellite latency gate with terminated-vs-terminated
before/after numbers, and this contract section with rollback.

## Production binding

Pre-P8 design record (preserved for the D-wave ruling diff): since
ADR-0002 Phase P8 (`#818`) there is no forwarding edge — every leg
answers locally (shared-key the local 503 or the flag-on local lane,
foreign and credential-less callers the local 401 at the gate), so the
streaming/forwarding verbs below describe history, not live legs.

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
  is no audit write to keep atomic; idempotency is the GET repeat check
  plus the POST query re-read in the conformance matrix.

## Per-family record

Scope-honesty label (all families): the dest authorizer covers the
shared-key (AllScopes) identity only. Scoped tokens, OIDC bearers, and
browser sessions answer the local 401 at the wave gate with zero core
contact (post-P8 there is no relay leg; `d4ReadGate` is
`requireAuthGate`, exactly `RequireAuth` with unified auth OFF) —
until the D8 session resolver lands under `ESHU_API_UNIFIED_AUTH=1`,
which resolves them in-process, never via core. The deny branch
(`allScopes=false`) is pinned for that day and unreachable on live
routes.

| Family | Routes | Serve | Authorizer note |
| --- | --- | --- | --- |
| CICD | 3 GETs (`ci-cd/run-correlations`, `count`, `inventory`) | wave-gated terminate (post-P8: no relay leg) | shared-key allow |
| Documentation | 6 GETs (`documentation/facts`, `findings`, `findings/count`, `findings/inventory`, `findings/{finding_id}/evidence-packet`, `evidence-packets/{packet_id}/freshness`) | wave-gated terminate (post-P8: no relay leg); flag-on local (see amendment) | shared-key allow |
| Infra | 9 routes (`cloud/resources`, `ecosystem/overview`, `infra/resources/count`, `infra/resources/inventory` GETs; `ecosystem/graph-summary`, `infra/relationships`, `infra/resources/search`, `relationships/catalog`, `relationships/edges` POSTs) | wave-gated terminate (post-P8: no relay leg); flag-on local (`cloud/resources` behind `ESHU_API_CLOUD_RESOURCES_COMPUTE`, see `contracts/cloud-compute.md`; `infra/resources/count`, `infra/resources/inventory`, `infra/relationships`, and `infra/resources/search` behind `ESHU_API_INFRA_*_COMPUTE`, see `contracts/infra-compute.md`; `ecosystem/overview` and `ecosystem/graph-summary` behind `ESHU_API_ECOSYSTEM_COMPUTE`, see `docs/decisions/ecosystem-census.md`; `relationships/catalog` (`#433`, `ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE`) and `relationships/edges` (`#434`, `ESHU_API_RELATIONSHIPS_EDGES_COMPUTE`) wired dark-by-default over `graphread` (`"relationships graph read"`, `30s` budget with `Retry-After: 1` `503` on expiry, fail-closed `503` unconfigured, flag-OFF rollback to `serveD4Terminated`), see `docs/decisions/relationships-census.md`) | shared-key allow |
| PackageRegistry | 7 GETs (`package-registry/correlations`, `dependencies`, `dependency-chains`, `packages`, `packages/count`, `packages/inventory`, `versions`) | wave-gated terminate (post-P8: no relay leg) | shared-key allow |
| Repositories | 11 GETs (`catalog`, `repositories`, `by-language`, `language-inventory`, `{repo_id}/branches`, `content`, `context`, `coverage`, `freshness`, `stats`, `tree`) | wave-gated terminate (post-P8: no relay leg); flag-on local (10 repo routes behind `ESHU_API_REPOSITORIES_COMPUTE`, `catalog` behind `ESHU_API_CATALOG_COMPUTE`) | shared-key allow |
| Evidence | 5 routes (`evidence/admission-decisions`, `bundle`, `evidence/relationships/{resolved_id}`, `investigations/deployable-unit/packet` GETs; `evidence/citations` POST) | wave-gated terminate (post-P8: no relay leg); flag-on local for `evidence/admission-decisions` (`ESHU_API_EVIDENCE_ADMISSION_DECISIONS_COMPUTE`), `bundle` (`ESHU_API_EVIDENCE_BUNDLE_COMPUTE`), `evidence/relationships/{resolved_id}` (`ESHU_API_EVIDENCE_RELATIONSHIPS_COMPUTE`), and `evidence/citations` (`ESHU_API_EVIDENCE_CITATIONS_COMPUTE`) — see [`contracts/evidence-compute.md`](evidence-compute.md) — and for `investigations/deployable-unit/packet` (`#240`, `ESHU_API_INVESTIGATIONS_DEPLOYABLE_UNIT_COMPUTE`) — see [`contracts/investigations-compute.md`](investigations-compute.md) | shared-key allow |
| InvestigationWorkflows | 2 routes (`investigation-workflows` GET + `resolve` POST) | wave-gated terminate (post-P8: no relay leg) | shared-key allow |
| Playbooks | 2 routes (`query-playbooks` GET + `resolve` POST) | wave-gated terminate (post-P8: no relay leg) | shared-key allow |

Cookie rule (D2 follow-up lesson, shared with the D3 gate): post-P8
no credential class relays. A Cookie member named
`eshu_session` (or `__Host-eshu_session`, the two names the core
caller-credential reader accepts) answers the local 401 at the wave
gate like any other foreign credential, with zero core contact; any
other Cookie content is junk, not a browser session, and likewise
stays dest-401 with zero core contact.

Known divergences (disclosed, not hidden):

- The served `openapi.json` omits the repositories story key: the
  story GET terminated natively in the W5 story lane, but its entry
  interpolates the shared `schema.EvidenceBoundaries` helper and has
  no line-verbatim port without a core import, so its fragment never
  lands (see `eshu-hq/eshu-api#74`).
- The served admission-decisions entry omitted the core 501
  `UnsupportedCapability` response through coreserve v0.9.20: that
  `$ref` target had no definition in the pinned core tree, so porting
  the line would have dangled the served document
  (`TestSpec_LocalRefsResolve` fails closed). At the v0.9.22 sync core
  refs the defined `NotImplemented` response instead, so the entry now
  serves the 501 (`TestSpec_D4DisclosedOmissions`).
- The four slash-skip literals (`documentation/findings/count`,
  `documentation/findings/inventory`, `repositories/by-language`,
  `repositories/language-inventory`) skip the duplicate slash
  registration that would panic Go 1.22+ ServeMux against the wildcard
  sibling; their slash spellings still terminate natively under the
  parent list-subtree registration.
- Unconfigured origin answers the permanent local 503 on terminated
  routes where core nil-safe handlers would answer zero-defaults —
  the standing fail-closed rule, uniform across native lanes.
- Relay-leg disclosure (pre-P8 name; post-P8 there are no relay legs):
  the D4 terminated GET is
  `/api/v0/repositories` and the terminated POST is
  `/api/v0/infra/resources/search`; the relay legs the suite rode pre-P8
  were `/api/v0/dependencies` (GET) and
  `/api/v0/impact/change-surface` (POST) — the POST was the route the
  suite moved to when the W6 scan lane terminated bundles natively.
  Both legs have since terminated natively themselves (dependencies
  in W8b-narrow, change-surface in the impact lane's Wave-3), so the
  comparison now runs terminated-vs-terminated. The story GET
  `/api/v0/repositories/{repo_id}/story` likewise terminated natively
  in the W5 story lane (`storyWave`, pinned by
  `TestStoryWaveAheadOfRelay` (pre-P8 name)); `d4RelayLegs` in `api/d4_wave.go` is
  retired (the symbol is absent from the file entirely) and
  `TestD4StoryRelayLegOnGenericProxy` (pre-P8 name) is retired
  with it. The D3 relay-leg benchmarks ride the same now-native routes
  (`BenchmarkD3RelayRead` is a pre-P8 name; both sides answer locally),
  so every lane gates terminated-vs-terminated.
  Foreign credential classes (scoped/OIDC bearer, session/junk cookie)
  on wave-mounted paths answer the local 401 at the wave gate with
  zero core contact and zero native contact for unresolvable
  identities — the standing wave-gate posture, not a D4 relay leg
  (post-P8 there is no explicit-relay alternative).

## Spec posture

No D4 fragment carries a `"security": []` public-route marker: the
only served marker stays the permanently-public login-picker entry
(`GET /api/v0/auth/providers`), and the posture test matches the
marker shape (`"security":[]` re-marshaled) rather than the bare word
— the infra fragment ports a `resource_kind` enum value named
"security" that is not a posture marker. The next lane that ports
another public-marked fragment revisits that test again instead of
landing silently.

## Rollback

Single-commit revert: remove the D4 wave registrations in
`api/router.go`; the routes fall through to the catch-all `/api/`
dispatch, which answers the locally written 503 (post-P8 there is no
generic byte-relay to revert to and no relay leg to keep serving from
core). Zero state change (core untouched, no durable dest state, no
data migration). The served spec drops the D4 keys with the fragments.
Verify by re-running the lane conformance suite against the reverted
tree: the ahead-of-relay assertions go red (routes leave the native
lane for the catch-all 503) while every other suite stays green. No
Plan A rehearsal is consumed by this rollback — it removes a local
lane, not durable state.
