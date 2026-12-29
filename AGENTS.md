# eshu-api agent rules

Read this file and [CONTRIBUTING.md](CONTRIBUTING.md) before editing.
`eshu-api` is Eshu's standalone pure-Go HTTP API server: routing and
auth live in `api/`, the binary in `cmd/eshu-api/`, compute lanes and
store adapters in `internal/`, the served spec in `openapi/`, and wire
contracts in `contracts/`. It executes locally over PostgreSQL and
Neo4j with zero dependency on `github.com/eshu-hq/eshu/go` and zero
outbound HTTP relay to a core process.

- Work on a named branch, never on `main`. Check `pwd` before writing
  and `git symbolic-ref -q HEAD` before committing. Never push to
  `main`; open a pull request instead.
- Use `rg` for text searches and `rg --files` for file discovery.
- Keep the root module pure Go: `go.mod` carries zero
  `github.com/eshu-hq/eshu/go` or parser/CGo dependencies and zero
  `replace` directives, and must build with `CGO_ENABLED=0`.
  `tools/corebootstrap/` stays isolated under its own nested `go.mod`
  for live-PostgreSQL test schema bootstrapping only.
- Every tracked `.go` file stays at or under 500 lines and starts with
  the MIT SPDX header (`SPDX-License-Identifier: MIT`,
  `Copyright (c) 2025-2026 eshu-hq`). Every Go package carries a
  `doc.go` with its package comment. No `//nolint` and no AI
  attribution in commits, pull requests, or docs.
- Use TDD: a bug fix or behavior change starts with a test that fails
  for the intended reason, then goes green on the production path.
  Keep the golden files deliberate — regenerate
  `api/testdata/route_table.golden` only with `UPDATE_ROUTE_TABLE=1`
  and `api/testdata/metrics_flag_off.golden` only for a deliberate
  hand-rolled series change — and move the frozen counts in
  `api/spec_scope_test.go` with the lane that mounts or removes a
  route.
- Trace the full flow before editing: the entry point is
  `cmd/eshu-api/main.go`, wiring is `cmd/eshu-api/boot.go` over
  `api.Server.Handler`, and lanes fail closed locally with
  `503 backend_unavailable` when unconfigured. Never add a fallback
  that forwards to a core origin.
- Telemetry contract: `/health`, `/healthz`, `/readyz`, and
  `/metrics` are public and stay uninstrumented (no `otelhttp` server
  span); every other request flows through the `otelhttp` wrap, the
  canonical `telemetrycontract` JSON logger, and the W3C
  TraceContext + Baggage global propagator. The operator entry point
  is [docs/reference/telemetry.md](docs/reference/telemetry.md); keep
  it and the `docs/telemetry*.md` pages accurate when signals change.
- Live proofs are fail-on-skip: a test that reads `ESHU_TEST_PG_DSN`
  or `ESHU_TEST_NEO4J_URI` must sit in a top-level `Test*Live`
  function in a package exactly one live CI job selects
  (`internal/ciworkflow/` enforces this).
- Verify with `make ci` (parity, lint, test, race) before pushing.
  The coverage floors in `Makefile` are monotonic — combined 78.3,
  satellite 96.5, moved 76.4 — and may only rise. CI-only lanes
  (shell, image, govulncheck, gosec, actionlint, live stores) have no
  local target; do not claim them from local runs.
- Review the full diff — code, tests, docs, golden files, and
  secrets — against the verification evidence before pushing or
  opening a pull request.
