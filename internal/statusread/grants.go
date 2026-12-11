// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package statusread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the #289 grant census of the reader role (satellite
// eshu-hq/eshu-api#289), taken from the status snapshot SQL the
// ingesters list enrichment executes at the pinned parent (see
// grants_pin_test.go). coreserve v0.6.2 exports no status-read
// manifest, so the rows are dest-authored — but in core's own grant
// vocabulary: rendering goes through
// coreserve.AdminMutationGrant.Statement, so no GRANT text is
// copied. The boot probe is dest-owned (probe.go): the pinned
// coreserve probe refuses these columns as unshaped input.
//
// The list handler (internal/query/status.go listIngesters) is a
// static payload enriched, when a reader is wired, from
// ReadStatusSnapshotFiltered with ingesterStatusSelection() — the
// zero SnapshotSelection plus SkipTerraformStateEvidence, so on
// this selection the collector fact-evidence and registry-
// collector aggregates never run (the wider PR1 selections that
// do run them are censused below). The
// census unions both stored-summary gate states (the stored model
// row in status_summary_snapshots and the live statements), as the
// supply-chain census unions its gate states; the detail sibling
// (#290) executes the identical selection strictly, so it is the
// live sweep's oracle for this set.
//
// The exact SELECT set (internal/storage/postgres at the pin):
//
//   - Counts and transitions (status_queries.go,
//     reducer_generation_filter_sql.go): ingestion_scopes
//     (active_generation_id, scope_id, source_system, status),
//     scope_generations (activated_at, freshness_hint,
//     generation_id, ingested_at, observed_at, scope_id, status,
//     superseded_at, trigger_kind), and
//     repository_selection_observations (evaluated_at,
//     liveness_window_seconds, state, upstream_classification).
//   - Active work (status_active_work_summary.go, status_queries.go
//     domain backlog CTEs, status_blockage.go): fact_work_items at
//     every column — the statement's work input is SELECT * in
//     both gate arms, so column grants must cover the whole row,
//     the container-image-supports precedent — plus
//     shared_projection_partition_leases (lease_expires_at,
//     lease_owner, projection_domain), shared_projection_intents
//     (completed_at, created_at, projection_domain, reopened_at),
//     cross_scope_completion_upgrade_markers (marker_name: the
//     EXISTS names one column; under column grants an EXISTS still
//     needs SELECT on at least one column, settled on PG18 by the
//     supply-chain sweep), and graph_projection_phase_state
//     (acceptance_unit_id, generation_id, keyspace, phase,
//     scope_id, source_run_id) behind the readiness predicates.
//   - The claimable-signal statement (source_backpressure.go,
//     source_backpressure_probe.go) runs whenever a pacing latch is
//     engaged, which is database state core writes (the threshold env
//     keys are outside the mux getenv allowlist, so this lane never
//     engages one itself): it adds workflow_claim_pacing (domain, engaged,
//     engaged_at, signal — the latch read itself always runs) and
//     reducer_waiting_items (work_item_id) to the fact_work_items /
//     scope columns above. Since the v0.8.1 parent (#11941) its
//     readiness gate reads the trigger-maintained
//     domain_readiness_gates (gate_class, gate_unit_id,
//     generation_id, ready, scope_id) instead of
//     graph_projection_phase_state; the blockage CTEs
//     (status_blockage.go) still read the phase table, so its
//     row stays.
//   - Coordinator (workflow_status.go,
//     workflow_backpressure_status.go,
//     workflow_terminal_failure_status.go, source_pacing_status.go):
//     collector_instances (bootstrap, claims_enabled,
//     collector_kind, configuration, deactivated_at, display_name,
//     enabled, instance_id, last_observed_at, mode, updated_at —
//     configuration::text is projected, so the column is granted;
//     see the census disclosure), workflow_runs (status,
//     updated_at), workflow_work_items (collector_instance_id,
//     collector_kind, created_at, last_failure_class,
//     last_failure_operation, scope_id, source_system, status,
//     updated_at, visible_at, work_item_id),
//     workflow_run_completeness (status, updated_at),
//     workflow_claims (claimed_at, lease_expires_at, status,
//     work_item_id), collector_generation_dead_letters
//     (collector_kind, failure_class, last_dead_lettered_at,
//     replay_count, source_system, status — failure_class feeds
//     the coordinator's per-class failure counts in
//     workflow_backpressure_status.go), and
//     collector_terminal_failure_acknowledgements
//     (acknowledged_at, collector_instance_id, collector_kind,
//     failure_at, failure_class, scope_id — never actor_id_hash,
//     the failureread line).
//   - Degraded drilldown, AWS, infra, vulnerability, semantic
//     (collector_generation_dead_letter_status.go,
//     supply_chain_impact_stuck_partial_status.go,
//     status_aws_cloud.go, status_aws_freshness.go,
//     infra/inventory/fence_state.go,
//     vulnerability/source_state.go,
//     semantic/extraction_queue_observability.go):
//     supply_chain_impact_scope_pass_state (partial_causes,
//     partial_evidence, partial_since, scope_id), aws_scan_status
//     (its 23 projected columns including generation_id and scope_id for the
//     #12367 aws_warning LATERAL rollup alongside fact_records.is_tombstone),
//     aws_freshness_triggers
//     (not_before, received_at, status — #12488 migration 488),
//     infra_resource_entity_backfill_markers (marker_name),
//     infra_resource_entity_dirty_repos (marked_at),
//     vulnerability_source_states (its 15 projected columns), and
//     semantic_extraction_jobs (acl_state, actor_class,
//     budget_metadata, failure_class, guard_reason, guard_state,
//     policy_reason, policy_state, provider_kind,
//     provider_profile_class, provider_profile_id, source_class,
//     status, updated_at).
//   - Stored summary (status/summary/sql.go readSQL):
//     status_summary_snapshots (as_of, computed_at, model_key,
//     pass_duration_ms, row_count, rows, schema_version,
//     source_sha256). The upsert is the writer's, never this role's.
//
// PR1 (#284 collectors, #290 ingester detail, #293 pipeline) adds
// only the columns the wider snapshot selections execute beyond
// the pilot's (see docs/decisions/status-read-census.md):
//
//   - #290 runs the pilot's identical selection: no delta.
//   - #284 (operatorStatusSelection) adds the collector
//     fact-evidence read (status_collector_evidence.go over
//     collector_evidence_summary.go's activeCollectorScopesCTE):
//     ingestion_scopes gains collector_kind, scope_generations gains
//     payload (#12477 clean_scan stream_dropped check), and
//     collector_evidence_summary (collector_instance_id,
//     collector_kind, evidence_source, generation_id,
//     last_ingested_at, last_observed_at, observation_count,
//     scope_id, source_system — never materialized_at) joins the
//     manifest. The read never touches fact_records; the resweep
//     maintains the summary table.
//   - #293 (pipelineStatusSelection) adds the Terraform-state
//     evidence read (terraform/state/status.go live statements,
//     unioned with the stored terraform_state model row on
//     status_summary_snapshots above): ingestion_scopes gains
//     payload and scope_kind, and fact_records (fact_id,
//     fact_kind, generation_id, observed_at, payload, scope_id)
//     joins the manifest. Both payload columns are whole JSONB
//     widenings, disclosed in the census like
//     collector_instances.configuration.
//
// PR3 (#291 operations, #292 operator-control-plane) adds one
// column: the live-activity leg (status_operations.go) joins
// fact_work_items to ingestion_scopes and projects source_key
// (source_display falls back to it; the scoped predicate matches
// on it). The leg's scope_kind and payload already landed with
// #293, its fact_work_items columns ride the whole-row grant,
// and its generation_state joins read granted scope_generations
// columns. #292 runs the operator selection: no delta.
//
// PR2 (#283 collector-readiness, #285 freshness-causality, #294
// semantic-extraction) adds no rows: #283 runs #284's identical
// operatorStatusSelection, #285 runs the pilot's identical
// selection (causalityStatusSelection is the zero selection plus
// SkipTerraformStateEvidence), and #294 runs the semantic-only
// selection's one statement over the 14 semantic_extraction_jobs
// columns above. In particular the readiness read never touches
// fact_records; its aggregate is the resweep-maintained summary
// table PR1 granted.
//
// PR4 (#286 governance, W8a lane) adds one table: the audit
// summary statement (governance/audit/store.go
// governanceAuditSummarySQL, executed by reader.go Summary
// behind StatusHandler.GovernanceAudit, auto-built by the mux
// from the same pool) reads governance_audit_events
// (actor_class, decision, event_type, occurred_at,
// reason_code, scope_class) — aggregate-only, never
// actor_id_hash or any hash/correlation column, the
// failureread line. The leaf's snapshot leg runs the operator
// selection PR1 censused: no other delta, and that selection's
// fact-evidence read never touches fact_records.
//
// PR5 (#287 hosted-readiness, #288 index) adds one table: the
// index route's tombstone aggregate
// (repository_retirement_reads.go ReadRetirementSummary,
// auto-built by the mux from the same pool) reads
// repository_retirements (readmitted_at, requested_at,
// retired_at, state) — counts and ages only, never repo_id: the
// aggregate names no repository. The leaves' snapshot legs add
// nothing (#287 runs the operator selection; #288's zero
// selection executes only statements above, its Terraform-state
// read being #293's), and their graph legs ride the separate
// graphread status adapter, never this role.
//
// The role also holds the schema probe's own rows
// (coreserve.AdminMutationSchemaProbeGrants: USAGE plus SELECT on
// eshu_schema_migrations), granted by the live fixture exactly as
// the supply-chain reader lane grants them. That last row is
// future-proofing only — nothing on this lane reads
// eshu_schema_migrations; it is held so a later pin whose probe
// shapes these columns can adopt core's probe without
// re-provisioning. The dest probe itself needs only USAGE (its
// presence reads ride pg_catalog).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "aws_freshness_triggers", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"not_before", "received_at", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "aws_scan_status", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"account_id", "api_call_count", "budget_exhausted", "collector_instance_id", "commit_status", "credential_failed", "failure_class", "failure_message", "generation_id", "last_completed_at", "last_observed_at", "last_started_at", "last_successful_at", "region", "relationship_count", "resource_count", "scope_id", "service_kind", "status", "tag_observation_count", "throttle_count", "updated_at", "warning_count"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "collector_evidence_summary", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_instance_id", "collector_kind", "evidence_source", "generation_id", "last_ingested_at", "last_observed_at", "observation_count", "scope_id", "source_system"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "collector_generation_dead_letters", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_kind", "failure_class", "last_dead_lettered_at", "replay_count", "source_system", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "collector_instances", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"bootstrap", "claims_enabled", "collector_kind", "configuration", "deactivated_at", "display_name", "enabled", "instance_id", "last_observed_at", "mode", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "collector_terminal_failure_acknowledgements", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"acknowledged_at", "collector_instance_id", "collector_kind", "failure_at", "failure_class", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "cross_scope_completion_upgrade_markers", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"marker_name"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "domain_readiness_gates", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"gate_class", "gate_unit_id", "generation_id", "ready", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_work_items", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"admission_wait_attempts", "attempt_count", "claim_until", "conflict_domain", "conflict_key", "container_image_identity_claim_epoch", "container_image_identity_v2_authorized_status", "container_image_identity_v2_required", "container_image_identity_v3_authorized_status", "container_image_identity_v3_required", "created_at", "cross_scope_completion_ack_epoch", "cross_scope_interest_ack_epoch", "cross_scope_interest_unbounded", "cross_scope_producer_relevant", "cross_scope_replay_required", "domain", "failure_class", "failure_details", "failure_message", "generation_id", "interested_digests", "interested_image_refs", "interested_repository_ids", "last_attempt_at", "last_requeue_reason", "lease_owner", "next_attempt_at", "payload", "provenance_edge_identity_upgrade_required", "reopened_at", "replay_attempt_baseline", "scope_id", "source_paced_waits", "stage", "status", "updated_at", "visible_at", "work_item_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "governance_audit_events", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"actor_class", "decision", "event_type", "occurred_at", "reason_code", "scope_class"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "graph_projection_phase_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"acceptance_unit_id", "generation_id", "keyspace", "phase", "scope_id", "source_run_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "infra_resource_entity_backfill_markers", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"marker_name"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "infra_resource_entity_dirty_repos", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"marked_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "collector_kind", "payload", "scope_id", "scope_kind", "source_key", "source_system", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "reducer_waiting_items", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"work_item_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "repository_retirements", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"readmitted_at", "requested_at", "retired_at", "state"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "repository_selection_observations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"evaluated_at", "liveness_window_seconds", "state", "upstream_classification"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"activated_at", "freshness_hint", "generation_id", "ingested_at", "observed_at", "payload", "scope_id", "status", "superseded_at", "trigger_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "semantic_extraction_jobs", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"acl_state", "actor_class", "budget_metadata", "failure_class", "guard_reason", "guard_state", "policy_reason", "policy_state", "provider_kind", "provider_profile_class", "provider_profile_id", "source_class", "status", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "shared_projection_intents", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"completed_at", "created_at", "projection_domain", "reopened_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "shared_projection_partition_leases", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"lease_expires_at", "lease_owner", "projection_domain"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "status_summary_snapshots", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"as_of", "computed_at", "model_key", "pass_duration_ms", "row_count", "rows", "schema_version", "source_sha256"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_scope_pass_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"partial_causes", "partial_evidence", "partial_since", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "vulnerability_source_states", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_instance_id", "ecosystem", "freshness_state", "last_attempt_at", "last_error_class", "last_success_at", "next_retry_at", "result_count", "scope_id", "source", "terminal_status", "updated_at", "warning_count", "window_end", "window_start"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "workflow_claim_pacing", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"domain", "engaged", "engaged_at", "signal"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "workflow_claims", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"claimed_at", "lease_expires_at", "status", "work_item_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "workflow_run_completeness", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"status", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "workflow_runs", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"status", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "workflow_work_items", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_instance_id", "collector_kind", "created_at", "last_failure_class", "last_failure_operation", "scope_id", "source_system", "status", "updated_at", "visible_at", "work_item_id"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the #289 snapshot
// SQL reads. The boot probes the role against exactly these rows —
// Probe checks censusColumns (the table/column pairs flattened from
// this manifest) and nothing else; the schema-probe rows the fixture
// also grants (AdminMutationSchemaProbeGrants) are not probed here.
// The live fixture builds the role from this manifest plus those
// probe rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
