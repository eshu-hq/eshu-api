# Parity and compatibility

Seed for `eshu-hq/eshu#8872` (part of `eshu-hq/eshu#6707`). This note
records what moves, what stays, the compatibility rule, and the proofs
still open. It is a preparation record, not a cutover claim.

## Census basis

`go/cmd/api/CUTOVER_OWNERSHIP.md` at the provenance pin maps all 278
live API routes: 228 `read` rows backed by reader ports only
(`db.ReadStore`, graph `GraphQuery`, `ContentStore`), 50 `mutation` rows
persisting through core-owned admission storage, mounted by `newRouter`
(247) or `wireAPI` (31). The OpenAPI fragments under
`go/internal/query/openapi/` publish the request/response shapes; the
spec assembly order is the compatibility surface the destination owns
after the move.

## What moves

- Read families (all 228 `read` rows): consumers of the versioned core
  read contracts recorded in `contracts/core-read-contracts.md`. No
  durable writes travel with them. The D1 read-admission pins (Admin,
  AdminIdentity, GovernanceAudit, and TerminalFailure reads, Refs
  `eshu-hq/eshu#9669`) are recorded in
  `contracts/admin-read-admission.md`,
  `contracts/admin-identity-admission.md`,
  `contracts/governance-audit-read-admission.md`, and
  `contracts/terminal-failure-admission.md`; the D3 scope (16 routes
  across those four pins, minus the families D2 already terminated)
  terminates natively per `contracts/d3-admin-reads.md`, including
  the 3 formerly unpinned Admin GETs now frozen under the D3 trio
  pins; the D4 scope (45 Native-next routes
  across CICD, Documentation, Infra, PackageRegistry, Repositories,
  Evidence, InvestigationWorkflows, and Playbooks — Compare since
  terminated in its gap-04 lane, the story GET terminated natively in the
  W5 story lane (its spec fragment is served via
  `openapi/paths/repository/repository_story.go` interpolating
  `schema.EvidenceBoundaries`)) terminates
  natively per `contracts/d4-native-next.md` on the
  `CoreReadContractsVersion v0` port transport with no per-family
  admission alias; the D6 scope (12 snapshot-pure Status GETs plus 17
  SupplyChain read GETs plus the 3 phase-2 extra-port Status legs, with
  the three extra-port Status aspects terminated natively in the W8a lane
  and impact packet and suppressions having since terminated natively)
  terminates natively per `contracts/d6-status-supplychain.md` on the
  `StatusReadAdmission v0`, `SupplyChainReadAdmission v0`, and (phase 2)
  `StatusExtraReadAdmission v0` port transports; the gap-04 Compare POST
  terminates natively per `contracts/compare-termination.md` on the
  `CompareReadAdmission v0` port transport; and after ADR-0002 Phase P8,
  every mounted operation runs natively (unconfigured or unmounted routes
  fail closed locally with `503 backend_unavailable` and zero outbound
  core HTTP relay).
- Mutation HTTP shapes (all 50 `mutation` rows): the routes move, the
  stores do not. Each persists through an explicit versioned core
  admission contract; the versioned in-tree seams are the suppression,
  terminal-failure, replay-ledger, sign-in, retirement, admin-identity,
  setup, provider-config, OIDC login, GitHub login, and SAML login
  admissions recorded in
  `contracts/suppression-admission.md`,
  `contracts/terminal-failure-admission.md`,
  `contracts/replay-ledger-admission.md`,
  `contracts/sign-in-admission.md`,
  `contracts/retirement-admission.md`,
  `contracts/admin-identity-admission.md`,
  `contracts/setup-admission.md`,
  `contracts/provider-config-admission.md`,
  `contracts/oidc-login-admission.md`,
  `contracts/github-login-admission.md`,
  `contracts/saml-login-admission.md`,
  `contracts/recovery-admission.md`, and
  `contracts/retire-unclaimed-admission.md`.
- OpenAPI contract fragments and the `api/` server, router, auth, v1
  alias, and deprecation middleware: move in the follow-up extraction
  PR, reviewed row-for-row against the ownership map. This seed carries
  only the versioned seams, not the fragments. Landed since: the
  sign-in-policy fragment (`openapi/paths/auth/sign_in_policy.go`, #38),
  the retirement fragment
  (`openapi/paths/status/repository_retirement.go`, #39), the
  terminal-failure fragment
  (`openapi/paths/status/collector_terminal_failure_acknowledgement.go`,
  #40), the admin-identity mutation fragment
  (`openapi/paths/auth/admin_mutations.go`, #42), the
  provider-config mutation fragment
  (`openapi/paths/auth/admin_provider_config_mutations.go`, #46),
  and the admin-recovery mutation fragment
  (`openapi/paths/status/admin_recovery.go`, C-c2 lane #47), and the
  suppression fragment
  (`openapi/paths/supply/chain/suppression_mutation.go`, D0 lane —
  line-verbatim subset port closing the Decision 5(c) gap the C-b
  ruling left open for the pilot family),
  and the D2 Leaf B Native-now wave (this lane): the capabilities,
  CLI support (score/render/capture/validate/compose), ask, service
  intelligence, auth providers, provider-config reads, and served-spec
  self-entry fragments (whole-file ports plus three line-verbatim
  subsets), with the shared components block extended by the
  ServiceName parameter, AdminProviderConfig/WriteRequest schemas, and
  Unauthorized/NotImplemented responses the wave entries reference,
  and the D3 admin/identity/recovery reads wave: the six admin query
  POSTs (`openapi/paths/status/admin_reads.go`, line-verbatim subset)
  and the invitations list GET
  (`openapi/paths/auth/admin_invitations.go`, line-verbatim get-only
  subset),
  and the D4 Native-next wave: the CICD routes and run-correlation
  aggregates, the documentation facts/findings entries and finding
  aggregates, the cloud resources entry, the infrastructure
  ecosystem/relationship entries and resource aggregates, the
  package-registry entries and aggregates, the repository catalog,
  list, language, branches, content, context, coverage, freshness,
  stats, and tree entries, the evidence admission-decision,
  relationship, citation, bundle, and deployable-unit entries, the
  investigation-workflow entries, and the query-playbook entries
  (fifteen whole-file ports plus three line-verbatim subsets: the
  evidence routes without core's dangling 501, the deployable-unit
  packet entry alone, and the repository routes without the
  mux-health and schema-interpolated story entries), with the shared
  components block extended by the RepoId parameter, the
  CollectorReadinessEnvelope, Repository, RepositoryRef,
  CatalogWorkload, InvestigationEvidencePacket, Relationship, and
  ActiveWorkSource schemas, and the GatewayTimeout response the wave
  entries reference,
  and the D6 Status + SupplyChain reads wave: the status reads, status
  extra reads, operations, status collector-readiness,
  operator-control-plane, semantic-extraction, and freshness causality
  entries (two line-verbatim status subsets plus five whole-file ports),
  the supply-chain advisory, container-image,
  impact aggregate, SBOM, security-alert, and vulnerability-scanner
  contract entries (ten whole-file ports plus the runtime-context
  sibling), and the impact findings and impact explain entries (two
  line-verbatim subsets sharing that sibling), with the shared
  components block extended by the CoordinatorSource and
  TerraformStateSource schemas the status entries reference,
  and the D7 admin-four tier-C clone lane: the backfill, dead-letter,
  reindex, and skip entries (`openapi/paths/status/admin_d7.go`, the
  four core entries with the five schema constants they splice, proven
  byte-equal to the evaluated pinned core copies, no new components),
  and the D8 session-resolver tier-C clone lane: the browser-session
  lifecycle, session-list, profile, and local-identity entries (five
  line-verbatim `routes.go` subsets, one merged into the D3
  invitations key) plus the API-token and TOTP entries (two
  whole-file ports), with the shared components block extended by the
  nine LocalIdentity schemas and the BrowserSessionAuth and
  BrowserSessionResponse schemas the lane entries reference,
  and the retire-unclaimed writer lane: the never-claimed workflow
  retirement POST (`openapi/paths/status/workflow_retire_unclaimed.go`,
  whole-file byte-identical port of the pinned core file at
  `bc150cc0c6`, no new schemas — the fragment references only the
  existing ErrorResponse plus BadRequest/NotFound/Conflict/
  InternalError/ServiceUnavailable) —
  per-family fragment moves now land in their
  family PRs per satellite-design Decision 5(c) on eshu-hq/eshu#9669.

## Native-now termination (D2)

The frozen 18 routes / 8 families terminate natively per
`contracts/leafb-native-now.md`: explicit per-route registrations
ahead of the `/api/` fallback, the family authorizer with the
documented deny shape, byte-parity dispatch/conformance proof vs the
historical reference, `viaNative` telemetry, and the satellite-owned
read-latency gate (`docs/internal/leafb-latency.md`). Under P8 standalone
serving and P5 unified auth, all credential classes resolve locally and
zero outbound core HTTP relay remains. Termination claims stay
provisional until the arbiter re-reviews the D0 evidence (blocker B1).

## Native termination (D3)

The 16 D1-pinned admin/identity/recovery read routes terminate
natively per `contracts/d3-admin-reads.md`: explicit gated routes
ahead of the `/api/` fallback, the family authorizer with the
documented deny shape, byte-parity dispatch/conformance proof vs the
historical reference, `viaNative` telemetry, and the satellite-owned
read-latency gate (`docs/internal/d3-latency.md`: GET 0.55x, POST 0.79x vs the
1.50 budget). Under P8 standalone serving, all mounted routes execute
natively or fail closed locally (`503 backend_unavailable`) with zero
outbound core HTTP relay. Termination claims stay provisional until the
arbiter re-reviews the D0 evidence (blocker B1).

## Native termination (D4)

The 45 Native-next read routes (CICD, Documentation, Infra,
PackageRegistry, Repositories, Evidence, InvestigationWorkflows,
Playbooks) terminate natively per `contracts/d4-native-next.md`:
explicit gated routes ahead of the `/api/` fallback, the family
authorizer with the documented deny shape, byte-parity dispatch and
conformance proof vs the historical reference, `viaNative` telemetry,
and the satellite-owned read-latency gate (`docs/internal/d4-latency.md`). The
transport pin is `CoreReadContractsVersion v0` with no per-family
admission alias — the minting rule forbids inventing one, and all 45
rows are reader-port reads. The story GET terminated natively in the W5
story lane (its spec fragment is served via
`openapi/paths/repository/repository_story.go` interpolating
`schema.EvidenceBoundaries`). Historical milestone notes: the
admission-decisions 501 waited for core's response shape, four literals
skip duplicate slash registration (their slash spellings still
terminate under the parent subtree), and dependencies/change-surface
have since terminated natively (dependencies in W8b-narrow,
change-surface in the impact lane's Wave-3). In P8 standalone mode,
zero outbound core HTTP relay exists for any credential class.
Termination claims stay provisional until the arbiter re-reviews the D0
evidence (blocker B1).

Six documentation GETs in this wave serve locally behind
`ESHU_API_DOCUMENTATION_COMPUTE` (default off; failing closed locally
with `503 backend_unavailable` when unconfigured); the amendment in
`contracts/d4-native-next.md` records that compute terminal and its
errors.

## Native termination (D6)

The 32 pinned Status + SupplyChain read routes (12 snapshot-pure
Status GETs, 17 SupplyChain read GETs, plus the 3 phase-2 extra-port
Status legs) terminate natively per
`contracts/d6-status-supplychain.md`: explicit gated routes ahead of the
`/api/` fallback, the family authorizer with the documented deny shape,
byte-parity dispatch/conformance proof vs the historical reference,
`viaNative` telemetry, and the satellite-owned read-latency gate
(`docs/internal/d6-latency.md`). The transport pins are `StatusReadAdmission v0`
(aliases `status.Reader`, 2 methods), `SupplyChainReadAdmission v0`
(embeds the 17 family-owned reader ports, 23 methods), and
`StatusExtraReadAdmission v0` (embeds the LiveActivity and retirement
readers, 2 methods). Decision 2 stays a proven split: parity exercises
suppression-state filtering (`suppression_state`,
`include_suppressed`, `provider_state`, `reconciliation_status`), and
the suppressions mutation row uses `SuppressionAdmission`. Historical
milestone notes: the three extra-port Status aspects (governance,
answer-narration, hosted-readiness) terminated natively in the W8a lane,
Compare terminated in its gap-04 lane on `CompareReadAdmission v0`
(`contracts/compare-read-admission.md`; `contracts/compare-termination.md`),
dependencies terminated natively in W8b-narrow, and the status reads
fragment ports the seven snapshot lane keys (the phase-2 index and
operations keys ride their own fragments). Under P8 standalone serving,
zero outbound core HTTP relay remains. Termination claims stay
provisional until the arbiter re-reviews the D0 evidence (blocker B1).

## Native termination (Wave-1 Freshness)

The 3 pinned Freshness GETs (`freshness/changed-since`,
`freshness/generations`, `freshness/services/changed-since`) terminate
natively per `contracts/freshness-wave.md`: explicit gated routes ahead
of the `/api/` fallback, the family authorizer with the documented deny
shape, byte-parity dispatch/conformance proof vs the historical
reference (including the filter-query cases the pin shape requires),
filter-value opacity in logs and metrics, `viaNative` telemetry, and the
satellite-owned read-latency gate (`docs/internal/freshness-latency.md`: 1.02x,
1.00x, 1.03x vs the 1.50 budget). The transport pin is
`FreshnessReadAdmission v0`; the three spec fragments port whole-file
byte-identical. Earlier-lane freshness-path reads keep their own lanes
and families, and under P8 standalone serving zero outbound core HTTP
relay exists. Termination claims stay provisional until the arbiter
re-reviews the D0 evidence (blocker B1).

## Native termination (Wave-2 Content)

The 3 pinned Content POSTs (`content/files/read`,
`content/files/lines`, `content/entities/read`) terminate natively per
`contracts/content-point-reads-wave.md`: explicit gated routes ahead of
the `/api/` fallback, the family authorizer with the documented deny
shape, byte-parity dispatch/conformance proof vs the historical
reference (including line-range slicing-edge bodies), body-value opacity
in logs and metrics, `viaNative` telemetry, and the satellite-owned
read-latency gate (`docs/internal/content-latency.md`: 0.98x, 0.99x, 1.04x vs the
1.50 budget). The transport pin is `ContentPointReadAdmission v0`; the
three spec entries port as a line-verbatim subset. Subsequent waves
terminated content search/list/scoped-entity natively and P8 deleted the
outbound core HTTP relay. Termination claims stay provisional until the
arbiter re-reviews the D0 evidence (blocker B1).

## D7 admin-four mutations (historically Tier-C clones, now local P8 compute)

The four D7-pinned admin-four mutations (backfill, dead-letter, reindex,
skip) were initially validated as Tier-C dispatch clones
(`contracts/d7-admin-four.md`, `TestD7Native_...`, `docs/internal/d7-latency.md`:
dead-letter 0.91x, reindex 0.90x vs the 1.50 budget) and have since
terminated into native PostgreSQL compute lanes (`ESHU_API_ADMIN_MUTATION_*_COMPUTE`)
executing `MountAdmin*` handlers directly against `admin_replay_requests`
and audit pools. Under ADR-0002 Phase P8, zero core HTTP forwarding
remains: unconfigured or disabled lanes fail closed locally with
`503 backend_unavailable`.

## D8 session/token lifecycle (historically Tier-C clones, now auth-G4/G5 compute)

The 22 D8-pinned session/token-lifecycle routes (BrowserSessions 4,
SessionList, Profile, LocalIdentity 16; `contracts/d8-session-resolver.md`,
`docs/internal/d8-latency.md`: five legs 0.98–1.01x vs the 1.50 budget) were
initially staged as Tier-C dispatch clones (18 authenticated routes plus
the 4 pre-auth routes: local login, invitations accept, break-glass
session, password rotate) and subsequently terminated natively through the
auth-G2/G4/G5 compute lanes (`ESHU_API_AUTH_COMPUTE`). Under P5 unified
auth and ADR-0002 Phase P8, all credential classes resolve locally and
zero outbound core HTTP relay remains (disabled lanes fail closed
locally with `503 backend_unavailable`).

## D9 federated login (OIDC, GitHub, SAML — historically Tier-C clones, now auth-G7 compute)

The D9-pinned federated login routes — OIDC (`login`, `callback`,
`contracts/d9-oidc-login.md`), GitHub (`login`, `callback`,
`contracts/d9-github-login.md`), and SAML (`metadata`, `login`, `acs`,
`contracts/d9-saml-login.md`), historically measured at `docs/internal/d9-latency.md` —
were initially staged as Tier-C dispatch clones and later terminated into
the auth-G7a/G7b local compute lanes (`ESHU_API_AUTH_COMPUTE`). Under
ADR-0002 Phase P8, zero core HTTP relay remains: enabled compute lanes
execute OIDC/GitHub/SAML flows locally in `eshu-api`, and disabled or
unconfigured lanes fail closed locally with `503 backend_unavailable`.

## Record-only pins (O2/O6)

The O2 audit-append pin (`AuditAppendAdmission v0` in
`contracts/audit-append-admission.md`) and the five O6 read pins
(`SignInPolicyReadAdmission v0`,
`contracts/sign-in-policy-read-admission.md`;
`MetricsReadAdmission v0`, `contracts/metrics-read-admission.md`;
`SemanticSearchReadAdmission v0`,
`contracts/semantic-search-read-admission.md`;
`TerraformDriftReadAdmission v0`,
`contracts/terraform-drift-read-admission.md`; widened
`IaCReadAdmission v0`, `contracts/iac-read-admission.md`) are
recorded byte-identical at `14a5bf8a52`; under P8 standalone serving,
every mounted route executes on its local compute lane or fails closed
locally (`503 backend_unavailable`) with zero outbound core HTTP relay,
while formal termination acceptance remains subject to arbiter review.

## What stays in the core

Fact admission, canonical identity, projection, retraction, recovery,
graph truth, queue and lease state, schema bootstrap, and one-shot
repair. `wireAPI`-mounted families keep their keyring and resolver
composition documented as required construction inputs, not hidden
globals.

## Compatibility policy

`eshu-api` supports the exact pinned core contract versions in
`docs/internal/provenance.md` (`CoreReadContractsVersion v0`,
`SuppressionAdmissionContractVersion v0`,
`TerminalFailureAdmissionContractVersion v0`,
`ReplayLedgerAdmissionContractVersion v0`,
`SignInPolicyAdmissionContractVersion v0`,
`RetirementAdmissionContractVersion v0`,
`AdminIdentityAdmissionContractVersion v0`,
`SetupAdmissionContractVersion v0`,
`StatusReadAdmissionContractVersion v0`,
`SupplyChainReadAdmissionContractVersion v0`,
`SessionResolverAdmissionContractVersion v0`,
`BrowserSessionAdmissionContractVersion v0`,
`LocalIdentityAdmissionContractVersion v0`,
`APITokenAdmissionContractVersion v0`,
`RetireUnclaimedAdmissionContractVersion v0`). A breaking change to
any named port fails the frozen-set test next to that port in the source
(`TestCoreReadContractsVersioned`,
`TestSuppressionAdmissionContractIsVersioned`,
`TestReadStoreContractIsVersioned`,
`TestTerminalFailureAdmissionContractIsVersioned`,
`TestReplayLedgerAdmissionContractIsVersioned`,
`TestSignInPolicyAdmissionContractIsVersioned`,
`TestRetirementAdmissionContractIsVersioned`,
`TestAdminIdentityAdmissionContractIsVersioned`,
`TestSetupAdmissionContractIsVersioned`) until the frozen list is
deliberately updated; the version bump rides alongside as manual
convention and this repository records the new pin before consuming it.
No shared-table shortcut is ever a compatible change.

## Open proofs (NOT_CHECKED)

Representative and hostile fixtures, auth and authz, pagination,
truth and error envelopes, and OpenAPI agreement are proven per family
by the in-tree suite cited in review. Still required before any
cutover: extracted-path parity on QA EKS, concurrent
retry and duplicate-delivery behavior, ordering, cancellation, revoked
authority, stale claims, partial and ambiguous failures, resource
bounds, no-regression measurements, health and readiness signals,
credential handling, artifact provenance, supported version pairs,
independent build and release, rollback rehearsal, and independent
review. The in-tree implementation is removed after production
acceptance, not before.
