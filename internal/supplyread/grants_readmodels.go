// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import coreserve "github.com/eshu-hq/eshu/go/coreserve"

// readModelGrants extends the supply-chain reader role with least-privilege
// column-level SELECT grants for the two migration 497 current-state
// read-model tables read by the three supply/readmodel routes wired on
// s.supplyChainLibrary (eshu-hq/eshu#12257/#12258/#12259, parent
// 0b4b268b930b; supply/readmodel/sql.go and store.go):
//
//   - GET /api/v0/supply-chain/sbom-components
//     (BuildListSBOMComponentsQuery): sbom_components_current (19 cols),
//     exactly sbomComponentColumns, which also covers every filter, grant,
//     keyset, and ORDER BY column.
//   - GET /api/v0/supply-chain/code-scanning/alerts and
//     GET /api/v0/supply-chain/secret-scanning/alerts
//     (BuildListScanningAlertsQuery): security_scanning_alerts_current
//     (38 cols), the union of codeScanningAlertColumns and
//     secretScanningAlertColumns plus the alert_kind discriminator. The
//     table is metadata only by schema (migration 497): it has no raw
//     secret, matched snippet, SARIF message, or free-text comment column,
//     so no granted column can carry one.
//
// generation_id, fencing_token, and updated_at on both tables are
// write-side bookkeeping and are not granted. Repository selector
// resolution reuses the content-catalog rows already in baseGrants.
var readModelGrants = []coreserve.AdminMutationGrant{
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
