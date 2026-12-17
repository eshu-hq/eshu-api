// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package supplyread owns the supply-chain reader pool and the
// least-privilege grant manifest of its role (satellite
// eshu-hq/eshu-api#295, #296, #310; epic #69 leaf L-ADV): one pool for
// the whole supply-chain read family, opened by
// cmd/eshu-api/supplychain_reader_boot.go and handed to the pinned
// coreserve library mux as CoreServeDeps.DB, which builds the
// advisory stores from it. Later leaves (L-CIMG, L-IMPACT, L-SBOM,
// L-SECALERT, v0.9.14 DevSecOps security routes, v0.9.20 Wave 3
// #12458 cloud posture, remediation progress, and Trusted Advisor routes,
// and the migration 497 SBOM component and code/secret scanning alert
// read models from #12257/#12258/#12259, plus migration 466
// kubernetes_live_objects_current for #12920/#12947 namespace
// environment attribution) widen Grants with their own
// store SQL; no grant is widened ahead of its leaf.
//
// The reads themselves are core's: the library mux runs core's
// advisory catalog and evidence handlers over advisory.CatalogStore
// and advisory.EvidenceStore (core module
// internal/query/supply/chain/advisory at the pinned parent), so this
// package keeps no copy of any query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby,
//     and read-only refusals and the forced search_path=public have
//     one implementation, exactly as internal/failureread. The reads
//     are read-replica eligible under ADR-0002 section 3, but every
//     sibling reader lane pins the primary at this pin and the boot
//     schema probe must judge the primary's migration ledger, so
//     this lane pins too; replica routing is a later routing change,
//     recorded in docs/decisions/supplychain-read-census.md. Unlike
//     failureread there is no per-request standby check: the library
//     runs the queries, so the host has no statement boundary to
//     check at; the connect-time pin is the guard, as on the auth
//     library lanes. Connect errors are a ConnectError with fixed
//     text and a closed reason.
//   - The grant manifest (Grants) and boot probe (Probe).
//     coreserve v0.6.2 exports no advisory-read manifest (only
//     CollectorFailureReadGrants), so the rows are dest-authored
//     from the opened store SQL at the pinned parent — but in
//     core's own grant vocabulary (coreserve.AdminMutationGrant),
//     never hand-written GRANT text: Grant.Statement renders each
//     row. The pinned coreserve.ProbeAdminMutationSchema cannot
//     judge them (its expected-shape catalog covers none of these
//     columns; see probe.go), so Probe is the dest-owned
//     presence, privilege, and minimal-shape probe (table relkind,
//     payload/winning_row/labels pg_catalog.jsonb) with compatible,
//     incompatible, and absent verdicts. grants_pin_test.go pins the pinned
//     parent the census was taken against, so a coreserve bump
//     fails a test here until the SQL is re-censused — the
//     failureread vocabulary-pin approach.
//
// Probe also judges excess privilege in the same statement
// (eshu-hq/eshu-api#709): table INSERT, UPDATE, DELETE, TRUNCATE,
// or MAINTAIN on a census table (INSERT and UPDATE also by column),
// membership in a census
// table's owner role, CREATE on a census schema, an elevated role
// attribute (superuser, CREATEROLE, CREATEDB, REPLICATION, or
// BYPASSRLS), or membership in pg_write_all_data, pg_read_all_data,
// pg_write_server_files, or pg_execute_server_program probes
// incompatible naming "excess ..." — absent only when a census
// table is also absent, which still names the excess in Missing —
// and never a probe error, so a documented-grants role carrying
// any of those no longer boots its lane compatible. Privileges are
// judged held directly or through any role the session role is a
// member of, inherited or not, so a write group reachable only by
// SET ROLE still files excess — a deliberate fail-closed over-approximation:
// an INHERIT FALSE, SET FALSE membership that SET ROLE cannot assume still
// files excess. SELECT beyond the census, REFERENCES,
// and TRIGGER remain unjudged: the shared mux runs non-lane handlers
// over the same handle beyond the censused legs.

package supplyread
