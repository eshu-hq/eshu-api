# Architecture: eshu-api

## Place in Eshu

`eshu-api` is Eshu's standalone pure-Go HTTP API service. Callers (browser,
`eshu-cli`, or your app) talk to `eshu-api` over HTTP; `eshu-api`
authenticates requests and runs every API operation locally against
PostgreSQL and Neo4j with zero `github.com/eshu-hq/eshu/go` dependency
and zero core HTTP relay (see [ADR-0002](../decisions/0002-eshu-api-owns-api-compute.md)). The
repo [README](../../README.md) keeps
the one-screen version, and [Diagrams](../diagrams/README.md) draws
the topology.

Sibling repos: `eshu` holds the core, `eshu-cli` is the command line,
`eshu-mcp` serves tools to AI assistants, and
[eshu-deploy](https://github.com/eshu-hq/eshu-deploy) runs the full
stack.

## Components

| Component | Job |
| --- | --- |
| `cmd/eshu-api` | The binary. Parses `--addr`, reads `ESHU_API_KEY` and compute/DB env vars, wires native lanes and `localReadyCheck`, serves. |
| `api/` | The HTTP surface: router chain (deprecation, v1 rewrite, auth gate / unified auth), native compute seams, fail-closed `503` unconfigured fallback, telemetry registry. `api/router.go` and `api/router_auth.go` (the auth mounts) are where routes register — and where the public-route carve-outs are documented. |
| `contracts/` | The versioned read and admission contracts (`api/version_test.go`), starting with [Core read contracts](../../contracts/core-read-contracts.md). |
| `openapi/` | The canonical served OpenAPI document and pagination conformance gate (`openapi/conformance/`), built from compiled constants. |

Request flow through these parts is told in
[Request story](../concepts/request-story.md); ownership lines are in
[Boundaries](../concepts/boundaries.md).

## Stack

- Go 1.26.12 (see `go.mod`), module `github.com/eshu-hq/eshu-api`, pure Go (`CGO_ENABLED=0` buildable).
- Image: multi-arch (`linux/amd64,linux/arm64`) build onto a distroless
  non-root base with no shell; published as `ghcr.io/eshu-hq/eshu-api`
  with SLSA provenance and an SPDX SBOM — see [Release](../release.md).
- Observability: Prometheus text on `GET /metrics` plus one structured
  JSON log line per dispatch — see [Telemetry](../reference/telemetry.md).

Zero-relay standalone serving builds on unified local auth (`ESHU_API_UNIFIED_AUTH=1`)
and full removal of the core HTTP proxy, superseding the transitional
HTTP-only relay described in
[ADR-0001](../decisions/0001-http-only-core-dispatch.md).
