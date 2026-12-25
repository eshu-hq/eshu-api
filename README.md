# eshu-api

Status: pre-release. You can build and run it today, but it isn't the
service carrying live production traffic yet.

`eshu-api` is Eshu's standalone pure-Go HTTP API server. It authenticates
callers, resolves versioned routing and OpenAPI/contract shapes, and
executes all supported operations locally against PostgreSQL and Neo4j
(with zero dependency on `github.com/eshu-hq/eshu/go` and zero outbound
HTTP relay to a core process). Any unconfigured lane fails closed
locally with `503 backend_unavailable`. It serves `/api/v0/` and
`/api/v1/` over `/health`, `/readyz`, and `/metrics`.

```mermaid
flowchart LR
    U[You or your app] -->|HTTP| A[eshu-api<br/>this repo]
    A -->|local compute lanes| G[(Graph and Postgres stores)]
```

In words: you send an HTTP request here. `eshu-api` authenticates and
routes it, runs the configured compute lane locally against the backing
stores, and returns the versioned response.

## Where the wire shapes come from

**Eshu core** ([`eshu-hq/eshu`](https://github.com/eshu-hq/eshu)) is the
canonical source of truth for HTTP/API and MCP wire shapes:

- HTTP API envelopes, truth, freshness, and profiles live in
  `go/internal/query/querycontract`.
- Core retired `go/internal/mcp`; core read-only tool snapshot and
  result shapes now live in `go/internal/query/toolcatalog` and
  `go/internal/query/resultshape`.

The sibling repos mirror or consume those shapes; none of them defines
them:

| Repo | Role |
| --- | --- |
| `eshu-api` (this repo) | The standalone pure-Go HTTP API server. It serves `/api/v0/` and `/api/v1/` locally against PostgreSQL and Neo4j using shared SDK contracts (`eshu-sdk/{factschema,runtimecontract,wirecontract,collector}`) and its own OpenAPI specification. |
| `eshu-sdk` | Publishes the pinned Go SDK contract modules (`factschema`, `runtimecontract`, `wirecontract`, `collector`). |
| `eshu-mcp` | Publishes the pinned MCP shared-shapes reference mirror (`contracts/shared-shapes/v1`). |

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

You'll need Go 1.26.12 (see `go.mod`).

```bash
go build -o /tmp/eshu-api ./cmd/eshu-api
ESHU_API_KEY='change-me' /tmp/eshu-api --addr :8080
curl -s http://localhost:8080/health
curl -s http://localhost:8080/readyz
```

`/readyz` answers `{"service":"eshu-api","probe":"readyz","status":"ok"}`
(or pings the cohesive auth pools — the auth writer, plus the audit
pool when one is configured — when `ESHU_API_UNIFIED_AUTH=1` is wired)
and `/health` lists the contract
versions this build serves. Both probes work without a token. Most
`/api/*` calls need a valid Bearer token or session cookie (when
`ESHU_API_UNIFIED_AUTH=1`), though setup, login, and docs routes stay
public by design. The full list lives in
[Configuration](docs/reference/configuration.md).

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
| [Telemetry](docs/telemetry.md) | Metrics on `/metrics` and the fields in each log line |
| [Release](docs/release.md) | Tags, images, and how to check a published digest |
| [Core read contracts](contracts/core-read-contracts.md) | The versioned read contracts dispatch relies on |

## Related repos

[eshu](https://github.com/eshu-hq/eshu) holds the core.
[eshu-cli](https://github.com/eshu-hq/eshu-cli) is the command line,
[eshu-mcp](https://github.com/eshu-hq/eshu-mcp) serves tools to AI
assistants, and [eshu-deploy](https://github.com/eshu-hq/eshu-deploy)
runs the full stack. New to Eshu? Start at
[Start Here](https://github.com/eshu-hq/eshu/blob/main/docs/public/start-here.md) or browse the 31-repo
[Repository Map](https://github.com/eshu-hq/eshu/blob/main/REPOSITORIES.md).

## Development

`make ci` runs the same checks as CI (parity, lint, test, race). It needs
`golangci-lint` v2.12.2 and `git`, and Go files stay at or under 500
lines.

## Contributing, security, and license

See [CONTRIBUTING.md](CONTRIBUTING.md) for the local checks. The license is MIT; see [LICENSE](LICENSE). Source files also carry an `SPDX-License-Identifier: MIT`
header. Report security problems privately through [GitHub Private Vulnerability Reporting](https://github.com/eshu-hq/eshu/security/advisories/new); see the [organization security policy](https://github.com/eshu-hq/.github/blob/main/SECURITY.md). Do not open a public issue for a vulnerability.
