# internal/pgbootstrap

Shared disposable PostgreSQL schema-bootstrap helper for `eshu-api` live
database tests (`cmd/eshu-api/*_live*_test.go` and `internal/pgpools/probe_live_test.go`).

## Modes (in precedence order)

1. **`ESHU_TEST_PG_TEMPLATE_DB`**: clones an existing template database using
   `CREATE DATABASE <scratch> TEMPLATE <template>` and performs no subprocess
   bootstrap.
2. **`ESHU_BOOTSTRAP_BIN`**: invokes the named executable directly with
   `-disposable` and `ESHU_POSTGRES_DSN=<scratch-dsn>`.
3. **Isolated `tools/corebootstrap` module (default)**: resolves the pinned
   parent version and runs `go run github.com/eshu-hq/eshu-api/tools/corebootstrap/cmd/corebootstrap -disposable`
   with `cmd.Dir = <repoRoot>/tools/corebootstrap` and `GOFLAGS=-mod=readonly`.
