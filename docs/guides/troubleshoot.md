# Troubleshoot eshu-api

Work through these in order — they're the failures you'll actually
meet, roughly in the order you'll meet them.

## 1. It won't start: flag or boot validation error

Unknown flags (including removed `--core-base-url`) fail closed during
startup with exit code `1` before listening. Invalid compute or database
configuration fails closed the same way — including any legacy per-lane
Postgres DSN still set after `#889`: boot refuses it and names the
cohesive replacement (`ESHU_API_READ_DSN`, `ESHU_API_AUTH_WRITE_DSN`,
`ESHU_API_ADMIN_WRITE_DSN`, or `ESHU_API_AUDIT_WRITE_DSN`). Check your
flags and env vars against
[Reference: configuration](../reference/configuration.md).

## 2. It's up, but every gated `/api/*` call is `401`

Usually `ESHU_API_KEY` is unset (empty fails closed), your callers send
a wrong token/cookie, or `ESHU_API_UNIFIED_AUTH=1` is not enabled for
non-shared-key credentials.

Remember the public setup, login, docs, and spec routes won't `401`,
so test with a gated route like `/api/v0/capabilities` before you
conclude auth is broken — see [Auth setup](auth-setup.md).

## 3. `/api/*` returns `503 backend_unavailable`

Check `details.reason` and `Retry-After`:

- **No `Retry-After` and `details.reason: "unconfigured"`** — that
  route's local lane is missing required store configuration (check the
  cohesive DSN for its pool and the graph env vars; the legacy
  `ESHU_API_*_COMPUTE` flags were removed in `#888` and the per-lane
  DSNs in `#889`). A configured pool whose login lacks a grant its
  census needs also lands here — compare the role against
  [Postgres roles](../reference/postgres-roles.md).
- **Carries `Retry-After: 1`** — a local compute budget expired before
  writing headers.

[Telemetry](../telemetry.md) shows how `/metrics` breaks down outcomes per
family.

## 4. The port is already taken

The listener error comes back after the startup log line, and the
process exits. Free the port or pick another `--addr`.

## Still stuck?

- Confirm what the process serves: `curl /health` shows the contract
  versions and `curl /readyz` runs the local readiness check.
- Follow one request in the JSON logs by its correlation ID.
- Re-check the picture in [Diagrams](../diagrams/README.md) — most
  surprises are a missing store DSN or missing credential.
