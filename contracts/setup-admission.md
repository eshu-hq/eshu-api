# Setup wizard admission contract

Versioned admission-contract port for the first-run setup wizard
mutations at `POST /api/v0/auth/setup/claim`, `POST
/api/v0/auth/setup/admin`, and `POST /api/v0/auth/setup/mfa` (plus the
public pre-auth `GET /api/v0/auth/setup-state`) (Refs
`eshu-hq/eshu#8872`). The API handler keeps the HTTP shape below. The
frozen port backs the flag-ON setup-state read (over `SetupNeeded`);
the POST trio rides the G5b library lane under the same flag. No leg —
flag off or on — contacts the core, so no core admission runs for
these routes while the lane answers locally. `eshu-api`
never takes a direct table handle.

## Version

`SetupAdmissionContractVersion = "v0"`, with the port defined as:

```go
type SetupAdmission = SetupStore
```

Both lines are vendored verbatim in
`contracts/upstream/setup-wire-shapes.txt`, with the surrounding
contract comment, the `SetupStore` port, and the input/owner/response
shapes. The frozen method set is `frozenSetupAdmission` in
`contracts/upstream/setup_admission_contract_test.go`
(5 methods: `SetupNeeded`, `VerifyBootstrapCredential`,
`ResolveSetupOwner`, `RotateSetupPassword`, `CompleteSetupMFA`).

## HTTP shape

The operator-facing wizard bodies and results, vendored
verbatim in `contracts/upstream/setup-wire-shapes.txt`:

- Claim: submitted plaintext username/password checked against the
  sealed bootstrap credential envelope. A wrong guess answers 401 with
  no signal distinguishing missing, consumed, or mismatched
  credentials, so instance state cannot be probed.
- Admin: new administrator password (server-side 12+ character floor)
  rotated in the same store-layer transaction that revokes the prior
  credential.
- MFA: caller-hashed recovery codes rotated with the MFA factor while
  the bootstrap envelope is permanently consumed in one
  advisory-locked critical section; a concurrent winner answers 409
  for the loser rather than claiming success for unusable codes.
- Every mutating route re-checks `SetupNeeded` and fails closed with
  410 Gone once the wizard is sealed.
- Unconfigured handler (nil or typed-nil store unwrapped to nil): 503.

## Enforcement

`TestSetupAdmissionContractIsVersioned` pins the version and the
frozen method set; the wiring identity test pins the exact injected
port. A renamed, added, removed, or re-signed method fails the frozen
test until the list is deliberately updated; bump
`SetupAdmissionContractVersion` alongside (manually — the bump is
convention, the frozen list is the enforcement), and this repository
records the new pin before consuming it.

## Native dispatch (D10 terminated GET plus W7-writers trio)

The four setup wizard routes are the arbiter-approved carve-out
(C-c1 APPROVED on `eshu-hq/eshu#9669`, strict; graduated to
D8-grade public-route handling on the satellite D10 wave, arbiter
APPROVED-WITH-CONDITIONS): `api/router_auth.go` registers the explicit
routes outside `RequireAuth`, ahead of the generic proxy —

- `GET /api/v0/auth/setup-state` — terminates dest-side via the
  `SetupNeeded` port (see below),
- `POST /api/v0/auth/setup/claim`,
- `POST /api/v0/auth/setup/admin`,
- `POST /api/v0/auth/setup/mfa` — terminate natively as writers
  (see `api/setup.go`),

— each plus the trailing-slash twin on its route's handler, so the
family is never split across dispatch paths. No other `/api/*`
route leaves `RequireAuth` in this lane: the carve-out is exactly
these four. Registration mirrors the core's own posture exactly:
these four paths are the `publicHTTPPaths` bypass entries in
`go/internal/query/auth.go` (see `go/internal/query/setup_handler.go`
`SetupHandler.Mount`, `go/cmd/api/setup.go` `CompleteSetupMFA`
atomic envelope, `go/cmd/api/CUTOVER_OWNERSHIP.md` Setup rows).

### Terminated setup-state GET (D10, post-P8)

The setup-state GET terminates in `api/setup_terminate.go` with zero
core contact on every leg: `serveSetupStateRouted`
(`api/setupstate_compute.go`) reads the G1-G7 compute flag per
request, and with the flag off calls `serveSetupState`, which files
`local_503` on the native lane and writes the permanent local 503
`backend_unavailable` through `writeError`/`writeJSON` — never a
410, never a relay, in both negotiated shapes. The pre-P8
core-fetching adapter is gone; the termination proof box in
`api/setup_terminate_test.go` pins the local 503 with zero upstream
hits under its historical names:

- Sealed box: all eight spellings (the GET plus its twin, and the
  three POSTs plus their twins) answer the permanent local 503 —
  dest synthesizes no 200 and relays no 410
  (`TestSetupTerminated_SealedStateBox`).
- Fail-closed mapping: every closed shape answers the permanent
  local 503 `backend_unavailable` — never a 410, never a relayed
  failure, never `Retry-After`
  (`TestSetupTerminated_CoreErrorFailsClosed`).
- Zero upstream contact, no retry: dead-core, caller-cancel, and
  unconfigured-origin cases each prove zero upstream hits
  (`TestSetupTerminated_DeadCoreIs503WithoutRetry`,
  `TestSetupTerminated_CanceledContextFailsClosedWithoutRetry`,
  `TestSetupTerminated_UnconfiguredOriginFailsClosed`).
- No credential crosses: there is no outbound request to carry one —
  the dest shared key is never injected and no caller value is
  forwarded anywhere (`TestSetupTerminated_OpenStateSemanticParity`).
  The 503 answers in both negotiated shapes: the envelope error
  section for envelope callers, the plain `error_code` shape
  otherwise (`TestEnvelopeNegotiation_SetupStateFlatBothShapes`,
  `TestSetupTerminated_UnconfiguredOriginFailsClosed`). Dest never
  wraps a seal into `{data, truth}` — same rule as every native lane.
- Deep-path disclosure: the Go trailing-slash twin is a subtree
  pattern, so deeper spellings (e.g. `/setup-state/extra`) also
  terminate with the local 503 rather than the 404 the core `Mount`
  would answer. Same route, no new surface — pinned by
  `TestSetupTerminated_SlashTwinSubtree`. The slash twin and the v1
  alias terminate on the same local 503
  (`TestSetupTerminated_SlashTwinUsesCanonicalFetch`,
  `TestSetupTerminated_V1AliasTerminates`).
- Body-non-logging and telemetry extension without renames: one
  closed-label log line per request, no credential bytes; the family
  files the existing `setup`/`native` lane with the closed outcome
  vocabulary (`local_503` on every closed answer, `local_ok` on the
  flag-ON 200 below — never a core outcome, since no core answers),
  and no authorizer judgment (the route is public)
  (`TestSetupNative_CredentialBodyNeverLogged` for the POST secrets,
  `TestSetupTerminated_TelemetryExtended` for the GET).

Dest keeps no setup state on the terminated path either: no
`SetupNeeded` consultation on the OFF leg, no dest-side gate, no
synthesized 200 and no 410. Fail-closed is total.

#### Flag-ON local source (G1 third leaf, eshu-hq/eshu-api#195)

Everything above describes the flag-OFF lane, and it stays true:
OFF writes the local 503 and fetches nothing — no seal, no mode —
from anywhere. Flag ON (`ESHU_API_AUTH_COMPUTE`, default OFF)
switches the same two route spellings to `serveSetupStateLocal`,
which reads the seal
from the already-wired reader-role PG store over the frozen
`SetupNeeded` port — one `SELECT EXISTS` point query over
`identity_bootstrap_credentials` in the fixed `default`/`default`
bootstrap slot, selecting no credential column — and echoes the
deployment `bootstrap_mode` from `ESHU_AUTH_BOOTSTRAP_MODE`
(empty reads as the generated default; anything outside the closed
enum refuses the boot; the variable is read only under the flag).
The mode rides the 200 verbatim and gates nothing.

The ON lane keeps every terminated-path guarantee above: the seal
comes from the local row (a store outage answers 503; a successful
read answers the flat two-key 200 — both fail-closed shapes are
`backend_unavailable`), and the mode comes from deployment config.
Same flat two-key 200 (via the existing `writeJSON`, never wrapped
into `{data, truth}`), same no-`Cache-Control` posture (the seal is
never cached), same never-410, same single-read no-retry shape,
same `setup`/`native` family — the success outcome files
`local_ok`, since no core answered. No request reaches the core on
either leg. The POST trio rides the same flag the other way (see
the writer trio below): OFF answers the local 503 on every
mutating route, ON serves the G5b library write lane.

## Wire framing (`eshu-hq/eshu-api#716`, post-P8)

Since ADR-0002 Phase P8 (`#818`) there is no relay leg on these
four routes: flag off fails closed with the locally written `503
backend_unavailable` (OFF via `writeError` through `writeJSON`),
and flag on serves the local lane — the flat two-key 200 through
`writeJSON` on the setup-state GET, the G5b library write lane on
the POST trio. The OFF legs and the GET's ON 200 are single
buffered writes: over HTTP/1.1 net/http frames each with
`Content-Length` and no `Transfer-Encoding` at or below 2048 bytes
of body as written, `Transfer-Encoding: chunked` with no
`Content-Length` above 2048 bytes (2049 B and up — exactly 2048 B
still carries `Content-Length`). The flag-off 503 carries
`Content-Length` for ordinary requests, but it echoes the caller's
correlation ID (`X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed
per `api/auth.go` `CorrelationID`), so a very long
correlation id pushes that same 503 past the buffer and it goes out
chunked. HEAD is the exception: it carries neither `Transfer-Encoding`
nor a body — `Content-Length` the buffered write produced at or below
2048 bytes, and neither `Content-Length` nor `Transfer-Encoding` above
2048 bytes (net/http never chunks a HEAD response). A served G5b library
answer streams through the lane's
passthrough writer, so its framing follows the library's own
writes; the lane's own 503 legs (unmounted mux, post-expiry
outcome-unknown) are buffered single writes under the same size
rule. The OFF-leg 503s carry no `Retry-After`.

### Terminated-writer trio (W7 writers)

The three credential POSTs terminate natively as writers (Refs
`eshu-hq/eshu-api#114`, core writer record `eshu-hq/eshu#10531`),
with re-implementation forbidden on the native lane: reaching the
seal signal dest-side for a mutation would require parsing
credential bodies, which the native lane never does (the flag-ON
leg serves the G5b library write lane instead, which judges and
parses as its own contract — see below). Since ADR-0002 Phase P8 (`#818`) the write-through
transport is gone: with the flag off every trio spelling answers the
permanent local 503 `backend_unavailable` through
`writeError`/`writeJSON` with zero core contact
(`TestSetupWriter_TerminatesAheadOfRelay` (pre-P8 name) pins all six spellings at
503 with zero upstream hits, `TestSetupWriter_NilCore503Filed` pins
the `local_503` filing), and the native-vs-relay differential pins
both legs fail-closed 503 and identical
(`TestSetupWriter_MatchesRelayByteForByte` (pre-P8 name)). With the flag on the
trio rides the G5b write lane (`serveAuthG5Routed` over the
`identity_write` library mux, `api/auth_g5_seam.go`): the library
serves the write and dest files the write-lane outcome, or answers
the same local 503 when the mux is unmounted — still zero core
contact, never a fallback. Credential bodies stay opaque on the
local legs — never parsed, logged, or telemetered
(`TestSetupNative_CredentialBodyNeverLogged`) — and dest never
injects its shared key, because there is no outbound request to
carry it (`TestSetupNative_NoSharedKeyInjection`). No pre-fetch
invents upstream contact: no `SetupNeeded` or setup-state call
precedes any POST (`TestSetupWriter_TerminatesAheadOfRelay` (pre-P8 name)).

Scope honesty: label the POSTs terminated-writers (local-503
transport post-P8, W7 writers) and the GET terminated-local — not
removal-ready either way. Split by leg. OFF: dest holds no setup
gate and resolves no caller identity on the POSTs — the OFF leg
answers the local 503 with zero core contact, runs no trust
decision, judges no credential, and mutates nothing. ON: the trio
is routed by `authG5Seam` to the G5b library (`serveAuthG5Routed`
over the `identity_write` library mux, `api/auth_g5_seam.go`),
which judges every credential class itself
(`api/auth_g5b_wave.go:23-32`): it verifies the bootstrap
credential (a wrong password answers 401), enforces the seal (410
once sealed), performs the claim/admin/MFA writes, decides the MFA
winner (one 200, the losers 401/409/410), and mints a session that
resolves for later writes — all with zero core contact, as the
file's own writer-trio paragraph above already states ("rides the
G5b write lane ... the library serves the write"). On neither leg
is the core-side seal consulted, because no request reaches the
core. This carve-out expires at the flip/removal review: Setup
option-C transport plus carve-out retirement needs a later arbiter
review before core Setup removal. Proved per leg, not family-wide:
`TestSetupMFAIssuedSessionUsableThroughD8`
(`api/setup_terminate_proof_test.go:112-163`) builds a default
flag-OFF server, so it pins only the OFF leg — the MFA POST
answers the local 503, a presented session cookie reaches no core,
and there are zero upstream hits. The ON behavior is proved by the
G5b wizard and contention fixtures
(`TestFixture_AuthG5bSetupWizardEndToEnd`,
`TestFixture_AuthG5bContention`,
`docs/decisions/auth-g5b-census.md:126-143`). Dest itself still
resolves no session until the terminating resolver lands (arbiter
TBD5-resolver).

Audit parity, per leg: no core-side audit is emitted from these
four routes on either leg. The in-tree core setup handlers (which
emit `setup_claimed`, `setup_admin_password_set`,
`setup_completed`, and every denied cause) never run for this
family — zero upstream hits on every leg — so there is no
core-side audit from these routes. The OFF leg emits no audit event
at all: it answers the local 503 and appends nothing. The ON leg
appends governance-audit rows dest-side on every outcome through
the wired `GovernanceAudit` store: the G5b boot builds
`NewGovernanceAuditStore` over the audit pool through
`authG4AuditStore` (`cmd/eshu-api/auth_g5b_boot.go`), and the
census records the setup rows #367 (claim), #366 (admin), and #368
(MFA) on every outcome, with the differential comparing the
appended rows on both sides
(`docs/decisions/auth-g5b-census.md:94-124`;
`TestAuthG5bAuditAppendSurvivesExpiredRequest` in
`cmd/eshu-api/auth_g5b_boot_test.go:248-282` pins the decorator
append and its counting). A family whose handlers emit audit must
never be re-implemented dest-side without a versioned audit-append
contract; this lane carries one on the ON leg through the G5b
audit wiring — and the terminated GET re-implements no audit
either, because the core state handler it replaced emitted none
(`handleState` runs no `auditSetup`). `scripts/check-parity.sh` gates the lane with the
no-core-import proof (`go list -deps` over the runtime packages
must show no `eshu-hq/eshu` import) alongside the carve-out,
sealed-state, no-retry, and body-non-logging proofs above.

Telemetry: the family stays `setup` on the existing `native` lane —
extended, not renamed. The terminated GET files the closed outcome
vocabulary (`local_503` on every OFF answer and every ON failure,
`local_ok` on the ON 200) with no core latency ever filed; the
writer trio files `local_503` on every leg it answers locally (OFF
always, ON when unmounted), and the served G5b library answers file
through the write lane's outcome filing — on the native lane in all
cases (`TestSetupWriter_NilCore503Filed`,
`TestSetupWriter_TerminatesAheadOfRelay` (pre-P8 name)). No authorizer judgment
is filed on this family (the routes are public).
(`TestSetupTerminated_TelemetryExtended`).

Latency: `docs/setup-latency.md` records the before/after on all
four routes (stub-core medians, 1.50 bound): every leg answers
locally with zero core contact. `scripts/measure-setup-latency.sh`
gates both legs in CI via `.github/workflows/read-latency.yml`.

OpenAPI: no fragment ported in this lane (satellite-design Decision
5(c) recorded N/A). The core setup fragment
(`go/internal/query/openapi/paths/auth/setup.go`) marks every
operation `"security": []` — public pre-auth documentation — while
the dest-served `GET /api/v0/openapi.json` serves pre-auth like
core (Refs eshu-hq/eshu-api#164), so porting the fragment would
publish setup internals on the public document. The served dest
spec therefore still covers exactly the
previously landed families; the served OpenAPI document stays
core-side for the setup paths permanently (no request routing is
relayed — every leg answers locally): the eshu-hq/eshu-api#44 follow-up resolves
the posture question in favor of core-side (no later lane moves the
fragment, no expiry review). The four core operations all carry
`"security": []`, while `GET /api/v0/openapi.json` serves pre-auth
like core (`api/router.go`, pinned by
`TestOpenAPINative_ServesKeylessAndJunkKey`; Refs
eshu-hq/eshu-api#164): porting the fragment would publish setup
internals on the public document beyond the four arbiter-approved
setup routes (`api/setup.go` route consts plus the terminated GET in
`api/setup_terminate.go`). Wizard clients never read the dest spec —
every leg answers locally with zero core contact — so the fragment
is discoverability-only. Pinned by
`TestSetupSpecPosture_StaysCoreSide`: the four setup routes answer
without a credential while the spec likewise answers 200 pre-auth
(Refs eshu-hq/eshu-api#164), and the authed document carries no
setup path keys and no `"security"` markers.

Rollback: the flag only. Reverting this lane's dest commit (or
re-pinning the prior digest) leaves the four setup routes on the
local 503 — OFF answers the locally written 503, ON the local lane —
with zero core contact: since ADR-0002 Phase P8 (`#818`) there is no
byte-relay and no C-c1 write-through to restore (the pre-P8
core-fetching adapter is gone, `api/dispatch.go:38-46`, and
`serveSetupState` in `api/setup_terminate.go:26-31` writes only the
local 503). No core change, no migration; the removed port adapter
needs no unwind and no dest-side setup state exists.
