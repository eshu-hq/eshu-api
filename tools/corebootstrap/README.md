# tools/corebootstrap

Isolated nested Go module that pins `github.com/eshu-hq/eshu/go/coreserve`
for live PostgreSQL test schema bootstrapping (`internal/pgbootstrap`).

Keeping this dependency in a nested module decouples the root `eshu-api`
`go.mod` from `github.com/eshu-hq/eshu/go` while preserving real core DDL
bootstrapping in live PostgreSQL tests.

Live tests also support two environment fast paths that bypass this module
completely:

- `ESHU_TEST_PG_TEMPLATE_DB`: clone a pre-bootstrapped template database with
  `CREATE DATABASE <scratch> TEMPLATE <template>`.
- `ESHU_BOOTSTRAP_BIN`: execute a prebuilt bootstrap binary directly with
  `-disposable` and `ESHU_POSTGRES_DSN`.
