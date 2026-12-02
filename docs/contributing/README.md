# Contributing to eshu-api

Thanks for helping. This page is the friendly front porch; the binding
rules live in the root [CONTRIBUTING.md](../../CONTRIBUTING.md). If the
two ever disagree, the root file wins.

## Setup

You'll need Go 1.26.11 (see `go.mod`), `golangci-lint` v2.12.2, and
`git`. Then:

```bash
go build -o /tmp/eshu-api ./cmd/eshu-api
make ci
```

## Make targets

`make ci` runs the same checks as CI: `parity`, `lint`, `test`, and
`race` (with the coverage floor). Run it before every push. CI adds
`shell`, `image`, `govulncheck`, `gosec`, `actionlint`,
`coreserve-consumer`, `quarantine-fixtures`, `live-postgres` and
`live-postgres-supplychain`, `live-postgres-supplychain-impact` and
`live-postgres-supplychain-sweeps` (the supply-chain family of those
proofs, each against a throwaway PostgreSQL),
`auth-g2-fixtures` (the auth-G2 differential fixtures),
`auth-g3-fixtures` (the auth-G3 admin-read differential fixtures),
`auth-g4-fixtures` (the auth-G4 session and token lifecycle fixtures),
`auth-g5a-fixtures` (the auth-G5a self-service credential fixtures),
`auth-g5b-fixtures` (the auth-G5b operator and first-run fixtures),
`auth-g6a-fixtures` (the auth-G6a admin identity and sign-in-policy write
fixtures),
`auth-g6b-fixtures` (the auth-G6b provider-config write fixtures),
`auth-g6c-fixtures` (the auth-G6c provider-config read fixtures),
`auth-g6d-fixtures` (the auth-G6d provider-config enable and
test-connection fixtures),
`auth-g7a-fixtures` (the auth-G7a SAML login fixtures),
`auth-g7b-fixtures` (the auth-G7b login-state fixtures), and
`live-neo4j` (the `ESHU_TEST_NEO4J_URI` graph-read proof against a
throwaway Community Neo4j) by changed path — the root
[CONTRIBUTING.md](../../CONTRIBUTING.md) maps which paths run which
lanes, and `bash scripts/api-seed-matrix.sh` proves each lane can go
red and green locally.

## PR rules that don't bend

- Go files stay at or under 500 lines.
- No static gates besides that cap: no committed counts, lists, or
  parity files compared against the tree.
- No hidden debt: lint runs on the whole repo with no baseline. Any
  `.golangci.yml` exclusion needs a reason and a linked open issue on
  the same lines.
- The coverage floor (`COVERAGE_FLOOR` in the `Makefile`, mirrored in
  `ci.yml`) may only rise.
- Docs-only PRs run no lane and merge through `ci-complete` — except
  `contracts/*.md` and `docs/provenance.md`, which tests read (and
  `docs/provenance.md` is a parity input), so they are not prose. Treat
  them accordingly.

## Security and license

There's no `SECURITY.md` or `LICENSE` file here; source files carry an
`SPDX-License-Identifier: MIT` header. If you find a security issue,
please tell the maintainers privately rather than opening a public
issue. And never commit credentials.
