# Architecture: eshu-api

## Place in Eshu

`eshu-api` is Eshu's standalone HTTP API service. Callers (browser,
`eshu-cli`, or your app) talk to `eshu-api` over HTTP; `eshu-api`
authenticates requests and runs every API operation locally via the
pinned `apilib` and `coreserve` compute lanes (zero core HTTP relay
remains after ADR-0002 Phase P8). The repo [README](../../README.md) keeps
the one-screen version, and [Diagrams](../diagrams/README.md) draws
the topology.

Sibling repos: `eshu` holds the core, `eshu-cli` is the command line,
`eshu-mcp` serves tools to AI assistants, and
[eshu-deploy](https://github.com/eshu-hq/eshu-deploy) runs the full
stack. For scope and limits of the current build, see
[What this build serves](../skeleton.md).

## Components

| Component | Job |
| --- | --- |
| `cmd/eshu-api` | The binary. Parses `--addr`, reads `ESHU_API_KEY` and compute/DB env vars, wires native lanes and `localReadyCheck`, serves. |
| `api/` | The HTTP surface: router chain (deprecation, v1 rewrite, auth gate / unified auth), native compute seams, fail-closed `503` unconfigured fallback, telemetry registry. `api/router.go` and `api/router_auth.go` (the auth mounts) are where routes register — and where the public-route carve-outs are documented. |
| `internal/readclient/` | Bounded HTTP read-contract helper types (`DefaultTimeout`, `DefaultResponseByteBudget`), retained cleanly for typed read contracts; no core proxy exists at runtime. |
| `contracts/` | The versioned read contracts dispatch relies on, starting with [Core read contracts](../../contracts/core-read-contracts.md). `contracts/upstream/` holds byte-exact parity copies, never build inputs. |
| `openapi/` | The served OpenAPI document, built from compiled constants. |

Request flow through these parts is told in
[Request story](../concepts/request-story.md); ownership lines are in
[Boundaries](../concepts/boundaries.md).

## Stack

- Go 1.26.11 (see `go.mod`), module `github.com/eshu-hq/eshu-api`.
- Image: multi-arch (`linux/amd64,linux/arm64`) build onto a distroless
  non-root base with no shell; published as `ghcr.io/eshu-hq/eshu-api`
  with SLSA provenance and an SPDX SBOM — see [Release](../release.md).
- Observability: Prometheus text on `GET /metrics` plus one structured
  JSON log line per dispatch — see [Telemetry](../telemetry.md).

Zero-relay standalone serving builds on P5 unified auth (`ESHU_API_UNIFIED_AUTH=1`)
and P8 removal of the core HTTP proxy, superseding the transitional
HTTP-only relay described in
[ADR-0001](../decisions/0001-http-only-core-dispatch.md).
