# Contributing to eshu-api

Skeleton state: this repo holds versioned contracts, parity evidence
(`contracts/`, `docs/internal/provenance.md`), and its Go packages
(`api/`, `internal/`, `cmd/eshu-api/`, `go.mod`). The Go lanes
run for real; no workflow change was needed to activate them.

## CI lanes

`ci` is a thin caller. Its jobs are `changes` (path classifier, runs on
every event), `parity` (this repo's own `scripts/check-parity.sh` lane),
`satellite-coverage` (the `#890` split-coverage lane running
`scripts/check-coverage-split-selftest.sh` and `scripts/check-coverage-split.sh`
against the three floors in `Makefile`),
`lanes` (the shared lane bodies, run from the pinned
`eshu-hq/.github` `go-collector-ci.yml` reusable at an exact commit SHA),
`coreserve-consumer` (the external-consumer proof module),
`live-postgres` (the
`ESHU_TEST_PG_DSN` live proofs under `-race` against the same pinned
PostgreSQL service image; it fails if any of them skips,
`eshu-hq/eshu-api#540`), `live-postgres-supplychain` (the advisory, container-image, SBOM,
security-alert, and suppressions proofs of that family on their own
binary clock; same fail-on-skip),
`live-postgres-supplychain-impact` (the impact serve matrix alone on
its own clock; same fail-on-skip), `live-postgres-status` (the status
ingesters, collectors, ingester-detail, pipeline,
collector-readiness, freshness-causality, semantic-extraction,
operations, operator-control-plane, governance, hosted-readiness,
and index proofs of that family on their own binary clock — the
last two dual-store against the job's own throwaway Community
Neo4j service, which also sets `ESHU_TEST_NEO4J_URI`; same
fail-on-skip), `live-impact` (the combined dual-store proofs
`Test*CombinedLive` — `TestImpactCombinedLive`,
`TestSecretsIAMSummaryCombinedLive`, `TestIaCResourcesCombinedLive`,
`TestPackageRegistryCombinedLive`, `TestCodeownersCombinedLive`,
`TestCompareCombinedLive`, `TestServicesCombinedLive`, and `TestEntitiesCombinedLive` — on their own clock: the real
boot flag-ON over the job's own throwaway PostgreSQL and Community
Neo4j services, zero core-origin calls, flag-OFF forward
control; same fail-on-skip), `live-postgres-content` (the content
proofs `TestContent*Live` on their own clock — the reader role
built from exactly the cohesive read census (`pgpools.ReadGrants`),
per-column and
per-function necessity, and the real boot path's library against a
reference library mux; same fail-on-skip), `live-postgres-search`
(issue `#441` semantic search live proofs `TestSemanticSearch*Live` on
their own clock — the search tables of the cohesive read census
(`pgpools.ReadGrants`) including
64-way partitioned `eshu_search_index_terms`, `document` `jsonb` check,
per-column necessity, embedder and provider-profiles matrix, and
`pending_search_vector` differential; same fail-on-skip),
`live-postgres-w8bnarrow-pg` (the #313 work-item evidence and #276
service-catalog correlation PG proofs in `./cmd/eshu-api/`; same
fail-on-skip),
`live-postgres-supplychain-sweeps`
(the impact column-necessity sweep alone on its own clock; same
fail-on-skip), `auth-g2-fixtures` (the `cmd/eshu-api`
`TestFixture_AuthG2*` differential suites against their own throwaway
PostgreSQL, under `-race`; it fails if any of them skips, see
`docs/internal/decisions/auth-g2-census.md`), `auth-g3-fixtures` (the
`cmd/eshu-api` `TestFixture_AuthG3*` admin-read differential suites
against their own throwaway PostgreSQL, under `-race`; it fails if any of
them skips, see `docs/internal/decisions/auth-g3-census.md`), `auth-g4-fixtures`
(the `cmd/eshu-api` `TestFixture_AuthG4*` session and token lifecycle
differential, contention, and grant suites against their own throwaway
PostgreSQL, under `-race`; it fails if any of them skips, see
`docs/internal/decisions/auth-g4-census.md`), `auth-g5a-fixtures` (the
`cmd/eshu-api` `TestFixture_AuthG5a*` self-service credential
differential, contention, and grant suites against their own throwaway
PostgreSQL, under `-race` except the bcrypt-bound contention burst; it
fails if any of them skips, see `docs/internal/decisions/auth-g5a-census.md`),
`auth-g5b-fixtures` (the
`cmd/eshu-api` `TestFixture_AuthG5b*` operator and first-run
differential, contention, setup-wizard, and grant suites against their own
throwaway PostgreSQL, under `-race`; it fails if any of them skips, see
`docs/internal/decisions/auth-g5b-census.md`), `auth-g6a-fixtures` (the
`cmd/eshu-api` `TestFixture_AuthG6a*` admin identity and sign-in-policy
write differential, contention, grant, and telemetry canary suites against
their own throwaway PostgreSQL, under `-race`; it fails if any of them
skips, see `docs/internal/decisions/auth-g6a-census.md`), `auth-g6b-fixtures` (the
`cmd/eshu-api` `TestFixture_AuthG6b*` provider-config write differential,
contention, sealed-secret, and grant suites against their own throwaway
PostgreSQL, under `-race`; it fails if any of them skips, see
`docs/internal/decisions/auth-g6b-census.md`), `auth-g6c-fixtures` (the
`cmd/eshu-api` `TestFixture_AuthG6c*` provider-config read differential,
grant, no-write, no-audit, sealed-secret, and log canary suites against
their own throwaway PostgreSQL, under `-race`; it fails if any of them
skips, see `docs/internal/decisions/auth-g6c-census.md`), `auth-g6d-fixtures` (the
`cmd/eshu-api` `TestFixture_AuthG6d*` provider-config enable and
test-connection differential, stale-revision, sealed-secret, contention,
and grant suites against their own throwaway PostgreSQL and an in-process
mock IdP, under `-race`; it fails if any of them skips, see
`docs/internal/decisions/auth-g6d-census.md`), `auth-g7a-fixtures` (the
`cmd/eshu-api` `TestFixture_AuthG7a*` SAML metadata, login, and ACS
differential, replay, cross-replica, contention, grant, and telemetry
canary suites against their own throwaway PostgreSQL, with a test IdP
signing assertions in the test process, under `-race`; it fails if any of
them skips, see `docs/internal/decisions/auth-g7a-census.md`),
`auth-g7b-fixtures` (the `cmd/eshu-api` `TestFixture_AuthG7b*`
differential, exactly-once, contention, store-down, no-egress, and grant
suites against their own throwaway PostgreSQL, under `-race`; it fails if
any of them skips, see `docs/internal/decisions/auth-g7b-census.md`),
`live-neo4j` (the

`ESHU_TEST_NEO4J_URI` live graph-read proofs in `internal/graphread` (the
delta-union and status adapters) under
`-race` against a throwaway Community Neo4j service container, the
digest-pinned GHCR copy of the index `eshu-deploy` pins; it fails if the
proof skips, `eshu-hq/eshu-api#543`), and `ci-complete`. The lanes inside `lanes` are `lint`, `test`, `race`,
`shell`, `image`, `govulncheck`, `gosec`, and `actionlint`; they show up as
`lanes / <lane>` in the checks list. `ci-complete` is the only context a
`main` ruleset requires. It passes when needed lanes passed and fails when
any needed lane failed — legitimately skipped lanes are fine, so docs-only
PRs (`README.md`, other `**/*.md` except `contracts/*.md`,
`docs/internal/provenance.md` and the pinned copies under `contracts/upstream/**`,
`LICENSE`) run no lane. The contract docs (`contracts/*.md`) and
`docs/internal/provenance.md` are test inputs (`api/version_test.go` and the D7 pin
tests read them), and `docs/internal/provenance.md` is a parity input too (see the
table below), so they are not prose pages. Each `run-*` gate in `ci.yml` selects its lane from the
`changes` outputs; `ci_workflow_test.go` freezes the job names, the
reusable pin, those gates, the tool pins, and the coverage floor, and
`ci_classifier_test.go` and `ci_classifier_inputs_test.go` replay the path
filter against fixed path lists, every contract doc, and every local file
the parity scripts name, so the lane set a PR gets (this table) cannot
drift unnoticed.

| PR changes | Lanes that run |
| --- | --- |
| Docs only | no lane, `ci-complete` succeeds |
| Go sources (`**/*.go`, `go.mod`, `go.sum`, `.golangci.yml`) | `lint`, `test`, `race` (+ coverage artifact), `satellite-coverage`, `gosec`, `coreserve-consumer`, `live-postgres`, `live-postgres-supplychain`, `live-postgres-supplychain-impact`, `live-postgres-supplychain-sweeps`, `live-postgres-status`, `live-impact`, `live-postgres-content`, `live-postgres-search`, `live-postgres-w8bnarrow-pg`, `auth-g2-fixtures`, `auth-g3-fixtures`, `auth-g4-fixtures`, `auth-g5a-fixtures`/`auth-g5b-fixtures`/`auth-g6a-fixtures`/`auth-g6b-fixtures`/`auth-g6c-fixtures`/`auth-g6d-fixtures`/`auth-g7a-fixtures`/`auth-g7b-fixtures`, `live-neo4j`, plus `parity` for everything but `.golangci.yml` (the parity row) |
| Fixtures and docs tests read (`testdata/**`, `**/*.json`, `**/*.yaml`/`yml`, `**/*.example.*`, `contracts/upstream/**`, `contracts/*.md`, `docs/internal/provenance.md`, the parity scripts, `Dockerfile`) | `test`, `coreserve-consumer`, `live-postgres`, `live-postgres-supplychain`, `live-postgres-supplychain-impact`, `live-postgres-supplychain-sweeps`, `live-postgres-status`, `live-impact`, `live-postgres-content`, `live-postgres-search`, `live-postgres-w8bnarrow-pg`, `live-neo4j`, `auth-g2-fixtures`, `auth-g3-fixtures`, `auth-g4-fixtures`, `auth-g5a-fixtures`/`auth-g5b-fixtures`/`auth-g6a-fixtures`/`auth-g6b-fixtures`/`auth-g6c-fixtures`/`auth-g6d-fixtures`/`auth-g7a-fixtures`/`auth-g7b-fixtures` |
| Shell scripts (`**/*.sh`) | `shell`, `satellite-coverage` (the parity scripts also run the fixtures and parity rows) |
| Parity inputs: `contracts/upstream/**`, `scripts/check-parity.sh`, `scripts/check-parity-selftest.sh`, `scripts/parity.d/**`, `docs/internal/provenance.md`, `**/*.go`, `go.mod`, `go.sum`, `openapi/components.json`, `contracts/content-search-read-admission.md`, `contracts/code-search-read-admission.md` | `parity` (each file also runs the other rows it matches) |
| `.github/workflows/**` | `actionlint`, plus `lint`/`test`/`race`/`satellite-coverage`/`parity`/`image`/`govulncheck`/`gosec`/`coreserve-consumer`/`live-postgres`/`live-postgres-supplychain`/`live-postgres-supplychain-impact`/`live-postgres-supplychain-sweeps`/`live-postgres-status`/`live-impact`/`live-postgres-content`/`live-postgres-search`/`live-postgres-w8bnarrow-pg`/`auth-g2-fixtures`/`auth-g3-fixtures`/`auth-g4-fixtures`/`auth-g5a-fixtures`/`auth-g5b-fixtures`/`auth-g6a-fixtures`/`auth-g6b-fixtures`/`auth-g6c-fixtures`/`auth-g6d-fixtures`/`auth-g7a-fixtures`/`auth-g7b-fixtures`/`live-neo4j` to prove the lanes still work |
| `Dockerfile` | `image` (build only, no push: the runner's linux/amd64, then linux/arm64 cross-compiled from the amd64 build stage), plus the fixtures row (`dockerfile_test.go` reads it) |
| `.dockerignore` | `image` |
| Push to `main`, tag `v*` | `release`: multi-arch push to `ghcr.io/eshu-hq/eshu-api` with provenance, SBOM, Trivy gate; GitHub Release on tags only (see `docs/release.md`) |

Anything unclassified runs the full Go lanes. `contracts/upstream/**` holds
byte-exact source copies (parity evidence, not build inputs), but the
derivation tests in `api/` and `internal/` open them and the 500-line cap
counts the `.go` ones, so a pin-only PR runs every lane that reads the
pinned copies: `test`, `coreserve-consumer`,
`live-postgres`, `live-postgres-supplychain`,
`live-postgres-supplychain-impact`, `live-postgres-supplychain-sweeps`,
`live-postgres-status`, `live-impact`, `live-postgres-content`,
`live-postgres-search`, `live-postgres-w8bnarrow-pg`, `live-neo4j`, `auth-g2-fixtures`, `auth-g3-fixtures`,
`auth-g4-fixtures`, `auth-g5a-fixtures`, `auth-g5b-fixtures`,
`auth-g6a-fixtures`, `auth-g6b-fixtures`, `auth-g6c-fixtures`,
`auth-g6d-fixtures`, `auth-g7a-fixtures` and `auth-g7b-fixtures`, plus `lint`,
`race`, and `gosec` for the `.go` copies (`eshu-hq/eshu-api#537`). Since Wave 3C
(`eshu-hq/eshu-api#890`), `live-neo4j` carries the `test` gate (including
`fixtures`), because `TestLiveRuntimeDeclarationGraphProof` imports local
`internal/query/runtime/declaration` -> `internal/eol` (which embeds
`internal/eol/snapshots/*.json`, `snapshots/snapshot_date`, and
`frameworks/frameworks.json`), so a fixtures-only PR can alter the proof and
must run `live-neo4j`. `scripts/check-parity.sh` runs `go list` over
`api/`, `internal/` and `cmd/`, reads `go.mod` and the closure golden, and
byte-compares the `openapi/` copies (except `openapi/paths/infrastructure/relationships.go`, which is gated payload-modulo-override: identical modulo exactly two documented #824 payload description lines (plus the satellite comment header), and `openapi/paths/infrastructure/routes.go`, which is the pinned payload's leading 320 lines byte for byte, the relationships items having moved to `relationships.go`; see `check_infra_routes_description_at`), `openapi/components.json` and two
contract docs, so a Go-only PR runs `parity` too (`eshu-hq/eshu-api#540`).
The parity scripts run `parity`, `shell` and the fixtures row:
`ci_classifier_inputs_test.go` reads them to check that every local file
they name selects `parity`.

## Local proof

`make ci` runs the `parity`, `lint`, `test`, and `race` commands. Every
target runs for real now that `go.mod` has landed. The `contracts/upstream/`
tree stays out of every Go command by construction: its nested `go.mod`
marker keeps the module toolchain from loading parity evidence as build
inputs (see `docs/internal/provenance.md`), so `go build ./...` and friends never
see it.

`make pre-pr` and `make pre-push` are aliases for `make ci` (the same
`parity`, `lint`, `test`, and `race` gates): run `pre-push` once per PR on
the opening push, and `pre-pr` for package moves, CI-red reproduction, or
owner request. Neither runs the CI-only `shell`, `image`, `govulncheck`,
`gosec`, or `actionlint` lanes, so a red in those lanes is not reproduced
locally.

The `ESHU_TEST_PG_DSN` live proofs skip without a database, so `make ci`
does not run them; CI runs them in `live-postgres` (the supply-chain
family in its siblings `live-postgres-supplychain`,
`live-postgres-supplychain-impact` and
`live-postgres-supplychain-sweeps`, the status family in
`live-postgres-status`, the content family in
`live-postgres-content`, the semantic search family in
`live-postgres-search`, the #313/#276 W8b-narrow PG family in
`live-postgres-w8bnarrow-pg`, and the combined impact proof in
`live-impact` — that one also needs the disposable Neo4j
below). To run them locally
against a disposable PostgreSQL (the DSN user must be a superuser: the
proofs create scratch databases and roles, then drop them):

```bash
docker run -d --rm --name eshu-api-pg -e POSTGRES_PASSWORD=liveproof \
  -p 127.0.0.1:5432:5432 postgres:18-alpine
ESHU_TEST_PG_DSN='postgres://postgres:liveproof@localhost:5432/postgres?sslmode=disable' \
CGO_CFLAGS=-std=gnu17 go test -race -p 1 -count=1 -run Live -v \
  ./cmd/eshu-api/ ./internal/adminmut/ ./internal/adminread/ ./internal/authread/ ./internal/pgpools/
docker rm -f eshu-api-pg
```

CI pins the twenty PostgreSQL lanes (`live-postgres`,
`live-postgres-supplychain`, `live-postgres-supplychain-impact`,
`live-postgres-supplychain-sweeps`, `live-postgres-status`,
`live-impact`, `live-postgres-content`, `live-postgres-search`,
`live-postgres-w8bnarrow-pg`, `auth-g2-fixtures`, `auth-g3-fixtures`,
`auth-g4-fixtures`,
`auth-g5a-fixtures`, `auth-g5b-fixtures`, `auth-g6a-fixtures`,
`auth-g6b-fixtures`, `auth-g6c-fixtures`, `auth-g6d-fixtures`,
`auth-g7a-fixtures`,
`auth-g7b-fixtures`) to the org's GHCR copy,
`ghcr.io/eshu-hq/ci-postgres-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71`,
which is PostgreSQL 18.7. The lanes stay on 18.7 because 18.7 changed
privilege checks that these least-privilege proofs exist to see, and
`TestPostgresLanesShareOnePinnedImage` fails on a move to any other digest.
The lanes used to share Docker Hub's anonymous pull limit; the GHCR copy
removes that. A job that fails in `Initialize containers` now points at the
package: confirm the digest is still public with the eshu repo's
`ci-mirrors-verify-public` run before re-running it.

The `ESHU_TEST_NEO4J_URI` graph-read proofs also skip without a server;
CI runs them in `live-neo4j`, the dual-store status proofs
(`TestStatusHostedReadinessLive`, `TestStatusIndexLive`), which also
need the disposable PostgreSQL above, in `live-postgres-status`, and
the combined dual-store proofs (`Test*CombinedLive`: impact, findings,
and package-registry) in `live-impact`. To
run them locally against a disposable
Community Neo4j (the image CI uses; the proof writes its own fixture and
deletes it, and needs no plugin):

```bash
docker run -d --rm --name eshu-api-neo4j -e NEO4J_AUTH=neo4j/liveproof \
  -p 127.0.0.1:7687:7687 \
  ghcr.io/eshu-hq/ci-neo4j-community@sha256:eabfbb042bdaca2fd5e1950db1329b22c794eee80f0eacc4e7a729d44b2e863f
until docker exec eshu-api-neo4j cypher-shell -u neo4j -p liveproof 'RETURN 1' >/dev/null 2>&1; do sleep 2; done
ESHU_TEST_NEO4J_URI=bolt://localhost:7687 ESHU_TEST_NEO4J_USERNAME=neo4j \
ESHU_TEST_NEO4J_PASSWORD=liveproof go test -race -count=1 -run Live -v ./internal/graphread/
docker rm -f eshu-api-neo4j
```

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
- Coverage (`eshu-hq/eshu-api#890` split-coverage rule): the `race` lane
  uploads a coverprofile (14-day retention), posts the last 30
  `go tool cover -func` lines to the job summary, and fails below the
  combined `coverage-floor` input in `ci.yml`, which matches `COVERAGE_FLOOR`
  in the `Makefile` (pinned by `TestCoverageFloorParity`). During `#890`
  core-code migration waves that port DB-backed core packages from `eshu/go`
  into `eshu-api`, the required `satellite-coverage` CI lane (and local
  `make race` via `scripts/check-coverage-split.sh` +
  `scripts/check-coverage-split-selftest.sh`) enforces a fail-closed package
  partition (`SATELLITE_PKGS ∪ MOVED_PKGS == universe`) and three floors
  declared in `Makefile`:
  - `SATELLITE_COVERAGE_FLOOR ?= 96.5`: immutable / may only rise, pinned by
    `TestSatelliteCoverageFloorPinned`, preserving the pre-Wave-2 96.5% floor
    on all original satellite packages (`SATELLITE_PKGS`).
  - `MOVED_COVERAGE_FLOOR`: monotonic floor on packages ported from `eshu/go`
    under `#890` (`MOVED_PKGS`), whose DB-backed paths are exercised in the
    required fail-on-skip `live-postgres*` and `auth-g*` CI lanes rather than
    unit-only `-race` runs.
  - `COVERAGE_FLOOR` (combined repo-wide floor): may be recalibrated only by
    a reviewed `#890` migration wave PR while `SATELLITE_COVERAGE_FLOOR`
    remains `>= 96.5%` and the partition is complete; once `#890` completes
    porting DB-backed core packages, combined `COVERAGE_FLOOR` returns to
    monotonic may-only-rise. Committed exception record: approved by
    arbiter-eshu (independent Muse arbiter ruling, 2026-12-24), scope
    `eshu-hq/eshu-api#890` core-code migration waves only, expiry/ratchet:
    combined `COVERAGE_FLOOR` returns to monotonic may-only-rise upon `#890`
    closure while `SATELLITE_COVERAGE_FLOOR` stays pinned `>= 96.5%`.
- Fork PRs run the required lanes on a read-only token with no secrets.
- A test that reads `ESHU_TEST_PG_DSN` reads it inside a top-level `Test`
  function whose name contains `Live`, in a package exactly one of the
  `live-postgres*` jobs lists and selects,
  with a name no other live proof uses.
  `TestLivePostgresRegistersEveryProof` walks the test sources and fails
  otherwise, so a new proof cannot skip in every lane unseen. A proof in a
  new package means adding that package to the job's `pkgs=(...)` line.
- The same rule holds for `ESHU_TEST_NEO4J_URI` across the
  `live-neo4j` job and the dual-store `live-postgres-status` and
  `live-impact` jobs:
  `TestLiveNeo4jRegistersEveryProof` fails when a line that names it sits
  outside a top-level `Test` function whose name contains `Live`, or in a
  package exactly one of those jobs does not list and select. Read the
  URI in the `Test` function itself, not in a helper. A dual-store proof
  reads both `ESHU_TEST_PG_DSN` and `ESHU_TEST_NEO4J_URI` inside its
  `Test` function and lives in `live-postgres-status` (status family)
  or `live-impact` (the combined impact proof).

Dependabot (gomod and github-actions) is configured. Under the `#890`
split-coverage rule above, `SATELLITE_COVERAGE_FLOOR` stays pinned at
`96.5%` and may only rise, while `MOVED_COVERAGE_FLOOR` and combined
`COVERAGE_FLOOR` ratchet monotonically once `#890` completes porting
DB-backed core packages. Moving to the reusable
changed a few lane details (gosec findings ride a run artifact instead of
the Security tab, scheduled scans no longer file an issue, and scheduled
gosec findings fail the lane); the full list is in the `ci.yml` header.
