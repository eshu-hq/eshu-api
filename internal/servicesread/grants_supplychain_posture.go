// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

import coreserve "github.com/eshu-hq/eshu/go/coreserve"

// supplyChainPostureGrants extends the services reader role for the
// service-story supply-chain posture enrichment (eshu-hq/eshu#12259, parent
// 0e788b41b2f0). query.NewCoreServeMux wires
// supplyreadmodel.NewPostureEnricher(reader) into the entity handler
// (serve_router.go), and entity/service_story_seam.go calls
// PostureEnricher.ForService from BuildServiceStoryEnvelope, so
// GET /api/v0/services/{service_name}/story and the #280 intelligence report
// run these statements on this pool (supply/readmodel/posture.go,
// posture_sql.go):
//
//   - buildCodeScanningPostureCountQuery, buildCodeScanningPostureTopRulesQuery,
//     and buildSecretScanningPostureQuery: security_scanning_alerts_current
//     (alert_kind, repository_id, rule_id, scope_id, secret_type, severity,
//     state, validity). Secret scanning reads only state, validity, and the
//     detector pattern name; the table has no raw secret, snippet, SARIF
//     message, or comment column.
//   - buildPackagePostureCountQuery and buildPackagePostureSampleQuery:
//     sbom_components_current (component_key, document_id, ecosystem,
//     licenses, package_name, purl, repository_ids, scope_id, version,
//     workload_ids).
//   - buildCVEImpactPostureQuery: supply_chain_impact_finding_supports
//     (canonical_key, fact_id, generation_id, has_payload_finding_id,
//     impact_status, owner_scope_id, payload, priority_score, repository_id,
//     scope_id, severity_bucket, suppression_state),
//     scanner_image_result_fact_classifications (finding_fact_id, lifecycle,
//     source_class), and scanner_image_result_fact_associations
//     (finding_fact_id), joined to ingestion_scopes and scope_generations.
//   - buildDependabotPostureQuery: fact_records (fact_id, fact_kind,
//     generation_id, ingested_at, is_tombstone, observed_at, payload,
//     scope_id), ingestion_scopes (active_generation_id, scope_id), and
//     scope_generations (generation_id, scope_id, status) — all already in
//     baseGrants (+0 columns).
//
// Total: +5 tables, +34 columns.
var supplyChainPostureGrants = []coreserve.AdminMutationGrant{
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "sbom_components_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"component_key", "document_id", "ecosystem", "licenses", "package_name",
			"purl", "repository_ids", "scope_id", "version", "workload_ids",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_result_fact_associations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"finding_fact_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_result_fact_classifications", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"finding_fact_id", "lifecycle", "source_class"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "security_scanning_alerts_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"alert_kind", "repository_id", "rule_id", "scope_id", "secret_type", "severity", "state", "validity"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_finding_supports", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"canonical_key", "fact_id", "generation_id", "has_payload_finding_id", "impact_status",
			"owner_scope_id", "payload", "priority_score", "repository_id", "scope_id",
			"severity_bucket", "suppression_state",
		},
	},
}
