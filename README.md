# eshu-api

> **Start here:** New to Eshu? Start with the
> [Eshu overview and quickstart](https://github.com/eshu-hq/eshu) and the
> [Glossary](https://github.com/eshu-hq/eshu/blob/main/docs/public/glossary.md).
> Eshu is a self-hosted context graph; this repo is its HTTP API.

`eshu-api` is Eshu's standalone pure-Go HTTP API server, deployed through
[`eshu-deploy`](https://github.com/eshu-hq/eshu-deploy). It authenticates
callers, serves versioned `/api/v0/` and `/api/v1/` routes alongside
`/health` (and its `/healthz` alias), `/readyz`, and `/metrics`, and runs
all supported operations directly against PostgreSQL and Neo4j. It has no
dependency on `github.com/eshu-hq/eshu/go` and makes no outbound HTTP
relay calls to a core process; any unconfigured store lane fails closed
locally with `503 backend_unavailable`.

```mermaid
flowchart LR
    U[You or your app] -->|HTTP| A[eshu-api<br/>this repo]
    A -->|local compute lanes| G[(Graph and Postgres stores)]
```

In words: you send an HTTP request here. `eshu-api` authenticates and
routes it, runs the configured compute lane locally against the backing
stores, and returns the versioned response.

## Where the wire shapes come from

Shared wire and API contracts live in
[`eshu-sdk`](https://github.com/eshu-hq/eshu-sdk). This repo imports
`collector`, `factschema`, `otel`, `runtimecontract`, `terraformschema`,
and `wirecontract` from `eshu-sdk`, owns its HTTP routing, auth, and
OpenAPI specification, and imports no code from the `eshu` core module.

| Repo | Role |
| --- | --- |
| `eshu-api` (this repo) | The standalone pure-Go HTTP API server. It serves `/api/v0/` and `/api/v1/` locally against PostgreSQL and Neo4j, using the shared `eshu-sdk` contracts and its own OpenAPI specification. |
| [`eshu-sdk`](https://github.com/eshu-hq/eshu-sdk) | Publishes the shared contract modules listed above. |
| [`eshu-mcp`](https://github.com/eshu-hq/eshu-mcp) | The MCP server. It queries this API and keeps its tool registry in `contracts/tool-registry/v1/tools.json`. |
| [`eshu-cli`](https://github.com/eshu-hq/eshu-cli) | The standalone command-line client for this API. |

## Is this the repo you want?

Reach for it when you run the HTTP API as its own process, or when you're
working on routing, auth, version headers, or the shapes in `contracts/`
and `openapi/`.

Skip it when you need to change how facts get stored (that's the core),
when you want a terminal tool (use `eshu-cli`), when you want tools for
an AI assistant (use `eshu-mcp`), or when you want one command that runs
the whole stack (see
[eshu-deploy](https://github.com/eshu-hq/eshu-deploy)).

## Quickstart

You'll need Go 1.26.12 (see `go.mod`). Live query endpoints also need two
backing stores: **PostgreSQL 18** and **Neo4j**. Without them, `/health` and
`/readyz` still answer, but store-backed query endpoints fail closed with
`503 backend_unavailable`. `GET /api/v0/capabilities` is served from the
embedded capability catalog, so the sample call below works even with no
backing stores. Point the server at the stores with `ESHU_API_READ_DSN`
(PostgreSQL) and `ESHU_API_GRAPH_READ_URI` (Neo4j); the companion graph
credentials and database variables (`ESHU_API_GRAPH_READ_USERNAME`,
`ESHU_API_GRAPH_READ_PASSWORD`, `ESHU_API_GRAPH_READ_DATABASE`) are in the
[Configuration reference](docs/reference/configuration.md), which lists every
variable.

```bash
go build -o /tmp/eshu-api ./cmd/eshu-api
ESHU_API_KEY='change-me' /tmp/eshu-api --addr :8080
curl -s http://localhost:8080/health
curl -s http://localhost:8080/readyz
curl -s -H 'Authorization: Bearer change-me' \
  http://localhost:8080/api/v0/capabilities | head -c 200
```

`/readyz` answers `{"service":"eshu-api","probe":"readyz","status":"ok"}`
(or pings the cohesive auth pools — the auth writer, plus the audit
pool when one is configured — when `ESHU_API_UNIFIED_AUTH=1` is wired)
and `/health` lists the contract versions this build serves. Both probes work
without a token. Most `/api/*` calls need a valid Bearer token or session
cookie (when `ESHU_API_UNIFIED_AUTH=1`), though setup, login, and docs routes
stay public by design. The full list lives in
[Configuration](docs/reference/configuration.md).

The OpenAPI 3.0.3 specification is served at `GET /api/v0/openapi.json`.

## Documentation

| Guide | What you will find |
| --- | --- |
| [Documentation index](docs/README.md) | The map of every page below |
| [Getting started](docs/getting-started/README.md) | Fastest run and first answered call |
| [Guides](docs/guides/README.md) | Operate, auth setup, and troubleshooting, step by step |
| [Concepts](docs/concepts/README.md) | Boundaries and the story of one request |
| [Configuration reference](docs/reference/configuration.md) | Every flag and env var, plus how auth actually behaves |
| [Architecture](docs/architecture/README.md) | Place in Eshu, components, and stack |
| [Diagrams](docs/diagrams/README.md) | Every diagram, with captions and text versions |
| [Telemetry](docs/reference/telemetry.md) | Probe endpoints, canonical log fields, trace propagation, and metrics on `/metrics` |
| [Release](docs/release.md) | Tags, images, and how to check a published digest |
| [Core read contracts](contracts/core-read-contracts.md) | The versioned read contracts dispatch relies on |

## Related repos

[eshu](https://github.com/eshu-hq/eshu) holds the core data plane:
ingestion, the reducer, and graph/content projection. Parsing lives in
[eshu-parser](https://github.com/eshu-hq/eshu-parser), and the web UI
lives in [eshu-console](https://github.com/eshu-hq/eshu-console).
[eshu-cli](https://github.com/eshu-hq/eshu-cli) is the command line,
[eshu-mcp](https://github.com/eshu-hq/eshu-mcp) serves tools to AI
assistants (both query this API), and [eshu-deploy](https://github.com/eshu-hq/eshu-deploy)
runs the full stack. New to Eshu? Start at
[Start Here](https://github.com/eshu-hq/eshu/blob/main/docs/public/start-here.md) or browse the
[Repository Map](https://github.com/eshu-hq/eshu/blob/main/REPOSITORIES.md).

## Development

`make ci` runs the local verification suite (`parity`, `lint`, `test`, and
`race`). `make verify` runs the fast pre-push formatting and test helper.
Development requires Go 1.26.12 (see `go.mod`), `golangci-lint` v2.13.0,
and `git`. Tracked Go files stay at or under 500 lines.

## Contributing, security, and license

See [CONTRIBUTING.md](CONTRIBUTING.md) for the local checks. The license is MIT; see [LICENSE](LICENSE). Source files also carry an `SPDX-License-Identifier: MIT`
header. Report security problems privately through [GitHub Private Vulnerability Reporting](https://github.com/eshu-hq/eshu/security/advisories/new); see the [organization security policy](https://github.com/eshu-hq/.github/blob/main/SECURITY.md). Do not open a public issue for a vulnerability.
