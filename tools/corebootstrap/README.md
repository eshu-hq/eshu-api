# tools/corebootstrap

Isolated nested Go module that bootstraps the core PostgreSQL schema for live
database tests (`internal/pgbootstrap`).

`cmd/corebootstrap` applies the migrations embedded in the pinned
`github.com/eshu-hq/eshu/go` module (`go.mod`), read from the module cache via
`go mod download -json`. The pin must be the same core commit as
`internal/adminmut/schema_floor_manifest.txt` (`# source: eshu@<sha>`);
`internal/pgbootstrap` `TestToolModuleParentPinMatchesSchemaFloor` enforces it.
Bump both together.

Keeping this dependency in a nested module decouples the root `eshu-api`
`go.mod` from `github.com/eshu-hq/eshu/go`. The command imports only `pgx` and
the standard library, so `go run` never compiles core's parser or telemetry
trees. `tools.go` (build tag `tools`) holds the `eshu/go` requirement so
`go mod tidy` keeps it.

## Command contract

```sh
ESHU_POSTGRES_DSN=postgres://... go run ./cmd/corebootstrap -disposable
```

- `-disposable` is required; `ESHU_POSTGRES_DSN` must be non-empty. The DSN is
  never printed.
- Files are the top-level `*.sql` names containing `_`, ordered by their
  `go/internal/storage/postgres/migrations/<name>` path with plain string
  comparison (so `554_` sorts before `554a_`), the same order core applies.
- It takes core's schema advisory lock (`5318, 0`), creates
  `eshu_schema_migrations`, executes each file whole as one argument-less
  statement, and records `(path, 'full', sha256)` after it applies. A re-run
  skips recorded files and fails on a changed checksum.
- On success it prints `corebootstrap: applied core bootstrap parent=<version>`.

Deviations from core's tracked applier, all inert on a fresh disposable
database: no per-statement `lock_timeout` or 55P03 retry, no invalid
concurrent-index recovery, no migration 169 phase split, no 515/516/517/517b
deferral, and no superseded-checksum aliasing. Do not point it at a database
that holds data.

Live tests also support two environment fast paths that bypass this module
completely:

- `ESHU_TEST_PG_TEMPLATE_DB`: clone a pre-bootstrapped template database with
  `CREATE DATABASE <scratch> TEMPLATE <template>`.
- `ESHU_BOOTSTRAP_BIN`: execute a prebuilt bootstrap binary directly with
  `-disposable` and `ESHU_POSTGRES_DSN`.

This module is skipped by `scripts/prepush-go-test.sh` and the coverage split;
run `cd tools/corebootstrap && go vet ./... && go test ./...` by hand.
