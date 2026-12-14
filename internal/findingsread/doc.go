// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package findingsread owns the findings reader pool and the
// least-privilege grant manifest of its role (epic eshu-hq/eshu-api#69,
// findings drive PR1; census docs/decisions/secrets-iam-census.md and
// the binding arbiter ruling recorded there): one pool shared by the
// documentation, secrets/IAM, IaC, Terraform config-vs-state drift, and
// AWS runtime-drift read families' Postgres legs,
// handed to the pinned coreserve library mux as CoreServeDeps.DB. No
// boot wiring lives here. The reader boot step, which opens this pool
// and joins it as the twelfth primary-line poolbudget term (the
// package-registry reader opens after it as the thirteenth, the
// content reader as the fourteenth, the semantic search reader as the
// fifteenth, the work-item evidence reader as the sixteenth, the
// service-catalog reader as the seventeenth, Wave 2's manifest reader
// as the eighteenth, Wave 2's correlations reader as the nineteenth,
// Wave 2's incident reader as the twentieth, the codeowners reader as
// the twenty-first, and the compare reader as the twenty-second and
// final), is
// cmd/eshu-api/findings_reader_boot.go. findings_boot.go hands the
// handle to the findings mux, and Wave 2's semantic evidence wirers
// (semantic_boot.go, census docs/decisions/semantic-census.md) reuse
// it lazily behind the semantic compute flags (strict subset of
// DocumentationGrants with +0 grants), dark by default.
//
// The reads themselves are core's: the library mux runs core's
// handlers at the pinned parent, so this package keeps no copy of any
// query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby, and
//     read-only refusals and the forced search_path=public have one
//     implementation, exactly as the sibling reader packages. No
//     replica routing without proof: the boot probe must judge the
//     primary. Connect errors are a ConnectError with fixed text and a
//     closed reason. Every statement emits one "findings read"
//     postgresql/read store span through its own context.
//   - The grant manifest (Grants) and boot probe (Probe). Grants is the
//     deterministic column union of one manifest per family
//     (grants_secretsiam.go, grants_documentation.go, and
//     grants_iac.go today), rendered only through
//     coreserve.AdminMutationGrant.Statement. Probe is the dest-owned
//     presence, privilege, and minimal-shape probe with compatible,
//     incompatible, and absent verdicts. Each family manifest has its
//     own digest-pin test over the core files its census rests on, and
//     asserts the parent and coreserve module versions by name, so any
//     bump or edit to those files fails a test here until the family is
//     re-censused.
//
// The role reads fact payloads (fact_records.payload), scope
// payloads (ingestion_scopes.payload), materialized dead-IaC
// reachability rows (iac_reachability_rows), and bounded repository
// file bodies (content_files.{content,relative_path,repo_id} ONLY —
// never content_lower, artifact_type, commit_sha, content_hash,
// language, or line_count), so provision it knowing it can read
// reducer secrets/IAM posture facts, documentation findings, packets,
// and facts, AWS runtime drift findings, Terraform config-vs-state
// drift findings (POST /api/v0/terraform/config-state-drift/findings,
// #444, strict subset of the IaC grants with +0 grants), Terraform
// content-entity facts (the IaC inventory before its read model is
// ready), IaC repository files for dead-IaC fallback (#410), Terraform
// provider/module catalog declarations and active USES_MODULE edges
// (#12225/#12342), non-secret HashiCorp Vault structural inventory
// rows (vault_inventory_current: 25 columns excluding fencing_token,
// bound_service_accounts, and updated_at, #12262/#12264; 112 columns
// across 13 tables in Grants), and the bounded Wave 2 semantic
// evidence routes (GET /api/v0/semantic/code-hints #274 and GET
// /api/v0/semantic/documentation-observations #275), which read a
// strict subset of DocumentationGrants with +0 grant delta. When
// ESHU_API_IAC_DEAD_COMPUTE is on and DSNEnv is configured,
// cmd/eshu-api refuses boot unless MaxConnsEnv is at least 4
// (DefaultMaxConns and MinMaxConns stay 2 here). It is not a general
// fact-read role, and no uncensused lane may ride this pool.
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

package findingsread
