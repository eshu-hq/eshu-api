// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import coreserve "github.com/eshu-hq/eshu/go/coreserve"

// cloudPostureGrants extends the supply-chain reader role with least-privilege
// column-level SELECT grants for the six migration-482 cloud posture read-model
// tables read by the Wave 3 (#12458/#12514) DevSecOps security routes wired on
// s.supplyChainLibrary (parent 764a2ee1976d):
//
//   - GET /api/v0/security/compute-posture/summary & /compute-posture
//     (cloudposture/posture_store.go, posture_rollup.go, account_store.go):
//     cloud_vulnerability_posture_current (35 cols) and
//     cloud_account_metadata_current (13 cols).
//   - GET /api/v0/security/remediation/progress
//     (security/progress/handler.go, regression_adapter.go, work_item_adapter.go,
//     cloudposture/snapshot_store.go, finding_store.go, posture_store.go,
//     account_store.go, trusted_advisor_resources_store.go):
//     cloud_vulnerability_snapshots (24 cols),
//     cloud_vulnerability_findings (34 cols), plus posture/account/TA resources
//     and already-granted fact_records / ingestion_scopes / scope_generations.
//   - GET /api/v0/security/trusted-advisor/checks/summary, /checks, /resources
//     (cloudposture/trusted_advisor_checks_store.go,
//     trusted_advisor_resources_store.go, trusted_advisor_rollup.go):
//     cloud_trusted_advisor_checks_current (25 cols) and
//     cloud_trusted_advisor_resources_current (23 cols).
var cloudPostureGrants = []coreserve.AdminMutationGrant{
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "cloud_account_metadata_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"account_id", "alias", "environment", "fencing_token", "generation_id", "observed_at", "org_unit_id", "org_unit_path", "provider", "scope_id", "status", "tags", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "cloud_trusted_advisor_checks_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"account_id", "aws_service", "category", "check_id", "console_url", "dedup_key", "description", "error_count", "fencing_token", "generation_id", "last_updated_at", "name", "observed_at", "ok_count", "pillars", "provider", "recommendation_arn", "recommended_action", "region", "scope_id", "source", "status", "suppressed_count", "updated_at", "warning_count"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "cloud_trusted_advisor_resources_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"account_id", "aws_service", "check_id", "correlation_anchors", "dedup_key", "exclusion_status", "fencing_token", "generation_id", "is_excluded", "last_updated_at", "metadata", "observed_at", "provider", "recommendation_arn", "region", "resource_arn", "resource_id", "resource_type", "scope_id", "source", "status", "target_resource_id", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "cloud_vulnerability_findings", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"account_id", "archived_count", "cve_id", "dedup_key", "epss_score", "exploit_available", "fencing_token", "finding_id", "finding_type", "first_seen_at", "fix_available", "fixed_version", "generation_id", "image_digest", "image_tags", "installed_version", "last_seen_at", "observed_at", "package_name", "platform", "provider", "record_state", "region", "remediation_action", "repository_name", "resource_arn", "resource_id", "resource_type", "scope_id", "severity_label", "severity_score", "source_service", "title", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "cloud_vulnerability_posture_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"account_id", "critical_count", "critical_with_exploit_and_fix_count", "eol_status", "exposure_tier", "fencing_token", "fix_app_dep", "fix_kernel_reboot", "fix_os_update", "generation_id", "high_count", "image_digest", "image_tags", "informational_count", "last_scanned_at", "low_count", "medium_count", "no_fix_yet", "observed_at", "open_internet_ports", "platform", "provider", "public_exploit_count", "region", "repository_name", "resource_arn", "resource_id", "resource_type", "scan_status", "scan_status_reason", "scope_id", "source_service", "total_findings_count", "truncated", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "cloud_vulnerability_snapshots", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"account_id", "captured_at", "cve_id", "exploit_available", "finding_key", "fix_available", "fixed_version", "generation_id", "image_digest", "installed_version", "last_scanned_at", "package_name", "platform", "provider", "region", "resource_active", "resource_id", "resource_type", "scan_status", "scope_id", "severity_label", "snapshot_date", "source_service", "truncated"},
	},
}
