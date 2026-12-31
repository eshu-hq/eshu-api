# Boundaries: what eshu-api owns (and never touches)

Think of `eshu-api` as Eshu's standalone HTTP surface. Callers talk to
`eshu-api` over HTTP; it authenticates requests, validates contract
shapes, and runs the configured compute lanes locally with no core HTTP
relay (see [ADR-0002](../decisions/0002-eshu-api-owns-api-compute.md)). Keeping ownership boundaries clear
still lets the API binary deploy and scale on its own schedule. The
picture is in [Diagrams](../diagrams/README.md).

## We own

- The HTTP layer: routing, unified auth (`ESHU_API_UNIFIED_AUTH`),
  `/api/v0/` and `/api/v1/` handling.
- The request and response shapes under `contracts/` (start with
  [Core read contracts](../../contracts/core-read-contracts.md)).
- Local answers: `GET /health`, `GET /healthz`, `GET /readyz`, `GET /metrics`, the
  compiled `GET /api/v0/openapi.json` document, docs/redoc shells, and
  all native HTTP, query, and admin compute lanes executed locally over
  PostgreSQL, Neo4j, and shared `eshu-sdk` contracts.
- Local failures: a `401` when a gated route gets no usable token or
  session, and `503 backend_unavailable` when a local compute lane is
  off or unconfigured.

## We never touch

- Core background workers, ingestion or parsing pipelines, or any code
  imported from `github.com/eshu-hq/eshu/go` (the root module carries
  zero dependency on the core repo).
- Schema ownership or migrations: backing Postgres and Neo4j stores are
  provisioned externally and probed via least-privilege grants before any
  lane mounts.

## Why the line matters

Because `eshu-api` runs standalone over shared `eshu-sdk` contracts and
least-privilege DB roles, auditing `eshu-api` stays scoped to HTTP
routing, authentication, contract compliance, and probed store access.
Any outbound HTTP goes only to configured third-party integrations (IdP
SSO, Prometheus, Ask LLM, and semantic embedding providers) — never an
outbound core relay.
