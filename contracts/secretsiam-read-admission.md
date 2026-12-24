# SecretsIAM read admission contract

Versioned admission-contract port for the secrets/IAM reads (the five
`GET /api/v0/secrets-iam/*` routes) (Refs `eshu-hq/eshu#9669`,
satellite `eshu-hq/eshu-api#100`, core `eshu-hq/eshu#10537`).
Canonical reads persist through explicit core-owned admission
contracts: `eshu-api` keeps the HTTP shape and calls this versioned
port, which the core-owned Postgres stores satisfy jointly, composed
by the consumer. `eshu-api` never takes a direct store handle through
this port. The flag-on findings lane (see "Local serving" below) hands
a `*sql.DB` pool and, for `posture-summary`, a read-only graph reader
to the pinned core library, which composes its own stores.

This is the deliberate pin the W8a lane consumes: the pin
re-declares the five mirrored signatures in this secrets/IAM-scoped
shape instead of embedding or aliasing
`IAMIdentityTrustChainStore`,
`IAMPrivilegePostureObservationStore`, `IAMSecretAccessPathStore`,
`IAMPostureGapStore`, or `IAMPostureSummaryStore`, so no other family
can cite it as coverage.

## Version

`SecretsIAMReadAdmissionContractVersion = "v0"`, with the port defined as:

```go
type SecretsIAMReadAdmission interface {
	ListSecretsIAMIdentityTrustChains(context.Context, IAMIdentityTrustChainFilter) ([]IAMIdentityTrustChainRow, error)
	ListSecretsIAMPrivilegePostureObservations(context.Context, IAMPrivilegePostureObservationFilter) ([]IAMPrivilegePostureObservationRow, error)
	ListSecretsIAMSecretAccessPaths(context.Context, IAMSecretAccessPathFilter) ([]IAMSecretAccessPathRow, error)
	ListSecretsIAMPostureGaps(context.Context, IAMPostureGapFilter) ([]IAMPostureGapRow, error)
	SummarizeSecretsIAMPosture(context.Context, string) (IAMPostureSummary, error)
}
```

The version line, the interface, the one-directional compile-time
mirror assertion, and the surrounding contract comment (narrow by
construction, explicitly OUT, rollback) are vendored verbatim in
`contracts/upstream/secretsiam-read-wire-shapes.txt`. The frozen method
set is `frozenSecretsIAMReadAdmission` in
`contracts/upstream/secretsiam_read_admission_contract_test.go`
(5 methods). The excerpt stops at the mirror assertion: the
composition-only satisfier (`secretsIAMReadAdmission`) and its
`NewReadAdmissionWithReadStore` constructor are minted core-side but
unconsumed by `eshu-api`: the W8a terminated terminal answers the
local 503 (post-P8 there is no forward transport — see
`contracts/w8a-termination.md`), and the local
serving below does not construct that satisfier.

## Local serving

The separate deliberate proof for direct-store serving of the five
reads is the secrets/IAM census and its binding arbiter ruling
(`docs/internal/decisions/secrets-iam-census.md`). Under
`ESHU_API_SECRETS_IAM_COMPUTE` (default off) the five GETs serve a
shared-key caller locally: `coreserve.NewCoreServeMux` at the pinned
module version over the findings reader pool, with zero core calls.
Four are PG-only (`identity-trust-chains`, `posture-gaps`,
`privilege-posture-observations`, `secret-access-paths`).
`posture-summary` (`eshu-hq/eshu-api#271`) also has a graph leg: the
same pinned handler reads the S3 grant-posture section through the
eshu-api read-only graph adapter, which this pin does not cover (see
"Explicitly OUT" below). Every foreign credential class answers the
local 401 at the gate with zero core contact (post-P8 there is no relay
path). With the flag off all five routes fail closed with the
locally written `503 backend_unavailable` (post-P8 there is no forward
leg: `serveW8aTerminated` answers). The
lane needs no configured core origin (there is no origin knob to
configure post-P8).

Wire framing (`eshu-hq/eshu-api#716`, post-P8): since ADR-0002 Phase
P8 (`#818`) there is no relay leg that flushes as it copies, so both
flag legs are single buffered writes with no flush (OFF via
`writeError` through `writeJSON` in `serveW8aTerminated`, ON via the
findings local lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. HEAD is the exception: it carries neither `Transfer-Encoding` nor a body — `Content-Length` the buffered write produced at or below 2048 bytes, and neither `Content-Length` nor `Transfer-Encoding` above 2048 bytes (net/http never chunks a HEAD response). This lane's
parity proofs compare status, headers and body through a recorder,
which is framing-neutral by design; the shared wire mechanism is pinned
over real HTTP/1.1 by `TestDispatchFallbackFramingIsContentLength`, `TestDispatchFallbackFramingFollowsSizeRule`, `TestContentLargeAnswerFramingChunked`, and `TestContentBoundaryAnswerFramingCutover`.

The local errors are a 503 without `Retry-After` while the lane or a
store it needs is not ready, a 503 with `Retry-After: 1` when the
request budget expires with nothing written, and otherwise the
library's own bytes. A caller deadline that expires inside the graph
leg is the library's fixed 500, as core answers
(`contracts/w8a-termination.md`,
`docs/internal/decisions/secrets-iam-graph-errors.md`).

The pin still governs the read method set and its shape: the five
signatures are unchanged and the version stays `v0`. The SQL, the
Cypher, and the response shape are those of the pinned library's
handlers and stores, not a re-implementation here.
`TestPinnedSecretsIAMSources` (`internal/findingsread`) fails when
those sources change. `TestSecretsIAMParityShaped` and
`TestSecretsIAMSummaryParityShaped` (`api/`) hold the flag-on bytes
equal to the standalone library mux; the flag-off leg is the locally
written 503 with zero core contact (post-P8 there is no forward to a
test origin). Neither is a live-core proof.

## Read surface

The seam is read-only on purpose: every declared method is a
bounded read and the port carries no mutation surface, so a dest
consumer implementing only this contract can serve secrets/IAM reads
but cannot acquire a write it did not bargain for through it.

## In scope

- The four bounded list reads (`identity-trust-chains`,
  `privilege-posture-observations`, `secret-access-paths`,
  `posture-gaps`) admit through their re-declared store lists.
- `posture-summary` admits through `SummarizeSecretsIAMPosture`;
  the S3 external-principal grant section blends core-side on a
  core-served call from the handler's own `GrantPosture` handle (post-P8
  dest never forwards, so there is no forwarded call). On the
  flag-on local terminal the same pinned handler blends it inside
  `eshu-api` over the dest graph adapter.

Explicitly OUT of this pin, recorded not silently assumed (each
keeps its own standing until a deliberate pin covers it):

- The S3 external-principal grant-posture leg
  (`GraphIAMGrantPostureStore.SummarizeS3ExternalPrincipalGrantPosture`,
  the canonical `GRANTS_ACCESS_TO` graph truth blended into the
  summary response by the handler) is not pinned here: there is no
  grant method in the frozen set, so a dest consumer cannot acquire
  graph reads through it. The handler keeps blending the graph
  section from its own `GrantPosture` handle, which stays `nil`-safe
  (the section omits instead of failing the rollup). The local
  `posture-summary` terminal gets its graph reads from the census
  ruling and the dest adapter, not from this port. Through that
  library mux a nil graph answers 500, not an omitted section (census
  "P1 empirical probe"), so the lane answers its local 503 while the
  graph is not ready.
- The grant checks, the fixed failure messages, and the capability
  profile are handler behavior, not port shape: there is no method
  set to freeze.

## Terminated posture (post-P8; "relay posture" is the pre-P8 name)

The secrets/IAM legs terminate in the W8a lane (see
`contracts/w8a-termination.md`): shared-key callers terminate on the
native lane ahead of the catch-all dispatch (post-P8 there is no
generic proxy), with the terminated local 503 compared byte-for-byte
against the dispatch local 503 (all five answer locally instead when
the flag above is on),
while scoped-token, OIDC-bearer, and browser-session classes answer
the local 401 at the gate with zero core contact (post-P8 there is no
relay leg; the "relays until D8" wording is pre-P8 history). The pin is
recorded here first so the termination lane consumes a minted pin,
never an unminted one.

## Enforcement

`TestSecretsIAMReadAdmissionContractIsVersioned` pins the version
and the frozen method set. A renamed, added, removed, or re-signed
method fails the frozen test until the list is deliberately updated;
bump `SecretsIAMReadAdmissionContractVersion` alongside (manually —
the bump is convention, the frozen list is the enforcement), and
this repository records the new pin before consuming it.
