// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import coreserve "github.com/eshu-hq/eshu/go/coreserve"

// readModelGrants extends the supply-chain reader role with least-privilege
// column-level SELECT grants for current-state read-model tables read by
// routes wired on s.supplyChainLibrary:
//
//   - Supply-chain impact Kubernetes namespace environment attribution
//     (eshu-hq/eshu#12920, #12947; impact/runtime_repository_sql.go,
//     impact/grouped_inventory_sql.go, impact/runtime_environment_store.go):
//     kubernetes_live_objects_current (migration 466, 9 cols) — the exact
//     columns referenced by supplyChainKubernetesNamespaceLatestActiveSQL
//     (runtime-filter and grouped inventory group_by=environment) and
//     SelectKubernetesNamespaceEnvironmentsByDigestQuery (digest hydration).
//     Write-side bookkeeping (generation_id, fencing_token, updated_at) and
//     non-Namespace columns (uid, environment, metadata_summary, etc.) are
//     not granted.
//   - GET /api/v0/supply-chain/sbom-components
//     (BuildListSBOMComponentsQuery, eshu-hq/eshu#12257/#12258/#12259,
//     migration 497): sbom_components_current (19 cols), exactly
//     sbomComponentColumns, which also covers every filter, grant, keyset,
//     and ORDER BY column.
//   - GET /api/v0/supply-chain/code-scanning/alerts and
//     GET /api/v0/supply-chain/secret-scanning/alerts
//     (BuildListScanningAlertsQuery, migration 497):
//     security_scanning_alerts_current (38 cols), the union of
//     codeScanningAlertColumns and secretScanningAlertColumns plus the
//     alert_kind discriminator. The table is metadata only by schema
//     (migration 497): it has no raw secret, matched snippet, SARIF message,
//     or free-text comment column, so no granted column can carry one.
//   - Bounded-coverage omission on the same two alert lists
//     (BuildListIncompleteScanningAlertCoverageQuery, coverage_sql.go,
//     migration 534, eshu#13052/#12785):
//     security_scanning_alert_coverage_current (8 cols: scope_id,
//     alert_kind, provider, generation_id, coverage_state, truncated,
//     incomplete_reasons, observed_at — exactly coverageColumns plus the
//     grant and ORDER BY columns the query names; fencing_token,
//     pages_fetched, state_filter, source_freshness, and updated_at are
//     write-side or unqueried and stay ungranted).
//
// generation_id, fencing_token, and updated_at on all three tables are
// write-side bookkeeping and are not granted. Repository selector
// resolution reuses the content-catalog rows already in baseGrants.
var readModelGrants = []coreserve.AdminMutationGrant{
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "kubernetes_live_objects_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"api_version", "cluster_id", "kind", "labels", "name",
			"namespace", "object_id", "observed_at", "scope_id",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "sbom_components_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"component_id", "component_key", "component_type", "cpe", "dependency_scope",
			"document_id", "ecosystem", "fact_id", "licenses", "observed_at",
			"package_id", "package_name", "purl", "repository_ids", "scope_id",
			"subject_digest", "supplier_name", "version", "workload_ids",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "security_scanning_alert_coverage_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"alert_kind", "coverage_state", "generation_id", "incomplete_reasons",
			"observed_at", "provider", "scope_id", "truncated",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "security_scanning_alerts_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"alert_key", "alert_kind", "category", "closed_at", "commit_sha",
			"cwes", "dismissed_reason", "end_line", "fact_id", "file_path",
			"location_type", "multi_repo", "observed_at", "provider", "provider_alert_id",
			"provider_alert_number", "provider_created_at", "provider_repository_id", "provider_updated_at", "publicly_leaked",
			"push_protection_bypassed", "ref", "repository_id", "repository_name", "resolution",
			"rule_id", "rule_name", "rule_severity", "scope_id", "secret_type",
			"secret_type_display_name", "severity", "source_url", "start_line", "state",
			"tool_name", "tool_version", "validity",
		},
	},
}
