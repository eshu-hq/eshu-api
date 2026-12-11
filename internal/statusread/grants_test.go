// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package statusread

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the dest-authored manifest:
// every row renders through core's Statement, every table row is a
// column-level SELECT in public, the schema row is USAGE, and the
// full rendered set for the suggested role matches the census
// exactly. The acknowledgement table never carries actor_id_hash.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	grants := Grants()
	if len(grants) == 0 {
		t.Fatal("Grants must not be empty")
	}
	var rendered []string
	for _, g := range grants {
		if g.Schema != "public" {
			t.Errorf("grant %+v: schema = %q, want public", g, g.Schema)
		}
		switch g.Kind {
		case coreserve.AdminMutationObjectSchema:
			if g.Privilege != coreserve.AdminMutationPrivilegeUsage || g.Table != "" || len(g.Columns) != 0 {
				t.Errorf("schema row = %+v, want bare USAGE", g)
			}
		case coreserve.AdminMutationObjectTable:
			if g.Privilege != coreserve.AdminMutationPrivilegeSelect || g.Table == "" || len(g.Columns) == 0 {
				t.Errorf("table row = %+v, want a column-level SELECT", g)
			}
			if !slices.IsSorted(g.Columns) {
				t.Errorf("table %s: columns %v are not sorted", g.Table, g.Columns)
			}
			if g.Table == "collector_terminal_failure_acknowledgements" && slices.Contains(g.Columns, "actor_id_hash") {
				t.Errorf("acknowledgements row grants actor_id_hash; the ack-cover predicate never reads it")
			}
			if g.Table == "governance_audit_events" && slices.Contains(g.Columns, "actor_id_hash") {
				t.Errorf("governance audit row grants actor_id_hash; the summary statement never reads it")
			}
			if g.Table == "repository_retirements" && slices.Contains(g.Columns, "repo_id") {
				t.Errorf("retirements row grants repo_id; the tombstone aggregate never reads it")
			}
		default:
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	want := []string{
		`GRANT SELECT ("acknowledged_at", "collector_instance_id", "collector_kind", "failure_at", "failure_class", "scope_id") ON TABLE "public"."collector_terminal_failure_acknowledgements" TO "eshu_api_status_read"`,
		`GRANT SELECT ("account_id", "api_call_count", "budget_exhausted", "collector_instance_id", "commit_status", "credential_failed", "failure_class", "failure_message", "generation_id", "last_completed_at", "last_observed_at", "last_started_at", "last_successful_at", "region", "relationship_count", "resource_count", "scope_id", "service_kind", "status", "tag_observation_count", "throttle_count", "updated_at", "warning_count") ON TABLE "public"."aws_scan_status" TO "eshu_api_status_read"`,
		`GRANT SELECT ("acl_state", "actor_class", "budget_metadata", "failure_class", "guard_reason", "guard_state", "policy_reason", "policy_state", "provider_kind", "provider_profile_class", "provider_profile_id", "source_class", "status", "updated_at") ON TABLE "public"."semantic_extraction_jobs" TO "eshu_api_status_read"`,
		`GRANT SELECT ("activated_at", "freshness_hint", "generation_id", "ingested_at", "observed_at", "payload", "scope_id", "status", "superseded_at", "trigger_kind") ON TABLE "public"."scope_generations" TO "eshu_api_status_read"`,
		`GRANT SELECT ("active_generation_id", "collector_kind", "payload", "scope_id", "scope_kind", "source_key", "source_system", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_status_read"`,
		`GRANT SELECT ("collector_instance_id", "collector_kind", "evidence_source", "generation_id", "last_ingested_at", "last_observed_at", "observation_count", "scope_id", "source_system") ON TABLE "public"."collector_evidence_summary" TO "eshu_api_status_read"`,
		`GRANT SELECT ("fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id") ON TABLE "public"."fact_records" TO "eshu_api_status_read"`,
		`GRANT SELECT ("as_of", "computed_at", "model_key", "pass_duration_ms", "row_count", "rows", "schema_version", "source_sha256") ON TABLE "public"."status_summary_snapshots" TO "eshu_api_status_read"`,
		`GRANT SELECT ("admission_wait_attempts", "attempt_count", "claim_until", "conflict_domain", "conflict_key", "container_image_identity_claim_epoch", "container_image_identity_v2_authorized_status", "container_image_identity_v2_required", "container_image_identity_v3_authorized_status", "container_image_identity_v3_required", "created_at", "cross_scope_completion_ack_epoch", "cross_scope_interest_ack_epoch", "cross_scope_interest_unbounded", "cross_scope_producer_relevant", "cross_scope_replay_required", "domain", "failure_class", "failure_details", "failure_message", "generation_id", "interested_digests", "interested_image_refs", "interested_repository_ids", "last_attempt_at", "last_requeue_reason", "lease_owner", "next_attempt_at", "payload", "provenance_edge_identity_upgrade_required", "reopened_at", "replay_attempt_baseline", "scope_id", "source_paced_waits", "stage", "status", "updated_at", "visible_at", "work_item_id") ON TABLE "public"."fact_work_items" TO "eshu_api_status_read"`,
		`GRANT SELECT ("bootstrap", "claims_enabled", "collector_kind", "configuration", "deactivated_at", "display_name", "enabled", "instance_id", "last_observed_at", "mode", "updated_at") ON TABLE "public"."collector_instances" TO "eshu_api_status_read"`,
		`GRANT SELECT ("claimed_at", "lease_expires_at", "status", "work_item_id") ON TABLE "public"."workflow_claims" TO "eshu_api_status_read"`,
		`GRANT SELECT ("collector_instance_id", "collector_kind", "created_at", "last_failure_class", "last_failure_operation", "scope_id", "source_system", "status", "updated_at", "visible_at", "work_item_id") ON TABLE "public"."workflow_work_items" TO "eshu_api_status_read"`,
		`GRANT SELECT ("collector_instance_id", "ecosystem", "freshness_state", "last_attempt_at", "last_error_class", "last_success_at", "next_retry_at", "result_count", "scope_id", "source", "terminal_status", "updated_at", "warning_count", "window_end", "window_start") ON TABLE "public"."vulnerability_source_states" TO "eshu_api_status_read"`,
		`GRANT SELECT ("collector_kind", "failure_class", "last_dead_lettered_at", "replay_count", "source_system", "status") ON TABLE "public"."collector_generation_dead_letters" TO "eshu_api_status_read"`,
		`GRANT SELECT ("completed_at", "created_at", "projection_domain", "reopened_at") ON TABLE "public"."shared_projection_intents" TO "eshu_api_status_read"`,
		`GRANT SELECT ("acceptance_unit_id", "generation_id", "keyspace", "phase", "scope_id", "source_run_id") ON TABLE "public"."graph_projection_phase_state" TO "eshu_api_status_read"`,
		`GRANT SELECT ("gate_class", "gate_unit_id", "generation_id", "ready", "scope_id") ON TABLE "public"."domain_readiness_gates" TO "eshu_api_status_read"`,
		`GRANT SELECT ("actor_class", "decision", "event_type", "occurred_at", "reason_code", "scope_class") ON TABLE "public"."governance_audit_events" TO "eshu_api_status_read"`,
		`GRANT SELECT ("domain", "engaged", "engaged_at", "signal") ON TABLE "public"."workflow_claim_pacing" TO "eshu_api_status_read"`,
		`GRANT SELECT ("readmitted_at", "requested_at", "retired_at", "state") ON TABLE "public"."repository_retirements" TO "eshu_api_status_read"`,
		`GRANT SELECT ("evaluated_at", "liveness_window_seconds", "state", "upstream_classification") ON TABLE "public"."repository_selection_observations" TO "eshu_api_status_read"`,
		`GRANT SELECT ("lease_expires_at", "lease_owner", "projection_domain") ON TABLE "public"."shared_projection_partition_leases" TO "eshu_api_status_read"`,
		`GRANT SELECT ("marked_at") ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_status_read"`,
		`GRANT SELECT ("marker_name") ON TABLE "public"."cross_scope_completion_upgrade_markers" TO "eshu_api_status_read"`,
		`GRANT SELECT ("marker_name") ON TABLE "public"."infra_resource_entity_backfill_markers" TO "eshu_api_status_read"`,
		`GRANT SELECT ("partial_causes", "partial_evidence", "partial_since", "scope_id") ON TABLE "public"."supply_chain_impact_scope_pass_state" TO "eshu_api_status_read"`,
		`GRANT SELECT ("not_before", "received_at", "status") ON TABLE "public"."aws_freshness_triggers" TO "eshu_api_status_read"`,
		`GRANT SELECT ("status", "updated_at") ON TABLE "public"."workflow_run_completeness" TO "eshu_api_status_read"`,
		`GRANT SELECT ("status", "updated_at") ON TABLE "public"."workflow_runs" TO "eshu_api_status_read"`,
		`GRANT SELECT ("work_item_id") ON TABLE "public"."reducer_waiting_items" TO "eshu_api_status_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_status_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants differ:\ngot  %s\nwant %s", strings.Join(rendered, "\n"), strings.Join(want, "\n"))
	}
}

// TestGrantsReturnsACopy pins that a caller cannot mutate the manifest.
func TestGrantsReturnsACopy(t *testing.T) {
	first := Grants()
	first[0].Table = "mutated"
	for _, g := range Grants() {
		if g.Table == "mutated" {
			t.Fatal("Grants must return a copy")
		}
	}
}

// TestReaderRoleName pins the suggested login role the census names.
func TestReaderRoleName(t *testing.T) {
	if ReaderRole != "eshu_api_status_read" {
		t.Fatalf("ReaderRole = %q", ReaderRole)
	}
}
