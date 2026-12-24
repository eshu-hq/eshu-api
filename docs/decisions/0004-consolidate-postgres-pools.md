# ADR-0004: Consolidate 56 Per-Lane Postgres Pools Into 3 Roles (+1 Audit)

- **Status:** Accepted (`eshu-hq/eshu-api#889`, epic `eshu-hq/eshu#13254`)
- **Date:** 2026-12-24

## Context

Each extracted lane once opened its own least-privilege Postgres pool:
56 DSNs (112 variables with their `*_MAX_CONNS` ceilings), 121
connections per replica at the defaults, and 29 per-lane pool packages
each repeating the same connect, pinning, probing, and telemetry code.
Provisioning a deployment meant minting 56 logins whose grants mostly
overlapped, and every new lane added another pool, another probe, and
another slice of the primary's connection budget.

## Decision

1. **Three cohesive pools plus one optional audit pool**
   (`internal/pgpools`). `ESHU_API_READ_DSN` (`eshu_api_read`,
   SELECT-only over the deduplicated union of every former reader
   census), `ESHU_API_AUTH_WRITE_DSN` (`eshu_api_auth_write`, identity
   and auth tables only), `ESHU_API_ADMIN_WRITE_DSN`
   (`eshu_api_admin_write`, the admin-mutation manifests plus the
   supply-chain suppression writer), and optional
   `ESHU_API_AUDIT_WRITE_DSN` (`eshu_api_audit_write`, the append-only
   governance audit grants alone). Without an audit DSN, audit appends
   ride the writer that produced them. No role ever holds `UPDATE` or
   `DELETE` on `governance_audit_events`; the exact `GRANT` blocks live
   in [Postgres roles](../reference/postgres-roles.md), rendered from
   the censuses and pinned by a drift test.
2. **Budget: 12 + 6 + 4 = 22 connections per replica** at the
   defaults, 24 with the audit pool — always at most 24, down from
   121. `MinReadMaxConns = 4` preserves the findings IaC dead-code
   concurrency floor; writer ceilings floor at 2. Two configured pools
   that resolve to the same login identity refuse boot, because one
   shared credential would erase the least-privilege boundary.
3. **Every pool is primary-pinned** (`OpenPinned`). Each physical
   connection refuses a superuser login, a standby
   (`pg_is_in_recovery()`), and a read-only primary
   (`default_transaction_read_only=on`), and forces
   `search_path=public` over any DSN spelling. Pools connect lazily,
   so a primary outage cannot block boot; a per-role grant probe then
   judges the connected role against its census and leaves that
   role's lanes unconfigured (local `503`) on any missing or excess
   privilege.
4. **Legacy variables fail fast.** `pgpools.ValidateRemovedDSNs` runs
   in `cmd/eshu-api/main.go` before any pool opens, against the frozen
   registry of all 112 retired names. Unset or whitespace-only is
   ignored; any other value refuses boot before listening, naming each
   variable and its cohesive replacement without echoing any value.
   There is no compatibility shim: a deployment still setting a
   per-lane DSN would otherwise boot with silently unconfigured lanes.
5. **Live proofs consolidate with the pools.** The per-package
   `probe_live` proofs of the 16 retired reader/writer packages are
   superseded by `internal/pgpools/probe_live_test.go`
   (`TestProbeLiveRoles`, all four censuses against live Postgres)
   plus the three relocated grants-live proofs in
   `cmd/eshu-api/pgpools_grants_live_test.go` (semantic-search,
   work-item, and service-catalog read censuses). Pool metrics move to
   the four closed labels `pg_read`, `pg_auth_write`,
   `pg_admin_write`, and `pg_audit_write`.

## Consequences

- Deployments provision 3 logins (4 with audit isolation) instead of
  56, and each replica costs the primary at most 24 connections at the
  defaults instead of 121. Deployment charts apply the rendered
  grants from the reference page (`eshu-hq/eshu-deploy#88`).
- Any manifest still setting a legacy per-lane DSN or ceiling fails
  boot immediately with the replacement named; operators must move to
  the cohesive variables in the same roll that upgrades the binary.
- One role's grants are now the union of its lanes, so a single lane
  no longer proves it cannot read a sibling lane's tables. The
  boundary that remains is the one that matters operationally:
  readers cannot write, the auth writer cannot touch core pipeline
  tables, the admin writer cannot write auth tables, and nobody can
  rewrite audit history. The boot probes enforce those four
  invariants on every start.
- A minimal boot with no DSNs still opens zero pools and answers
  store-backed routes with local `503 backend_unavailable`, unchanged
  from ADR-0003.
