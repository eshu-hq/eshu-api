// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package incidentread owns the incident reader pool and the least-privilege
// grant manifest of its role (issue eshu-hq/eshu-api#233, epic
// eshu-hq/eshu-api#69 incidents section, record
// docs/decisions/incidents-census.md): one primary-pinned pool for the
// GET /api/v0/incidents/{incident_id}/context handler (and its /api/v1 alias)
// plus (go/coreserve v0.9.18, eshu#12237) the fleet incident & PagerDuty reads
// GET /api/v0/incidents, /api/v0/incidents/services,
// /api/v0/incidents/escalation-policies, and /api/v0/incidents/oncall,
// handed to the pinned coreserve.NewCoreServeMux as CoreServeDeps.DB, which
// builds core's Postgres incident context store, repository authorizer, and
// service-catalog/CI-CD/container-image sub-stores from it (serve_router.go).
//
// No boot wiring lives here: the boot step is cmd/eshu-api/incidents_boot.go.
// It opens this pool only when ESHU_API_INCIDENT_COMPUTE is on, checks the
// twentieth poolbudget term (via Wave 2 reservePrimaryLinePool, ahead of the
// twenty-first codeowners reader and the twenty-second and final compare
// reader; 71 of 124 per replica across all twenty-two consumers, 53 spare,
// 894 of 1000 on 1+1 replicas, 965 of 1000 on 2+1 replicas), probes the role,
// and builds the mux
// only after a compatible probe. When the flag is off, this package is untouched.
//
// The reads themselves are core's: the library mux runs core's incident
// context handler at the pinned parent, so this package keeps no copy of any
// SQL query. What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened through
//     adminwrite.OpenPinnedWith, so the superuser, standby, and read-only
//     refusals and the forced search_path=public have one implementation. Every
//     statement emits one "incident read" postgresql/read span (codeflowread's
//     connector shape). Connect errors are a ConnectError with fixed text and a
//     closed reason, counted by the boot on the incident_read pool label.
//   - The grant manifest (Grants) and boot probe (Probe). coreserve v0.8.2
//     exports no incident-read manifest, so the rows are dest-authored in
//     core's grant vocabulary (coreserve.AdminMutationGrant): USAGE on schema
//     public plus column SELECT on fact_records, ingestion_scopes,
//     scope_generations, content_entities, webhook_refresh_triggers,
//     container_image_identity_current_supports (a SECURITY INVOKER view), and
//     its underlying container_image_identity_supports and
//     container_image_identity_scope_state tables, plus (v0.9.18)
//     incidents_current (22 cols), observability_assets_current (23 cols),
//     and pagerduty_entities_current (19 cols), plus (v0.9.23)
//     fact_records.domain_family and cicd_runs_current (16 cols, #12978)
//     (12 relations, 185 cols total). Probe uses pg_catalog OID
//     joins so PG 18.7 never raises on absent schema USAGE, verifies
//     pg_catalog.jsonb on fact_records.payload and content_entities.metadata,
//     and checks relkind='v' + security_invoker=true on
//     container_image_identity_current_supports (requiring relkind IN ('r','p')
//     on all other tables). grants_pin_test.go digest-pins every core file
//     the census rests on and asserts the parent and coreserve module versions
//     by name.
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

package incidentread
