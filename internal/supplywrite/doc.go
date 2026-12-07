// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package supplywrite owns the supply-chain suppression writer pool
// and the least-privilege grant manifest of its role (satellite
// eshu-hq/eshu-api#443; epic #69 leaf L-SUPPRESS, the P6 mutation
// leaf): one primary-pinned writer pool for the single operator
// suppression upsert, opened by
// cmd/eshu-api/supplychain_suppression_writer_boot.go and handed to
// a second, suppression-only pinned coreserve library mux as
// CoreServeDeps.DB, from which the library builds the suppression
// mutation store. The supply-chain reader pool, role, probe, and
// read flag (internal/supplyread) are untouched by this lane: the
// writer is a separate pool, a separate login role, and a separate
// flag (arbiter ruling on #443), so the seventeen probed
// least-privilege reads never share the mutation's blast radius.
//
// The mutation itself is core's: the library mux runs core's
// suppression handler over postgres.VulnerabilitySuppressionStore
// (core module internal/storage/postgres at the pinned parent), one
// transaction per upsert; this package keeps no copy of any
// statement, transaction, dedup, or lock. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby,
//     and read-only refusals and the forced search_path=public have
//     one implementation, exactly as internal/supplyread. A mutation
//     is never replica-eligible: the store class is the primary
//     writer with read-your-writes (P0 record on #443), so the pin
//     is permanent here, not a routing staging choice. Connect
//     errors are a ConnectError with fixed text and a closed reason.
//   - The grant manifest (Grants) and boot probe (Probe). The
//     census is derived from the Upsert transaction only (see
//     grants.go) and rendered in core's own grant vocabulary
//     (coreserve.AdminMutationGrant.Statement), never hand-written
//     GRANT text. Probe is the dest-owned presence, per-row
//     privilege, and minimal-shape probe (table relkind plus the
//     Upsert's ON CONFLICT arbiter indexes, every census payload
//     column pg_catalog.jsonb) with compatible, incompatible,
//     and absent verdicts; grants_pin_test.go pins the pinned
//     parent the census was taken against, so a coreserve bump
//     fails a test here until the SQL is re-censused — the
//     supplyread vocabulary-pin approach.
//
// Column grants are the whole of the role's confinement, and
// they cannot express fact_kind or scope bounds: there is no
// RLS, so the credential can read every fact payload and write
// any fact kind. "Suppression-only" holds one level up — dest
// hands this pool only to core's store (the writer mux builds
// the suppression mutation store from CoreServeDeps.DB and no
// other), so the only statements the role ever serves are the
// Upsert transaction's (grants.go). The boot probe is not
// at-least on destructive or uncensused privilege
// (eshu-hq/eshu-api#709): DELETE or TRUNCATE on a census table,
// INSERT or UPDATE on a non-census column, census-table owner
// membership, schema CREATE, an elevated role attribute, or a
// predefined escalation-role membership probes incompatible naming
// the excess, so least-privilege exactness on those axes is a probe
// verdict, not only a provisioning instruction. Privileges are
// judged held directly or through any role the session role is a
// member of, inherited or not, so a NOINHERIT group DELETE or
// non-census write reachable only by SET ROLE still files excess.
// The census
// INSERT/UPDATE/SELECT columns are never excess — they are the
// lane's purpose — and SELECT beyond the census remains unjudged,
// exactly as on the reader lanes.
package supplywrite
