# eshu-api docs

Welcome in. `eshu-api` is Eshu's standalone pure-Go HTTP API server: it
authenticates callers, handles versioned `/api/v0` and `/api/v1` routing,
and executes all HTTP, query, and admin compute lanes natively over
PostgreSQL, Neo4j, and `eshu-sdk` contracts with zero dependency on
`github.com/eshu-hq/eshu/go` and zero outbound HTTP relay to a core
origin. Outbound HTTP calls go only to configured third-party
integrations (IdP SSO, Prometheus, Ask LLM providers, and semantic
embedding providers), never to a core Eshu process. If you're new here,
start with [Getting started](getting-started/README.md) and come back for
the rest as you need it.

## Start here

| Page | Read it when… |
| --- | --- |
| [Getting started](getting-started/README.md) | You want it running and your first call answered |
| [Guides](guides/README.md) | You need step-by-step help to operate it, set up auth, or fix a failure |
| [Concepts](concepts/README.md) | You want the mental model: what we own, what we never touch, how a request travels |
| [Reference](reference/README.md) | You need an exact flag, env var, or route classified |
| [Architecture](architecture/README.md) | You want our place in Eshu, the components, and the stack |
| [Diagrams](diagrams/README.md) | You think in pictures (every diagram lives here, with a text version) |
| [Decisions](decisions/README.md) | You want the recorded architecture decisions (ADRs) |
| [Contributing](contributing/README.md) | You're changing code and want setup, `make`, and PR rules |

## Standing references in this folder

These pages sit beside the tree above:

- [Telemetry](reference/telemetry.md) — the standard telemetry entry point: probe endpoints, canonical log fields, trace propagation, and the detailed signal pages below.
- [Destination telemetry](telemetry.md) — core `/metrics` series, outcome semantics, panic containment, and family routing:
  - [OTEL tail, pools, and traces](telemetry-otel-tail.md) — OTEL tail `/metrics` instruments, cohesive Postgres pools, connection budget, admin mutation boot logs, and traces.
  - [Auth compute lanes and budgets](telemetry-auth-lanes.md) — auth-G2 through auth-G7b dispatch outcomes, unmounted boot warnings, governance audit counts, and request or write/login budgets.
  - [Structured logs and store spans](telemetry-logs.md) — `api request` fields, per-lane logs and store spans, shutdown drain logs, and correlation IDs.
- [Release](release.md) — tags, images, and how to check a published digest.
- [Core read contracts](../contracts/core-read-contracts.md) — the versioned read contracts dispatch relies on.

New here? The repo [README](../README.md) has the one-screen version.
