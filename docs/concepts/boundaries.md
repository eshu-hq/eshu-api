# Boundaries: what eshu-api owns (and never touches)

Think of `eshu-api` as Eshu's standalone HTTP surface. Callers talk to
`eshu-api` over HTTP; it authenticates requests, validates contract
shapes, and runs the configured compute lanes locally (zero core HTTP
relay remains after ADR-0002 Phase P8). Keeping ownership boundaries clear
still lets the API binary deploy and scale on its own schedule. The
picture is in [Diagrams](../diagrams/README.md).

## We own

- The HTTP layer: routing, unified auth (`ESHU_API_UNIFIED_AUTH`),
  `/api/v0/` and `/api/v1/` handling.
- The request and response shapes under `contracts/` (start with
  [Core read contracts](../../contracts/core-read-contracts.md)).
- Local answers: `GET /health`, `GET /readyz`, `GET /metrics`, the
  compiled `GET /api/v0/openapi.json` document, docs/redoc shells, and
  all native compute lanes wired via pinned `apilib`/`coreserve` ports.
- Local failures: a `401` when a gated route gets no usable token or
  session, and `503 backend_unavailable` when a local compute lane is
  off or unconfigured.

## We never touch

- Core-internal background workers, ingestion pipelines, or unpinned core
  packages outside versioned `go/apilib` and `go/coreserve`.
- Schema ownership or migrations: backing Postgres and Neo4j stores are
  provisioned externally and probed via least-privilege grants before any
  lane mounts.

## Why the line matters

Because compute lanes are gated through versioned `apilib`/`coreserve`
boundaries and least-privilege DB roles, auditing `eshu-api` stays
scoped to HTTP routing, authentication, contract compliance, and
probed store access — with zero outbound core relay.
