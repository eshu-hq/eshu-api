# Contributing to eshu-api

`eshu-api` is a standalone pure-Go HTTP API server (`api/`, `internal/`,
`cmd/eshu-api/`, `openapi/`, `contracts/`, `go.mod`) with zero dependency on
`github.com/eshu-hq/eshu/go` or parser/CGo libraries in the root `go.mod`.

## Prerequisites

- Go version matching `go.mod` (`1.26.12`)
- `golangci-lint` v2.13.0
- `git`
- Docker (only needed when running live PostgreSQL or Neo4j test suites locally)

## Local checks

Run the local verification suite before pushing:

```bash
make ci
```

`make ci` runs four targets in sequence:

- `make parity` — runs `scripts/check-parity.sh` and
  `scripts/check-parity-selftest.sh` to enforce zero core or parser/CGo
  dependencies in root `go.mod`, no `replace` directives, pure-Go
  `CGO_ENABLED=0` builds, and nested tool module isolation.
- `make lint` — runs `go vet ./...`, `golangci-lint run ./...`,
  `golangci-lint fmt --diff ./...`, `go mod tidy -diff`, and enforces the
  500-line cap on every tracked `.go` file.
- `make test` — builds all packages and runs `go test ./... -count=1`.
- `make race` — runs `scripts/check-coverage-split.sh` under `-race`, uploads
  a coverprofile (14-day retention), posts the last 30 `go tool cover -func`
  lines to the job summary, and enforces the monotonic `Makefile` coverage
  floors: `SATELLITE_COVERAGE_FLOOR ?= 96.5` (immutable; may only rise),
  `MOVED_COVERAGE_FLOOR ?= 76.4` (may only rise), and combined
  `COVERAGE_FLOOR ?= 78.3` (may only rise).

`make verify` runs the fast pre-push formatting and test helper
(`scripts/prepush-go-test.sh --with-fmt`). `make pre-pr` and `make pre-push`
alias `make ci`.

Note that CI-only lanes (`shell`, `image`, `govulncheck`, `gosec`, and
`actionlint`) do not run under `make ci`.

## CI lanes

`.github/workflows/ci.yml` is a thin caller delegating shared Go lanes to the
pinned reusable `eshu-hq/.github/.github/workflows/go-collector-ci.yml@343f038577d14aee2ea588ee4b85827cc0467a9c # v3`.
It classifies changed paths and runs only the lanes affected by a pull request.
`ci-complete` aggregates all required lanes and is the single status check
required on `main`. `internal/ciworkflow/` is the frozen test source enforcing
these lane names, image digests, and fail-on-skip invariants.

| PR changes | Lanes that run |
| --- | --- |
| Docs only (`README.md`, `CONTRIBUTING.md`, prose `**/*.md`, `LICENSE`) | `docs-check`, `public-hygiene`; `ci-complete` succeeds |
| Go sources (`**/*.go`, `go.mod`, `go.sum`, `.golangci.yml`) | `lint`, `test`, `race`, `satellite-coverage`, `gosec`, live PostgreSQL and auth fixture suites, `live-neo4j`, and `parity` (except `.golangci.yml`-only edits) |
| Fixtures and contract inputs (`testdata/**`, `**/*.json`, `**/*.yaml`/`yml`, `contracts/*.md`, `docs/internal/provenance.md`, parity scripts, `Dockerfile`) | `test`, live PostgreSQL and auth fixture suites, and `live-neo4j` |
| Shell scripts (`**/*.sh`) | `shell` and `satellite-coverage` (parity scripts also trigger fixtures and `parity`) |
| `Dockerfile` / `.dockerignore` | `image` (multi-arch build check, no push) |
| `.github/workflows/**` | `actionlint` plus full Go, fixture, and image lanes |
| Push to `main` or `v*` tag | `release` (multi-arch GHCR push with SLSA provenance, SBOM, and Trivy gate; GitHub Release on tags) |

Contract documents under `contracts/*.md` and `docs/internal/provenance.md`
are parsed by unit tests (`api/version_test.go` and
`api/d7_pins_upstream_test.go`), so editing them triggers the test lanes.

## Running live store proofs locally

Live PostgreSQL (`ESHU_TEST_PG_DSN`) and Neo4j (`ESHU_TEST_NEO4J_URI`) tests
skip automatically when those variables are unset, so `make ci` runs offline.
CI runs them against disposable containers and **fails if any proof skips**
(fail-on-skip invariant enforced by `internal/ciworkflow/`).

The 20 PostgreSQL lanes (`live-postgres`, `live-postgres-supplychain`,
`live-postgres-supplychain-impact`, `live-postgres-supplychain-sweeps`,
`live-postgres-status`, `live-impact`, `live-postgres-content`,
`live-postgres-search`, `live-postgres-w8bnarrow-pg`, `auth-g2-fixtures`,
`auth-g3-fixtures`, `auth-g4-fixtures`, `auth-g5a-fixtures`,
`auth-g5b-fixtures`, `auth-g6a-fixtures`, `auth-g6b-fixtures`,
`auth-g6c-fixtures`, `auth-g6d-fixtures`, `auth-g7a-fixtures`, and
`auth-g7b-fixtures`) share the pinned PostgreSQL 18.7 image
`ghcr.io/eshu-hq/ci-postgres-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71`.
The Neo4j lane (`live-neo4j`) and dual-store jobs (`live-postgres-status`,
`live-impact`) share the pinned Community Neo4j image
`ghcr.io/eshu-hq/ci-neo4j-community@sha256:eabfbb042bdaca2fd5e1950db1329b22c794eee80f0eacc4e7a729d44b2e863f`.

To run the live PostgreSQL proofs locally against a disposable superuser
container (tests create and drop scratch databases and least-privilege roles):

```bash
docker run -d --rm --name eshu-api-pg -e POSTGRES_PASSWORD=liveproof \
  -p 127.0.0.1:5432:5432 postgres:18-alpine
ESHU_TEST_PG_DSN='postgres://postgres:liveproof@localhost:5432/postgres?sslmode=disable' \
CGO_CFLAGS=-std=gnu17 go test -race -p 1 -count=1 -run Live -v \
  ./cmd/eshu-api/ ./internal/adminmut/ ./internal/adminread/ ./internal/authread/ ./internal/pgpools/
docker rm -f eshu-api-pg
```

To run the live Neo4j graph-read proofs locally:

```bash
docker run -d --rm --name eshu-api-neo4j -e NEO4J_AUTH=neo4j/liveproof \
  -p 127.0.0.1:7687:7687 \
  ghcr.io/eshu-hq/ci-neo4j-community@sha256:eabfbb042bdaca2fd5e1950db1329b22c794eee80f0eacc4e7a729d44b2e863f
until docker exec eshu-api-neo4j cypher-shell -u neo4j -p liveproof 'RETURN 1' >/dev/null 2>&1; do sleep 2; done
ESHU_TEST_NEO4J_URI=bolt://localhost:7687 ESHU_TEST_NEO4J_USERNAME=neo4j \
ESHU_TEST_NEO4J_PASSWORD=liveproof go test -race -count=1 -run Live -v ./internal/graphread/
docker rm -f eshu-api-neo4j
```

## Coding standards and invariants

- **500-line file cap**: Keep every tracked `.go` file at or under 500 lines.
- **License header**: Every Go source file and shell script starts with
  `SPDX-License-Identifier: MIT` and `Copyright (c) 2025-2026 eshu-hq`.
- **Whole-repo lint**: `golangci-lint` runs across the entire tree without
  baselines or `--new-from-rev`. Any rule exclusion in `.golangci.yml` must
  document its reason inline.
- **Monotonic coverage floors**: `COVERAGE_FLOOR ?= 78.3`,
  `SATELLITE_COVERAGE_FLOOR ?= 96.5` (immutable; may only rise), and
  `MOVED_COVERAGE_FLOOR ?= 76.4` in `Makefile` may only increase.
- **Live proof registration (fail-on-skip)**: Every test reading
  `ESHU_TEST_PG_DSN` or `ESHU_TEST_NEO4J_URI` must read it inside a top-level
  `Test*Live` function in a package selected by exactly one live CI job, and
  CI fails if any registered live proof skips. Automated workflow tests in
  `internal/ciworkflow/` enforce this invariant.
- **Pure-Go root module**: Root `go.mod` must remain buildable with
  `CGO_ENABLED=0` and carry zero `github.com/eshu-hq/eshu/go` or parser/CGo
  dependencies. `tools/corebootstrap/` remains isolated in its own nested
  `go.mod` strictly for live PostgreSQL test schema DDL bootstrapping.
- **Fork PR safety**: Fork pull requests run required checks with a read-only
  token and no repository secrets.

## Security

Do not open public issues for security vulnerabilities. Report vulnerabilities
privately via [GitHub Private Vulnerability Reporting](https://github.com/eshu-hq/eshu/security/advisories/new)
in accordance with the [organization security policy](https://github.com/eshu-hq/.github/blob/main/SECURITY.md).
