<!-- SPDX-License-Identifier: MIT -->
<!-- Copyright (c) 2025-2026 eshu-hq -->

# sessionstore migrations: quarantined

Migrations `001` to `005` in this directory are quarantined
([eshu-hq/eshu-api#482](https://github.com/eshu-hq/eshu-api/issues/482), Q1).
Do not apply them to any shared or deployed database.

## Why

These files build the N2/N5 parallel schema: an 11-column
`browser_sessions`, plus `identity_api_tokens`, `identity_subjects` and
`login_states`, three LOGIN roles (`eshu_api_session_rw`,
`eshu_api_session_ro`, `eshu_api_session_purge`) and their grants.
That schema is not the P5 storage target. Core owns `browser_sessions`
with 26 columns, including `role_ids`, `allowed_scope_ids` and the
permission columns. Core also owns `identity_token_metadata`,
`identity_users`, `identity_oidc_login_states`,
`identity_github_login_states` and `identity_saml_authn_requests`.

Run against core's database, `001` adds `browser_sessions_subject_idx`
to core's `browser_sessions` and creates three parallel tables. `002`
then grants `eshu_api_session_rw` table-wide INSERT and UPDATE on core's
`browser_sessions`.

## The guard

Each file carries the same guard, between `-- QUARANTINE-GUARD-BEGIN`
and `-- QUARANTINE-GUARD-END`. It is the first statement after
`BEGIN;`. The guard raises SQLSTATE `55000`
(`object_not_in_prerequisite_state`), with a message that names #482,
when any of these is true:

- The database name does not start with `eshu_api_n2_quarantine_`.
- The database holds any table other than public's `browser_sessions`,
  `identity_api_tokens`, `identity_subjects` and `login_states`. This
  is an allowlist, so it also refuses a database whose core tables
  were renamed.
- `public.browser_sessions` has a column outside N2's 11.

The guard must stay after `BEGIN;`. If it ran before `BEGIN;`, a
`psql -f` run without `ON_ERROR_STOP` would continue past the error
and apply the rest of the file. After `BEGIN;`, the error aborts the
transaction and every later statement fails.

`TestQuarantine_EveryMigrationCarriesGuard` pins the placement and
checks that the block is byte-identical in every file. Byte-identity
alone would pass an allowlist widened the same way in all five files,
so `TestQuarantine_GuardPins*` parse the guard without a database and
pin it to literal sets: the prefix and its width (23), the four
allowed tables (which must also be exactly the tables 001-005
create), the 11 `browser_sessions` columns (which must also match the
`CREATE TABLE` in 001), the full text of both catalog `WHERE`
clauses, and the three refusals, each with SQLSTATE `55000` and a
message naming #482.
`TestQuarantine_NoRuntimeExecutor` pins that no shipped Go file,
Dockerfile, Makefile or workflow reads the fixture DSN, and that the
package embeds no files. The one allowed mention is the
`quarantine-fixtures` CI job below, and only as a single DSN line
pointed at that job's own service container.

## Running the fixtures

No eshu-api binary or make target runs these files. Only the
`TestFixture_*` tests in `internal/sessionstore` apply them, and only
when `ESHU_API_N2_QUARANTINE_PG_DSN` is set. Without it they skip, so
the reusable `lanes / test` and `lanes / race` jobs never run them.
The `quarantine-fixtures` job in `.github/workflows/ci.yml` does: it
starts a throwaway `postgres:18-alpine` service container (pinned by
digest), points the DSN at it, and fails if any `TestFixture_*` test
skips or does not pass. `ci-complete` needs it. To run the same suites
locally:

```bash
ESHU_API_N2_QUARANTINE_PG_DSN='postgres://postgres:<password>@127.0.0.1:<port>/postgres?sslmode=disable' \
  go test ./internal/sessionstore/ -run 'TestFixture_|TestQuarantine_' -count=1 -v
```

The value is a URL DSN for a throwaway PostgreSQL cluster, with a role
that can create databases and roles. Each test creates its own
`eshu_api_n2_quarantine_<pid>_<nanos>` database from `template0` and
drops it `WITH (FORCE)` afterwards. The sessionstore fixtures do not
read `ESHU_TEST_PG_DSN`; they skip when only that env is set. The
quarantine env is test-only and is not part of the runtime
configuration.

Use a throwaway cluster, not core's. The guard is database-scoped, but
roles are cluster-global. A quarantine-named database inside core's
cluster would still create the three LOGIN roles in that cluster. They
have no password and no grants on core's database, but they should not
exist there. The tests drop only the roles that were absent before the
test started.

## Lifetime

Q2 of #482 deletes this migration set together with `sessionstore` and
`credresolver`. Until then, edit these files only to keep the guard
identical across all five.
