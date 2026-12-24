# Core dispatch (Refs `eshu-hq/eshu#8872`, part of `eshu-hq/eshu#6707`)

The service builds, tests, and ships as its own module. It serves the
versioned routing, auth, v1 alias, and deprecation surface over health and
readiness, and executes API families natively via pinned `coreserve` and
`apilib` local compute lanes with zero outbound HTTP relay to a core
origin. Unconfigured or disabled lanes fail closed locally with
`503 backend_unavailable` and no `Retry-After`. No core process handle or
HTTP proxy remains at runtime.

## What is here

- `go.mod`: module `github.com/eshu-hq/eshu-api`, stdlib only. No import
  of a core implementation package exists anywhere in this tree.
- `api/`: the HTTP surface, plus the Leaf E telemetry registry (`family.go`, `telemetry.go`, `exposition.go`, `instrument.go`; see `docs/telemetry.md`): per-family request/dispatch/authorizer/audit-drop signals on public `GET /metrics`, one structured log line per dispatch request keyed on the echoed-or-minted correlation ID, and incoming trace context forwarded into local OTEL spans (zero outbound core calls). `version.go` pins `CoreReadContractsVersion`
  and the seventeen admission versions (`Suppression`, `TerminalFailure`,
  `ReplayLedger`, `SignInPolicy`, `Retirement`, `AdminIdentity`,
  `Setup`, `ProviderConfigMutation`, `ProviderConfigRead`, `OIDCLogin`,
  `GitHubLogin`, `SAMLLogin`, `Recovery`, `AdminRead`,
  `AdminIdentityRead`, `GovernanceAuditRead`, `TerminalFailureRead`)
  to `v0` (lockstep with the
  vendored pins under `contracts/`); `v1alias.go` and `deprecation.go`
  port the in-tree middleware behavior (`/api/v1/` rewrite ahead of auth,
  `Deprecation`/`Sunset` on `/api/v0/*` only, v1 never carries them);
  `auth.go` gates `/api/*` behind the shared-key bearer credential with
  the live 401 wire shape (envelope-aware, bare `Bearer` challenge,
  correlation-ID echo-or-mint); `router.go` composes the production chain
  (deprecation outer, v1 rewrite, auth gate) over `GET /health`,
  `GET /readyz`, and the auth-gated `/api/*` subtree.
- `internal/readclient/`: bounded HTTP read-contract helper types
  (`DefaultTimeout` 30s, `DefaultResponseByteBudget` 262144 bytes). Not
  used as an outbound core proxy at runtime.
- `cmd/eshu-api/`: the binary. Serves `GET /health` (served contract
  versions) and `GET /readyz` (draining + `localReadyCheck` probe shape)
  through the full chain, both public. Parses only `--addr`; `--core-base-url`
  was deleted in P8 zero-relay cleanup (unknown flags fail closed). The
  shared-key credential arrives only via `ESHU_API_KEY` (never a flag)
  and an empty value fails closed. With `ESHU_API_UNIFIED_AUTH=1`, unified
  auth validates all credential classes locally through `coreserve` with
  zero core relay; without an active compute lane, routes fail closed
  locally with `503 backend_unavailable` (`details.reason = "unconfigured"`)
  and zero `Retry-After`.
- `Dockerfile`: multi-stage build, non-root runtime, no shell.

## Credential posture

One source sets the shared key: `ESHU_API_KEY` (never passed as a CLI
flag). Secret values never appear in flags, logs, health output, or
error bodies. When `ESHU_API_UNIFIED_AUTH=1` and the auth DSNs (and/or
`ESHU_SCOPED_TOKENS_FILE` / OIDC verifier config) are configured, unified
auth resolves shared keys, scoped tokens, OIDC bearers, API tokens, and
session cookies locally with zero outbound core calls.

## Proof (local, this increment)

- `go build ./...`, `go vet ./...`, `go test ./... -count=1`, and the
  race suite pass; `golangci-lint run ./...` and `golangci-lint fmt`
  are clean.
- `bash scripts/check-parity.sh` passes: the contract surface matches
  every pinned interface and OpenAPI snapshot operation.
- The built binary serves `/health`, `/readyz`, and `/metrics` without a credential; probes stay public and unchanged;
  `/api/v0/*` without one 401s with the live envelope shape and the v0
  deprecation headers; `/api/v1/*` 401s without them; authed calls run
  through local `coreserve`/`apilib` compute lanes when configured, and
  unconfigured or disabled lanes answer `503 backend_unavailable` locally
  (`details.reason = "unconfigured"`, zero `Retry-After`) with zero
  outbound HTTP relay.
- Local compute dispatch runs under bounded 30s budgets pinned equal to
  `internal/readclient.DefaultTimeout`; zero outbound core HTTP client or
  `Authorization` forwarding to a core origin exists.

## NOT_CHECKED

QA/production deployment verification from the destination artifact, live
partial-failure soak, rehearsed rollback, owner production acceptance, and
in-tree core removal stay open under `eshu-hq/eshu#8872`.
