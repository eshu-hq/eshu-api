# Bootstrap Auth

## Purpose

Owns the startup authentication lifecycle `eshu-api` absorbed from
`cmd/core-api` (Wave 1B): the first-admin bootstrap seed and the governance
audit wiring the seed and the declarative provider reconciler share.

## Ownership boundary

Owns `SeedAdminBootstrap` (authorization-catalog reconciliation, then the
env-seeded or DEK-sealed `generated` first admin), the `GovernanceAuditStore`
adapter, and `IdentityHash`. Does not own bootstrap-mode parsing, env lookup,
or the OIDC session refresh worker; those live in `internal/auth` and
`internal/oidclogin` and are reused, never forked. Declarative provider
reconciliation lives in `internal/auth/declarative`; this package never runs
DDL (`bootstrap-data-plane` in `eshu` is the sole production DDL applier).

## Exported surface

- `SeedAdminBootstrap` — one-shot startup seed; idempotent across restarts
- `GovernanceAuditAppender`, `GovernanceAuditStore` — governance audit append seam (nil DB disables, never fails startup)
- `IdentityHash` — deterministic `sha256:` identity digest shared with the Admin API write path

See `doc.go` for the full godoc contract.

## Dependencies

- `internal/auth` — bootstrap mode, env lookup, instrumented DB wrapper
- `internal/pgstore/auth` — identity subject store (catalog, local bootstrap, sealed credential)
- `internal/pgstore/audit` — Postgres governance audit store
- `internal/secretcrypto` — DEK keyring for the generated credential seal
- `internal/telemetry` — OTEL instruments and event attributes
- `eshu-sdk/runtimecontract/governanceaudit` — governance audit event types

## Telemetry

- Metrics: `eshu_dp_auth_bootstrap_seed_total` (by outcome), `eshu_dp_auth_bootstrap_credential_generated_total` (by result), `eshu_dp_auth_secret_seal_total` (by operation/result)
- Spans: `auth.bootstrap_seed`
- Logs: `auth.bootstrap_seed.*` events; the one-time credential banner goes to stderr only

## Gotchas / invariants

- `generated` mode with no existing identity and no DEK fails closed; every other posture starts without a DEK.
- The env-seeded path never seals a credential envelope; the operator already holds the password.
- Audit appends are best-effort and never fail the seed.
