# Contributing to eshu-api

Skeleton state: this repo holds versioned contracts, parity evidence
(`contracts/`, `docs/provenance.md`), and its first Go increment
(`api/`, `internal/readclient/`, `cmd/eshu-api/`, `go.mod`). The Go lanes
run for real; no workflow change was needed to activate them.

## CI lanes

`ci` is a thin caller. Its jobs are `changes` (path classifier, runs on
every event), `parity` (this repo's own `scripts/check-parity.sh` lane),
`lanes` (the shared lane bodies, run from the pinned
`eshu-hq/.github` `go-collector-ci.yml` reusable at an exact commit SHA),
`coreserve-consumer` (the external-consumer proof module),
`quarantine-fixtures` (the sessionstore `TestFixture_*` suites against a
throwaway PostgreSQL service container; it fails if any of them skips,
see `internal/sessionstore/migrations/README.md`), and `ci-complete`. The lanes inside `lanes` are `lint`, `test`, `race`,
`shell`, `image`, `govulncheck`, `gosec`, and `actionlint`; they show up as
`lanes / <lane>` in the checks list. `ci-complete` is the only context a
`main` ruleset requires. It passes when needed lanes passed and fails when
any needed lane failed — legitimately skipped lanes are fine, so docs-only
PRs (`README.md`, other `**/*.md` except `docs/provenance.md` and the
pinned copies under `contracts/upstream/**`, `LICENSE`) run no lane.
`docs/provenance.md` is a parity input (see the table below), not a prose
page. Each `run-*` gate in `ci.yml` selects its lane from the
`changes` outputs; `ci_workflow_test.go` freezes the job names, the
reusable pin, those gates, the tool pins, and the coverage floor, and
`ci_classifier_test.go` replays the path filter against fixed path lists
so the lane set a PR gets (this table) cannot drift unnoticed.

| PR changes | Lanes that run |
| --- | --- |
| Docs only | no lane, `ci-complete` succeeds |
| Go sources (`**/*.go`, `go.mod`, `go.sum`, `.golangci.yml`) | `lint`, `test`, `race` (+ coverage artifact), `gosec`, `coreserve-consumer`, `quarantine-fixtures` |
| Fixtures/config tests read (`testdata/**`, `**/*.json`, `**/*.yaml`/`yml`, `**/*.example.*`, `contracts/upstream/**`) | `test`, `coreserve-consumer`, `quarantine-fixtures` |
| Shell scripts (`**/*.sh`) | `shell` only |
| `contracts/upstream/**`, `scripts/check-parity.sh`, `scripts/check-parity-selftest.sh`, `scripts/parity.d/**`, `docs/provenance.md` | `parity` (pinned `.go` copies also run the Go sources row, and every pinned copy runs the fixtures row) |
| `.github/workflows/**` | `actionlint`, plus `lint`/`test`/`race`/`parity`/`image`/`govulncheck`/`gosec`/`coreserve-consumer`/`quarantine-fixtures` to prove the lanes still work |
| `Dockerfile`, `.dockerignore` | `image` (build only, no push) |
| Push to `main`, tag `v*` | `release`: multi-arch push to `ghcr.io/eshu-hq/eshu-api` with provenance, SBOM, Trivy gate; GitHub Release on tags only (see `docs/release.md`) |

Anything unclassified runs the full Go lanes. `contracts/upstream/**` holds
byte-exact source copies (parity evidence, not build inputs), but the
derivation tests in `api/` and `internal/` open them and the 500-line cap
counts the `.go` ones, so a pin-only PR runs every lane that reads the
pinned copies: `test`, `coreserve-consumer` and `quarantine-fixtures`, plus
`lint`, `race` and `gosec` for the `.go` copies (`eshu-hq/eshu-api#537`). The parity scripts run `parity` and
`shell` only: no Go test reads them.

## Local proof

`make ci` runs the `parity`, `lint`, `test`, and `race` commands. Every
target runs for real now that `go.mod` has landed. The `contracts/upstream/`
tree stays out of every Go command by construction: its nested `go.mod`
marker keeps the module toolchain from loading parity evidence as build
inputs (see `docs/provenance.md`), so `go build ./...` and friends never
see it.

`make pre-pr` and `make pre-push` are aliases for `make ci` (the same
`parity`, `lint`, `test`, and `race` gates): run `pre-push` once per PR on
the opening push, and `pre-pr` for package moves, CI-red reproduction, or
owner request. Neither runs the CI-only `shell`, `image`, `govulncheck`,
`gosec`, or `actionlint` lanes, so a red in those lanes is not reproduced
locally.

`bash scripts/api-seed-matrix.sh` is the local seeded RED/GREEN matrix (not a CI
gate): it plants a defect per lane (vet, lint, format, race, tidy, the 500-line
cap, the coverage floor), asserts the lane command goes red, then green, and
leaves the tree as it found it.

`make parity` also runs `bash scripts/check-parity-selftest.sh`, the
committed self-test for the gate's pinned-library exemptions
(`eshu-hq/eshu-api#465`): green on the pinned modules, red on hostile,
replace, wrong-version, non-stdlib-closure, and closure-golden
(shrinkage, missing) scratch modules. It also
runs standalone and leaves the tree as it found it.

## Rules that do not bend

- **No static gates** besides the 500-line cap on `.go` files (`wc -l` step
  in the `lint` lane): no committed counts, lists, or parity files compared against
  the tree. Today's over-cap list is empty; any future allowlist entry cites
  its child issue under `eshu-hq/eshu-api#1` and may only shrink.
- **No hidden debt**: lint runs on the whole repo, no `--new-from-rev`, no
  baselines. Exclusions in `.golangci.yml` need a reason and a linked open
  issue on the same lines.
- Coverage: the `race` lane uploads a coverprofile (14-day retention),
  posts the last 30 `go tool cover -func` lines to the job summary, and
  fails below the `coverage-floor` input in `ci.yml`, which sits at the
  measured total (past the 90% finish line), matches `COVERAGE_FLOOR` in
  the `Makefile`, and may only rise.
- Fork PRs run the required lanes on a read-only token with no secrets.

Dependabot (gomod and github-actions) is configured. The coverage ratchet
is live at the measured total and may only rise. Moving to the reusable
changed a few lane details (gosec findings ride a run artifact instead of
the Security tab, scheduled scans no longer file an issue, and scheduled
gosec findings fail the lane); the full list is in the `ci.yml` header.
