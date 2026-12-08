# W8a satellite termination

Satellite termination of the 16 W8a reads (Refs `eshu-hq/eshu#9669`,
satellite `eshu-hq/eshu-api#100`, D13 tracker
`eshu-hq/eshu#10491`). The wave table lives in `api/w8a_wave.go`;
the serving contract in `api/w8a_terminate.go`; the router
registration in `api/router.go` (`registerW8aWave`, ahead of the
generic proxy). The Compare POST (`POST
/api/v0/compare/environments`) is NOT in this wave: it terminated in
its gap-04 lane and W8a only re-verifies it (see
`contracts/compare-termination.md`).

## Amendment: five secrets/IAM reads can serve locally

Findings drive PR1 and the posture-summary leaf
(`eshu-hq/eshu-api#271`; epic `eshu-hq/eshu-api#69`), under the
binding arbiter ruling in `docs/decisions/secrets-iam-census.md`,
give five wave rows a second terminal behind
`ESHU_API_SECRETS_IAM_COMPUTE` (default off, read once at boot):

- `GET /api/v0/secrets-iam/identity-trust-chains`
- `GET /api/v0/secrets-iam/posture-gaps`
- `GET /api/v0/secrets-iam/privilege-posture-observations`
- `GET /api/v0/secrets-iam/secret-access-paths`
- `GET /api/v0/secrets-iam/posture-summary`

With the flag on, a shared-key call to one of these GETs is answered
by the pinned `coreserve` library mux over the findings reader pool
(`internal/findingsread`), with zero core calls. The first four are
PG-only. `posture-summary` also has a graph leg: its S3 grant-posture
section is read through the shared read-only graph adapter
(`internal/graphread`, `ESHU_API_GRAPH_READ_*`), so it needs both the
reader and the graph ready. The lane never falls back to core. Zero
core calls is not core independence: the flag-on lane still needs its
reader pool (and the graph adapter for `posture-summary`) ready — but
there is no core origin to configure. The call keeps the one family
authorizer judgment and runs under a 30 s request budget.

HEAD rides the GET patterns: Go's `ServeMux` matches HEAD to a
`GET ...` registration, so the flag switch of these five serves HEAD too.
With the flag on, a shared-key HEAD is answered locally with the GET's
status, an empty body, and zero core calls. With the flag off there is
no forward to differ from: post-P8 `serveW8aTerminated` fails closed
with the locally written 503, so the HEAD answer is that 503 with an
empty body. Framing on both legs follows the lane rule
(`contracts/secretsiam-read-admission.md`, `eshu-hq/eshu-api#716`):
net/http strips the HEAD body but keeps the `Content-Length` the
buffered write produced at or below 2048 bytes; above 2048 bytes a HEAD
answer carries neither `Content-Length` nor `Transfer-Encoding`
(net/http never chunks a HEAD response). `TestSecretsIAMParityHead` and
`TestSecretsIAMSummaryParityHead` pin the status and empty body over
real wire; `TestDispatchFallbackHeadFramingCarriesNoTransferCoding` pins
the framing half on the same single-write production path.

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
- Library not mounted, reader not probed, or (`posture-summary` only)
  graph not ready: the local 503, no `Retry-After`.
- The request budget expires and the library returned without writing:
  the 503 with `Retry-After: 1`. A PostgreSQL leg the budget cancels
  answers the library's fixed 500 instead.
- A caller deadline (the 30 s budget, or the library's own 10 s bound
  on the grant statements) that expires inside the graph leg: the
  library's fixed 500, as core does. A graph 504 means only the
  runner's own statement budget or a server-side timeout, and an
  unavailable graph answers the library's 503 with `Retry-After`
  (`docs/decisions/secrets-iam-graph-errors.md`).

Since ADR-0002 Phase P8 (`#818`) no leg on these five routes reaches
core: the shared-key flag-off leg answers the locally written 503
with zero core contact, and foreign credential classes (scoped
tokens, OIDC bearers, browser sessions) answer the local 401 at the
legacy gate — `w8aReadGate` is `requireAuthGate`, which with unified
auth OFF is exactly `RequireAuth` (`api/auth.go:189-203`), so any
non-shared-key bearer is denied locally with zero core contact
(`api/w8a_auth_test.go:27-88` pins upstream hits = 0 on every W8a
route). Under `ESHU_API_UNIFIED_AUTH=1` with resolvers wired,
`serveUnifiedGate` resolves those classes in-process through
`coreserve.WrapCoreAuth` (`api/unified_auth.go:170-180`) — still zero
core contact, never a relay. Credential-less callers keep the 401.
The forward-model statements below (forward transport, core-side
authz re-judging, unmodified core bytes, one core call per
terminated call) are pre-P8 history, kept only so the diff against
the D-wave ruling stays reviewable; they describe no live leg. This
amendment moves no other wave row. Of the other eleven, governance, hosted-readiness, and
answer-narration have their own switch under `ESHU_API_STATUS_COMPUTE`
(`docs/decisions/status-read-census.md`, and the answer-narration
amendment below),
`POST /api/v0/terraform/config-state-drift/findings` switches under
`ESHU_API_TERRAFORM_DRIFT_COMPUTE`
(`contracts/terraform-drift-compute.md`,
`docs/decisions/terraform-drift-census.md`), and `POST
/api/v0/aws/runtime-drift/findings` has its own switch under
`ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE` (see the amendment below); the
remaining six (metrics, semantic search, and the four replatforming
routes) run their own terminate handlers when their compute flags are
off, which since ADR-0002 Phase P8 (`#818`) fail closed with the locally
written 503 (no forward model remains).

Proofs, in `api/`: `TestFindingsSelectorFlipsExactlyTheFiveRoutes`,
`TestFindingsFlagOffForwardsByteForByte` (pre-P8 name),
`TestFindingsOnStillRequiresACoreOrigin` (inverted pre-P8 name; the body
pins the origin-free local 200), `TestFindingsGraphGate`;
for the four list reads `TestZeroCore_SecretsIAMClaims`,
`TestSecretsIAMProofRead`, `TestSecretsIAMOnUsesNoDefaultClient`,
`TestSecretsIAMNotReadyNeverRelays`, `TestSecretsIAMParityShaped`,
`TestSecretsIAMParityHead`, and
`TestSecretsIAMParityRelayClasses` (pre-P8 name); for `posture-summary`
`TestZeroCore_SecretsIAMPostureSummaryClaim`,
`TestSecretsIAMSummaryProofRead`,
`TestSecretsIAMSummaryNotReadyNeverRelays`,
`TestSecretsIAMSummaryFlagOffForwards` (pre-P8 name),
`TestSecretsIAMSummaryParityShaped`,
`TestSecretsIAMSummaryStatusClasses`,
`TestSecretsIAMSummaryParityRelayClasses` (pre-P8 name),
`TestSecretsIAMSummaryParityHead`,
`TestSecretsIAMSummaryBudgetExpiresInGraphLeg`, and
`TestSecretsIAMSummaryHandlerBoundExpiresInGraphLeg`. The dual-store
live proof is `TestSecretsIAMSummaryCombinedLive` (`cmd/eshu-api/`).
Rollback is unsetting the flag; no data migrates. Merging the lane
does not authorize live enablement: the census "Live-enablement
blockers" still apply.

## Amendment: `POST /api/v0/aws/runtime-drift/findings` can serve locally

Findings drive leaf `eshu-hq/eshu-api#369` (epic `eshu-hq/eshu-api#69`;
census `docs/decisions/aws-runtime-drift-census.md`, Option 2A)
gives `POST /api/v0/aws/runtime-drift/findings` (and its trailing-slash
twin) a second terminal behind `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE`
(default off, read once at boot, the sixth field on `api.FindingsFlags`),
selected through its own `awsRuntimeDriftTerminal` in
`api/aws_runtime_drift_compute.go` (leaving `iacTerminal` untouched for
the RequireAuth IaC routes).

- With the flag off (default), shared-key calls run `serveW8aTerminated`,
  which since ADR-0002 Phase P8 (`#818`) fails closed with the locally
  written 503 (no W8a core forward remains).
- With the flag on, a shared-key call is answered locally by the shared
  pinned `coreserve` library mux over the shared findings reader pool
  (`internal/findingsread`, `ESHU_API_FINDINGS_READ_DSN`, zero PG grant
  delta, zero Neo4j dependency — `needsDB=true, needsGraph=false`) with
  zero core calls. Enabling `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE` alone
  never loads or opens the `graphread` runtime, and an unready graph
  never 503s this route.
- Foreign credential classes (non-key Bearers, session cookies) answer
  the local 401 at `w8aReadGate` with zero core contact (post-P8 there
  is no relay leg; `api/w8a_auth_test.go:27-88` pins upstream hits = 0);
  credential-less callers, junk cookies, and empty-key configs keep the
  local 401.
- Fail-closed local 503 (no `Retry-After`) when the findings library
  is nil or `!findingsDBReady` (`api/findings_lanes.go:233`; this lane
  runs with `needsDB=true, needsGraph=false`); 30 s request budget
  (stalled library with nothing written answers 503 `Retry-After: 1`,
  cancelled PG leg answers the library's fixed 500).
- Proofs: in `api/` (`TestZeroCore_AWSRuntimeDriftClaim`,
  `TestAWSRuntimeDriftSelectorAndFlagIndependence`,
  `TestAWSRuntimeDriftProofRead`,
  `TestAWSRuntimeDriftProofPositiveControl`,
  `TestAWSRuntimeDriftFlagOnRelayPreservation` (pre-P8 name),
  `TestAWSRuntimeDriftFailClosedAndGraphIndependence`,
  `TestAWSRuntimeDriftOnUsesNoDefaultClient`,
  `TestAWSRuntimeDriftParityShaped`,
  `TestAWSRuntimeDriftParityStatusClasses`,
  `TestAWSRuntimeDriftParityEmptyAndFailure`,
  `TestAWSRuntimeDriftParityRelayClasses` (pre-P8 name),
  `TestAWSRuntimeDriftBudgetExpiryAndOps`,
  `BenchmarkAWSRuntimeDriftLocalRead` /
  `BenchmarkAWSRuntimeDriftRelayRead` (pre-P8 name; relay leg removed in
  `#818` — body disposition owned by `eshu-hq/eshu-api#830`, not runnable
  verification); in `cmd/eshu-api/`
  (`TestApplyFindingsComputeAWSRuntimeDriftOpensPGOnlyNoGraph`,
  `TestAWSRuntimeDriftLive` on live PostgreSQL 18). Rollback is
  unsetting the flag; no data migrates.

## Amendment: `GET /api/v0/status/answer-narration` can serve locally

Status leaf `eshu-hq/eshu-api#282` (epic `eshu-hq/eshu-api#69`) gives
`GET /api/v0/status/answer-narration` (and its `/api/v1/status/answer-narration`
alias and trailing-slash `404` twin) a second terminal behind
`ESHU_API_STATUS_COMPUTE` (default off, read once at boot), selected by
`w8aWaveTerminal` (`api/status_compute.go` -> `api/status_answer_narration_compute.go`)
behind the untouched `w8aReadGate`:

- Boot runs `coreserve.BuildAsk` once before `status_boot` via the
  allowlisted, collision-guarded `askGateGetenv` whenever either
  `ESHU_API_STATUS_COMPUTE=1` or `ESHU_API_ASK_COMPUTE=1`, and passes
  `AskResult.NarrationPosture()` into `coreserve.CoreServeDeps.NarrationPosture`
  (`cmd/eshu-api/boot.go`, `cmd/eshu-api/status_boot.go`,
  `cmd/eshu-api/ask_boot.go`). When both flags are off, `BuildAsk` is
  skipped completely. `AskResult.Handler` (`POST /api/v0/ask`) is
  mounted only when `ESHU_API_ASK_COMPUTE=1`; when
  `ESHU_API_STATUS_COMPUTE=1` and `ESHU_API_ASK_COMPUTE=0`,
  `GET /api/v0/status/answer-narration` serves locally while
  `POST /api/v0/ask` runs the Leaf B terminated local 503 through
  `serveLeafBTerminated` (post-P8 there is no core forward).
- Because `NarrationPosture` resolves the governed runtime posture
  in-process without touching DB or Graph, this leaf requires neither a
  PostgreSQL reader pool nor a graph adapter (`needsStore=false`,
  `needsGraph=false`) and makes zero core-origin HTTP calls.
- With `ESHU_API_STATUS_COMPUTE` off (default), shared-key calls run
  `serveW8aTerminated`, which since ADR-0002 Phase P8 (`#818`) fails
  closed with the locally written 503 (no W8a core forward remains). Foreign
  credential classes (scoped tokens, OIDC bearers, browser sessions)
  answer the local 401 at `w8aReadGate` with zero core contact (post-P8
  there is no relay leg); credential-less and
  junk-cookie callers keep the local 401.
- Fail-closed local 503 (no `Retry-After`) when the
  status library mux is nil; 30 s request budget (`Retry-After: 1` on
  silent expiry).
- Proofs: in `api/` (`TestStatusAnswerNarrationOffRollbackRelaysByteForByte`
  (pre-P8 name),
  `TestStatusAnswerNarrationOnRoutingAndZeroCore`,
  `TestStatusAnswerNarrationOnUnconfiguredLibrary503`,
  `TestStatusAnswerNarrationOnNoCoreOrigin503` (inverted pre-P8 name;
  the body pins the origin-free local 200),
  `TestStatusAnswerNarrationOnBudgetExpiryAnswersRetryable503`,
  `TestStatusAnswerNarrationOnGateMatrix`,
  `TestStatusAnswerNarrationOnDenyBranchShapePinned`,
  `TestZeroCore_StatusAnswerNarrationClaim`,
  `TestStatusAnswerNarrationParityVsLibraryStandalone`,
  `TestStatusAnswerNarrationParityVsCoreForward` (pre-P8 name),
  `TestStatusAnswerNarrationOnUsesNoDefaultClient`); in `cmd/eshu-api/`
  (`TestBootStatusAnswerNarrationAndAskMatrix`,
  `TestBootStatusAnswerNarrationCollisionGuardFailsClosed`). Rollback is
  unsetting `ESHU_API_STATUS_COMPUTE`; no data migrates.

## Pins

Seven deliberate core pins, each recorded byte-identical at the core
HEAD `eshu-hq/eshu#e504e328a7` and re-verified in-lane with zero
drift since its merge (no commits touching any pin file between its
merge and `e504e328a7`):

- `SecretsIAMReadAdmission v0`, recorded in
  `contracts/secretsiam-read-admission.md` at the core merge
  (`eshu-hq/eshu#10537`): covers the 5 secrets/IAM rows. The S3
  external-principal grant leg stays OUT and unpinned; on a
  core-served call core blends it from the handler's own
  `GrantPosture` handle (nil-safe: the section omits instead of
  failing the rollup). Post-P8 dest never forwards, so on the
  flag-on local terminal the pinned library handler blends it over
  the dest graph adapter instead (see the amendment above); the pin
  still does not cover it.
- `StatusGovernanceReadAdmission v0`, recorded in
  `contracts/status-governance-read-admission.md` at the core merge
  (`eshu-hq/eshu#10538`): covers the governance row's Summary leg;
  the snapshot leg rides the already-recorded `StatusReadAdmission
  v0`.
- `StatusHostedReadinessReadAdmission v0`, recorded in
  `contracts/status-hosted-readiness-read-admission.md` at the core
  merge (`eshu-hq/eshu#10538`): covers the hosted-readiness row's
  graph legs (repository count, workload-leftovers detection); the
  snapshot leg rides `StatusReadAdmission v0`. The `GraphBackend`
  selector and the Detect algorithm stay config/callee, OUT.
- `IaCReadAdmission v0` (`contracts/iac-read-admission.md`,
  `eshu-hq/eshu#10455`): covers the 5 IaC rows. The unused pin
  methods on these routes (the `Run`/`Summary`/Reachability trio
  legs the routes do not admit through) stay unconsumed.
- `MetricsReadAdmission v0`
  (`contracts/metrics-read-admission.md`, `eshu-hq/eshu#10440`):
  covers the metrics row; the code-graph-metrics POST stays outside
  the pin and terminates in the Wave-7 G-a lane (see
  `contracts/code-graph-termination.md`).
- `SemanticSearchReadAdmission v0`
  (`contracts/semantic-search-read-admission.md`,
  `eshu-hq/eshu#10443`): covers the semantic row.
- `TerraformDriftReadAdmission v0`
  (`contracts/terraform-drift-read-admission.md`,
  `eshu-hq/eshu#10442`): covers the terraform findings row.

The lane consumes only these narrow pins and cites no shared-port
pin; no other family may cite these pins as coverage. Recording a
pin whole never authorizes terminating routes beyond the 16: the
two drift routes terminate in the Wave-4 Drift lane (see
`contracts/cloud-runtime-drift-termination.md`), the
code-graph-metrics POST terminates in the Wave-7 G-a lane (see
`contracts/code-graph-termination.md`), and the IaC legs outside the
W3 IaC-6 slice, the index-status Neo4j-count legs, the impact
packet, and the suppressions mutation stay outside this lane with
per-route reasons — each terminated in its own lane or on the
catch-all local 503; post-P8 nothing stays relay. (`GET /api/v0/iac/resources`
terminated natively in the W3 lane on its supplemental SearchActive
pin — see `contracts/iac-read-admission.md`.) The G-a absorption is
pinned by `TestW8aWaveNeverAbsorbsGraphMetrics`. The forward terminal
(`serveW8aTerminated`) does no direct-store serving (no
`*WithReadStore`/`*WithQueryer` satisfier): since ADR-0002 Phase P8
(`#818`) it fails closed with the locally written 503 and holds no
core transport (`forwardToCore` no longer exists in non-test code;
zero outbound core HTTP calls). The flag-on local terminals on the W8a wave are
the exceptions: the five secrets/IAM reads in the amendment above
(`ESHU_API_SECRETS_IAM_COMPUTE`), `POST
/api/v0/terraform/config-state-drift/findings`
(`ESHU_API_TERRAFORM_DRIFT_COMPUTE`,
`contracts/terraform-drift-compute.md`,
`docs/decisions/terraform-drift-census.md`), `POST
/api/v0/aws/runtime-drift/findings`
(`ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE`, in the amendment above), the
three status rows under their own census (`ESHU_API_STATUS_COMPUTE`,
`docs/decisions/status-read-census.md`, including `#282`
`GET /api/v0/status/answer-narration` in the amendment above), and `GET
/api/v0/metrics/timeseries` (`ESHU_API_METRICS_COMPUTE`,
`docs/decisions/metrics-census.md`); the remaining five wave rows
(semantic search and the four replatforming routes) run their own
terminate handlers when their own compute flags are off, which fail
closed with the locally written 503 (no forward model remains).
(Sibling shipped flag-on local terminals
outside W8a are the six documentation GETs behind
`ESHU_API_DOCUMENTATION_COMPUTE` on the D4 wave in
`contracts/d4-native-next.md`, and the five IaC routes behind
`ESHU_API_IAC_COMPUTE` inside `RequireAuth` in
`contracts/iac-read-admission.md`.)

## Serving

- Shared-key (`AllScopes`) callers on the terminated terminal answer
  on the native lane:
  the family authorizer (`authorizeW8aSharedKey`) runs first, then
  since ADR-0002 Phase P8 (`#818`) the shared-key leg answers the
  locally written 503 `backend_unavailable` through
  `writeError`/`writeJSON` with zero core contact
  (`serveW8aTerminatedAs`, `api/w8a_terminate.go:80-101`) — there is
  no forward transport (`forwardToCore` no longer exists in
  non-test code). The transport wording of the D-wave ruling (method,
  path, query, body, negotiation headers, and credential crossing
  intact with unmodified core bytes back) is pre-P8 history, not
  this leg: nothing crosses to core. The byte-parity tests
  (`TestW8aGetTerminatedMatchesRelayByteForByte`,
  `TestW8aPostTerminatedMatchesRelayByteForByte`, both pre-P8 names) compare the
  terminated local 503 against the catch-all dispatch local 503
  across the fragment-documented outcomes (200, 400, 403, 404,
  fixed-message 500, core 503 permanent, retryable 503 with
  `Retry-After`, 504, unfollowed redirect) in both negotiated
  envelopes — two local 503s, never a core round-trip — plus
  `TestW8aRouteSpecificParity` for the route-specific legs
  (posture-summary grant section present AND graph-read-error
  503/504, semantic `pending_search_vector` cause, terraform
  double-guard page AND capability 403, metrics allow-list 403,
  IaC scoped-empty pages, governance Summary 503 shape,
  hosted-readiness count AND unknown-backend legs,
  answer-narration override on AND off).
- Foreign credential classes — scoped API tokens (`Bearer [REDACTED]`,
  any non-key bearer), OIDC bearers (`Bearer eyJ...` carrying an OIDC
  `iss`), browser sessions (`eshu_session` / `__Host-eshu_session`
  cookies) — answer the local 401 at the gate with zero core contact
  (post-P8 there is no relay leg; `TestW8aWaveRelayExplicitForUnresolvableIdentities`
  pins 401 with upstream hits = 0 on every W8a route, despite its
  pre-P8 name). Under `ESHU_API_UNIFIED_AUTH=1` with resolvers wired,
  `serveUnifiedGate` resolves them in-process via
  `coreserve.WrapCoreAuth` — still zero core contact, never a relay.
- Credential-less callers — and junk-cookie carriers, per the D2
  follow-up lesson — get the standing dest 401 with zero core
  contact. No public carve-out exists in this lane: every route
  stays inside RequireAuth, and keyless callers keep the 401.
- Exactly one family authorizer allow per terminated call
  (`TestW8aAuthorizerCountersPinned`); the deny branch stays
  observable (`TestW8aDenyBranchShapePinned` pins its 403 shape with
  zero core contact). Zero core calls per terminated call — no relay,
  no retry, no second fetch (the parity tests assert upstream
  hits = 0; the latency gate bounds the overhead at 1.50x of the
  in-process reference).

## D0 / wiring evidence

- `TestW8aWaveFrozen`: the wave is exactly the 16 pinned W8a
  reads; nothing else may enter it silently.
- `TestW8aWaveAheadOfRelay` (pre-P8 name) (+ slash spellings): shared-key calls
  file their dispatch on the native lane ahead of the catch-all
  dispatch (post-P8 there is no generic proxy) with the local 503
  and `outcomeLocal503` filing — nothing is forwarded.
- `TestW8aTerminated_ForwardsCallerBytes` (pre-P8 name; the body is
  the truth): the test pins the local 503 and the caller
  correlation ID echoed on the answer — no method, path, query,
  credential, or body crosses anywhere.
- `TestW8aAuthorizerCountersPinned`: one allow judgment on the
  called family per terminated call, none on neighbors.
- Latency: `BenchmarkW8aTerminatedRead` per wave family vs
  `BenchmarkW8aRelayRead` (pre-P8 name; both sides answer locally), gated by
  `scripts/measure-w8a-latency.sh` (fail past 1.50x).
- Spec scope as the lane shipped: 16 newly mounted operations and 16
  disclosed absences (mounted 180 -> 196, absent 11 -> 27). The
  absences are gone since (see "Spec posture").
- Core-pin frozen tests enforced core-side at their merges and
  re-gated satellite-side at `e504e328a7` by `check-parity.sh`
  (method-set + wire-shapes per family); the recorded-pin contract
  tests ride the same parity gate.

## Spec posture

The served OpenAPI document includes the W8a routes, pinned by
`TestSpec_ServesW8aWave` (`openapi/spec_w8a_test.go`). The lane first
shipped them as disclosed absences; serving the full route surface
from the spec file replaced that.

## Rollback

Rollback: remove the `s.registerW8aWave(mux)` call in
`routes()` (or this lane's files); the 16 routes fall through to the
catch-all `/api/` dispatch, which answers the locally written 503
(post-P8 there is no generic relay and no relay disclosure to
re-add). No data migrates and no other family moves.
