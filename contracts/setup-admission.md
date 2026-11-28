# Setup wizard admission contract

Versioned admission-contract port for the first-run setup wizard
mutations at `POST /api/v0/auth/setup/claim`, `POST
/api/v0/auth/setup/admin`, and `POST /api/v0/auth/setup/mfa` (plus the
public pre-auth `GET /api/v0/auth/setup-state`) (Refs
`eshu-hq/eshu#8872`). The API handler keeps the HTTP shape below and
calls this port; the core-owned Postgres implementation satisfies it.
The wizard mutations persist through explicit core admission; `eshu-api`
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

### Terminated GET (D10)

The setup-state GET terminates in `api/setup_terminate.go` via the
dest-side `SetupNeeded` port: the single seal-signal method of the
frozen SetupAdmission v0 5-method set
(`contracts/upstream/setup_admission_contract_test.go`), satisfied
in production by a core-fetching adapter over D0-proven transport
(one anonymous GET of the canonical core setup-state route — the
twin spelling never crosses — no retry). Dest synthesizes the 200
from the port (`needs_setup` plus the `bootstrap_mode` echo, same
keys and order as the core `SetupStateResponse`); parity past this
lane is semantic (decoded keys), not byte-for-byte, and the
C-c1 byte-relay proofs for this route are superseded by the
termination proof box in `api/setup_terminate_test.go`:

- Sealed box: the three POSTs keep their relayed 410s (dest
  synthesizes none) while the GET answers the dest-synthesized 200
  with `needs_setup:false`
  (`TestSetupTerminated_SealedStateBox`).
- Fail-closed mapping: any non-200 core answer (the 500 store
  failure, the defensive 410), an unreadable body, or a missing
  `needs_setup` key answers the permanent local 503
  `backend_unavailable` — never a 410, never a relayed failure
  (`TestSetupTerminated_CoreErrorFailsClosed`). A missing seal key
  defaults to 503, never to a sealed `false`.
- Single-hit, no retry: dead-core, caller-cancel, unconfigured
  origin, and sealed/concurrent-409 POST cases each prove exactly
  one upstream hit with no `Retry-After`
  (`TestSetupTerminated_DeadCoreIs503WithoutRetry`,
  `TestSetupTerminated_CanceledContextFailsClosedWithoutRetry`,
  `TestSetupTerminated_UnconfiguredOriginFailsClosed`, plus the
  re-run POST proofs).
- No credential on the fetch: the caller `Authorization` value —
  key or bogus — never crosses (the adapter builds an anonymous
  request), the dest shared key is never injected, and the twin
  spelling fetches the canonical core path
  (`TestSetupTerminated_OpenStateSemanticParity`,
  `TestSetupTerminated_SlashTwinUsesCanonicalFetch`,
  `TestSetupTerminated_SlashTwinSubtree`,
  `TestSetupTerminated_V1AliasTerminates`). The caller `Accept`
  value crosses on the anonymous fetch (forwarded, never judged:
  core answers the fixed two-key shape regardless), and the parity
  test asserts it arrives. Envelope negotiation (eshu-hq/eshu-api#66)
  does not apply to this synthesized 200: dest renders the flat
  two-key shape exactly like the core `handleState` it replaces (core
  `WriteJSON`, no negotiation), in both negotiated shapes
  (`TestEnvelopeNegotiation_SetupStateFlatBothShapes`). Dest never
  wraps it into `{data, truth}` — same rule as every native lane.
- Deep-path disclosure: the Go trailing-slash twin is a subtree
  pattern, so deeper spellings (e.g. `/setup-state/extra`) also
  terminate with a synthesized 200 from the canonical fetch rather
  than the 404 the core `Mount` would answer. Same boolean seal
  signal, no new route, no new surface — pinned by
  `TestSetupTerminated_SlashTwinSubtree`.
- Body-non-logging and telemetry extension without renames: one
  closed-label log line per request, no credential bytes; the family
  files the existing `setup`/`native` lane with the closed outcome
  vocabulary (`core_ok`, `local_503`) plus the port-fetch core
  latency, and no authorizer judgment (the route is public)
  (`TestSetupNative_CredentialBodyNeverLogged` for the POST secrets,
  `TestSetupTerminated_TelemetryExtended` for the GET).

Dest keeps no setup state on the terminated path either: no
`SetupNeeded` cache (the adapter is request-scoped; repeat GETs
fetch again), no dest-side gate, and no synthesized 410. Fail-closed
is total: unconfigured store answers 503, never 410 — mirroring the
core's own `ready()` 503 when its store is unavailable.

#### Flag-ON local source (G1 third leaf, eshu-hq/eshu-api#195)

Everything above describes the flag-OFF lane, and it stays true:
OFF still fetches the seal from the core origin and copies the
`bootstrap_mode` echo from that fetch. Flag ON
(`ESHU_API_AUTH_COMPUTE`, default OFF) switches the same two
route spellings to `serveSetupStateLocal`, which reads the seal
from the already-wired reader-role PG store over the frozen
`SetupNeeded` port — one `SELECT EXISTS` point query over
`identity_bootstrap_credentials` in the fixed `default`/`default`
bootstrap slot, selecting no credential column — and echoes the
deployment `bootstrap_mode` from `ESHU_AUTH_BOOTSTRAP_MODE`
(empty reads as the generated default; anything outside the closed
enum refuses the boot; the variable is read only under the flag).
The mode rides the 200 verbatim and gates nothing, exactly like
the core echo the OFF lane copies.

The ON lane keeps every terminated-path guarantee above with two
disclosed source changes: the seal comes from the local row
instead of the core fetch (a store outage answers 503 where OFF
would answer 200-via-core; a dead core answers 200 where OFF
would 503 — both fail-closed, both `backend_unavailable`), and
the mode comes from deployment config instead of the fetch. Same
flat two-key 200, same no-`Cache-Control` posture (the seal is
never cached), same never-410, same single-read no-retry shape,
same `setup`/`native` family — the success outcome files
`local_ok` instead of `core_ok`, since no core answered. The POST
trio is untouched by the flag: every mutating route still
forwards to the core and the core still re-checks the seal on the
primary per request.

### Terminated-writer trio (W7 writers)

The three credential POSTs terminate natively as writers (Refs
`eshu-hq/eshu-api#114`, core writer record `eshu-hq/eshu#10531`),
with re-implementation forbidden: reaching the seal signal dest-side
for a mutation would require parsing credential bodies, which this
lane never does. The transport stays HTTP write-through — method,
path, query, headers, and opaque body forward to the same core
route, core bytes come back unmodified with exactly one forward
attempt and no retry — while ownership and proof move to the
family: the trio files its dispatch on the native lane ahead of the
generic proxy (`TestSetupWriter_TerminatesAheadOfRelay`, the
swap-mutant detector), and the dest-local answer (unconfigured
origin) files `local_503` on the native lane
(`TestSetupWriter_NilCore503Filed`). Every C-c1 proof re-runs
unchanged — the sealed core's three 410s relay byte-for-byte
(`TestSetupNative_SealedStateSuite`), credential bodies cross as
opaque bytes never parsed, logged, or telemetered
(`TestSetupNative_CredentialBodyNeverLogged`), dest never injects
its shared key (`TestSetupNative_NoSharedKeyInjection`), the core's
`Set-Cookie` and one-time recovery-code answers relay unmodified, a
forwarded POST is never retried
(`TestSetupNative_DeadCoreIs503WithoutRetry`,
`TestSetupNative_SealedCoreSingleHit`,
`TestSetupNative_CanceledContextFailsClosedWithoutRetry`,
`TestSetupNative_WriteThroughRelaysCoreBytes`), and a wrong
bootstrap credential relays the core's single 401 with no added
signal (`TestSetupNative_Indistinguishable401`) — and the
native-vs-relay differential pins the full matrix byte-for-byte
(200s, password-floor 400, indistinguishable 401, sealed 410 x3,
MFA winner codes plus concurrent-loser 409, 500, permanent 503
plus retryable `Retry-After` relay, unfollowed redirect) in both
negotiated shapes (`TestSetupWriter_MatchesRelayByteForByte`).
No pre-fetch invents upstream contact: no `SetupNeeded` or
setup-state call precedes any POST, the upstream method and path are
the writer route itself, and the claim/admin/mfa legs prove
exactly one hit (`TestSetupNative_SealedCoreSingleHit`,
`TestSetupWriter_TerminatesAheadOfRelay`).

Scope honesty: label the POSTs terminated-writers (HTTP
write-through transport, W7 writers) and the GET
terminated-via-`SetupNeeded` — not removal-ready either way. Dest
holds no setup gate and resolves no caller identity on the POSTs;
the trust boundary there is the forwarded bootstrap-credential proof
plus the core-side seal, exactly as on the monolith. Exactly-once
needs no dest machinery here: claim is replayable, admin is
repeatable pre-seal, and only the MFA seal is exactly-once — the
core's advisory-locked critical section decides the winner, dest
forwards twice and relays both core answers at worst
(`TestSetupNative_ParallelWriteThrough`). This carve-out expires at
the flip/removal review: Setup option-C transport plus carve-out
retirement needs a later arbiter review before core Setup removal.
Proved, not faked: the MFA step's issued browser session is usable
through dest end to end — the `__Host-eshu_session`/`eshu_session`
cookie the core issues is the session-cookie shape the D8 gate
recognizes, so it relays explicitly for core judgment instead of
taking a dest 401
(`TestSetupMFAIssuedSessionUsableThroughD8`). Dest itself still
resolves no session until the terminating resolver lands (arbiter
TBD5-resolver); the live session judgments stay core-side.

Audit parity: governance audit stays core-side on forwarded
requests. The in-tree setup handlers emit audit
(`setup_claimed`, `setup_admin_password_set`, `setup_completed`,
and every denied cause including the concurrent-completion 409)
from inside the core handlers that still run on every forwarded
request, so write-through keeps every audit event core-side with no
gap. Dest emits none. A family whose handlers emit audit must never
be re-implemented dest-side without a versioned audit-append
contract; this lane re-implements no mutation — and the terminated
GET re-implements no audit either, because the core state handler
it replaces emits none (`handleState` runs no `auditSetup`).
`scripts/check-parity.sh` gates the lane with the no-core-import
proof (`go list -deps` over the runtime packages must show no
`eshu-hq/eshu` import) alongside the carve-out, sealed-state, 401,
no-retry, and body-non-logging proofs above.

Telemetry: the family stays `setup` on the existing `native` lane —
extended, not renamed. The terminated GET files the closed outcome
vocabulary (`core_ok` on a resolved seal, `local_503` on any closed
failure) plus the port-fetch core latency; the writer trio files
`local_503` on the dest-local answer (unconfigured origin) and the
forwarded legs file through the shared forward path, on the native
lane in both cases (`TestSetupWriter_NilCore503Filed`,
`TestSetupWriter_TerminatesAheadOfRelay`). No authorizer judgment
is filed on this family (the routes are public).
(`TestSetupTerminated_TelemetryExtended`).

Latency: `docs/setup-latency.md` records the before/after on all
four routes (stub-core medians, 1.50 bound): the terminated GET is
no slower than the write-through it replaces, and the claim POST is
unchanged transport. `scripts/measure-setup-latency.sh` gates both
legs in CI via `.github/workflows/read-latency.yml`.

OpenAPI: no fragment ported in this lane (satellite-design Decision
5(c) recorded N/A). The core setup fragment
(`go/internal/query/openapi/paths/auth/setup.go`) marks every
operation `"security": []` — public pre-auth documentation — while
the dest-served `GET /api/v0/openapi.json` serves pre-auth like
core (Refs eshu-hq/eshu-api#164), so porting the fragment would
publish setup internals on the public document. The served dest
spec therefore still covers exactly the
previously landed families; setup routes stay relayed-from-core for
spec purposes permanently: the eshu-hq/eshu-api#44 follow-up resolves
the posture question in favor of core-side (no later lane moves the
fragment, no expiry review). The four core operations all carry
`"security": []`, while `GET /api/v0/openapi.json` serves pre-auth
like core (`api/router.go`, pinned by
`TestOpenAPINative_ServesKeylessAndJunkKey`; Refs
eshu-hq/eshu-api#164): porting the fragment would publish setup
internals on the public document beyond the four arbiter-approved
setup routes (`api/setup.go` route consts plus the terminated GET in
`api/setup_terminate.go`). Wizard clients never read the dest spec —
the POSTs are pure HTTP write-through and the GET synthesizes the
same core shape — so the fragment is discoverability-only. Pinned by
`TestSetupSpecPosture_StaysCoreSide`: the four setup routes answer
without a credential while the spec likewise answers 200 pre-auth
(Refs eshu-hq/eshu-api#164), and the authed document carries no
setup path keys and no `"security"` markers.

Rollback: additive. Revert this lane's dest commit (or re-pin the
prior digest) and the four setup routes fall back to the generic
byte-relay — where they answer dest 401s until the carve-out
returns. The terminated GET specifically restores the C-c1
write-through commit. No core change, no migration, no flag; no
dest-side setup state exists to unwind (the port adapter is
request-scoped).
