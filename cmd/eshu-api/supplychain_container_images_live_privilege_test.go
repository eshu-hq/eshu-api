// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "testing"

// requireContainerLeastPrivilege proves the shared reader role
// holds exactly the L-ADV + L-CIMG union census for the container
// surfaces: every newly granted column read succeeds — through the
// security-invoker view and on its underlying tables — and every
// read past the union is denied (42501), including the support-set
// table the view never joins and advisory excess the shared role
// must not accumulate beyond the union manifest.
func requireContainerLeastPrivilege(t *testing.T, db *retireLiveDB, r liveRole) {
	t.Helper()
	granted := []string{
		`SELECT collector_kind, deactivated_at, enabled FROM collector_instances`,
		`SELECT EXISTS (SELECT 1 FROM collector_instances WHERE collector_kind = 'oci_registry' AND enabled = TRUE AND deactivated_at IS NULL)`,
		`SELECT activation_epoch, base_image_for_repository_ids, build_provenance_repository_ids, canonical_id, canonical_writes, cause, collector_kind, digest, evidence_fact_ids, fencing_token, generation_id, identity_id, identity_strength, image_ref, ingested_at, missing_evidence, observed_at, outcome, published_claim_epoch, reason, repository_id, scope_id, service_ids, set_id, source_confidence, source_fact_key, source_layers, source_repository_ids, source_revision, source_revision_provenance, source_system, support_id, workload_ids FROM container_image_identity_current_supports`,
		`SELECT activation_epoch, active_generation_id, active_set_id, cause, collector_kind, fencing_token, ingested_at, observed_at, published_claim_epoch, scope_id, source_confidence, source_fact_key, source_system FROM container_image_identity_scope_state`,
		`SELECT base_image_for_repository_ids, build_provenance_repository_ids, canonical_writes, digest, evidence_fact_ids, identity_strength, image_ref, missing_evidence, outcome, reason, repository_id, service_ids, set_id, source_layers, source_repository_ids, source_revision, source_revision_provenance, support_id, workload_ids FROM container_image_identity_supports`,
		`SELECT collector_kind, fencing_token, ingested_at, source_fact_key, source_system FROM fact_records`,
	}
	denied := []string{
		`SELECT count(*) FROM container_image_identity_support_sets`,
		`SELECT set_id FROM container_image_identity_support_sets`,
		`SELECT last_set_id FROM container_image_identity_scope_state`,
		`SELECT last_set_hash FROM container_image_identity_scope_state`,
		`SELECT updated_at FROM container_image_identity_scope_state`,
		// collector_instances.configuration and instance_id and
		// the canonical-winners table joined the union census with
		// L-IMPACT (the impact authority and readiness SQL reads
		// them); collector excess past those columns stays denied.
		`SELECT sealed_credential FROM identity_bootstrap_credentials`,
		`SELECT template_dialect FROM content_files`,
		// Advisory excess past the union stays denied on the
		// shared role: grants accumulate per leaf, never widen.
		`SELECT source_count FROM supply_chain_impact_canonical_winners`,
		`SELECT count(*) FROM advisory_catalog_dirty_scopes`,
		`SELECT materialized_at FROM advisory_catalog_rollup`,
		// workflow_work_items joined the union census with
		// L-SECALERT (the classifier reads it), and the
		// support-set table is already denied above, so this
		// probe rides scanner_advisory_public_registrations:
		// the planner-eliminated advisory chain grants no
		// column of it, and no landed leaf reads it.
		`SELECT count(*) FROM scanner_advisory_public_registrations`,
		`SELECT * FROM collector_instances`,
		`SELECT * FROM container_image_identity_scope_state`,
	}
	// Writes on the view itself are refused as not-updatable
	// (55000/42809) before privilege checks, so the 42501 write
	// legs ride the underlying tables.
	for _, table := range []string{"container_image_identity_supports", "collector_instances"} {
		denied = append(denied,
			`INSERT INTO `+table+` DEFAULT VALUES`,
			`DELETE FROM `+table,
			`TRUNCATE `+table)
	}
	for _, q := range granted {
		if got := db.sqlStateAs(t, r, q); got != "" {
			t.Fatalf("granted read %.60q = %s, want success", q, got)
		}
	}
	for _, q := range denied {
		if got := db.sqlStateAs(t, r, q); got != sqlStateDenied {
			t.Errorf("%s as the reader = %q, want %s", q, got, sqlStateDenied)
		}
	}
}
