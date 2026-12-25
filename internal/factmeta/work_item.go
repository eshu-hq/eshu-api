// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package factmeta

import "slices"

// Work-item fact kind constants and schema version.
const (
	WorkItemRecordFactKind            = "work_item.record"
	WorkItemTransitionFactKind        = "work_item.transition"
	WorkItemExternalLinkFactKind      = "work_item.external_link"
	WorkItemProjectMetadataFactKind   = "work_item.project_metadata"
	WorkItemIssueTypeMetadataFactKind = "work_item.issue_type_metadata"
	WorkItemStatusMetadataFactKind    = "work_item.status_metadata"
	WorkItemWorkflowMetadataFactKind  = "work_item.workflow_metadata"
	WorkItemFieldMetadataFactKind     = "work_item.field_metadata"
	WorkItemMetadataWarningFactKind   = "work_item.metadata_warning"

	WorkItemSchemaVersionV1 = "1.0.0"

	// CICDWarningFactKind identifies non-fatal CI/CD collection warnings.
	CICDWarningFactKind = "ci.warning"

	// VulnerabilityOSPackageFactKind identifies OS package facts emitted by
	// container/host image scanners.
	VulnerabilityOSPackageFactKind = "vulnerability.os_package"

	// ScannerWorkerAnalysisFactKind identifies one source fact emitted by an
	// external scanner worker.
	ScannerWorkerAnalysisFactKind = "scanner_worker.analysis"
)

var workItemFactKinds = []string{
	WorkItemRecordFactKind,
	WorkItemTransitionFactKind,
	WorkItemExternalLinkFactKind,
	WorkItemProjectMetadataFactKind,
	WorkItemIssueTypeMetadataFactKind,
	WorkItemStatusMetadataFactKind,
	WorkItemWorkflowMetadataFactKind,
	WorkItemFieldMetadataFactKind,
	WorkItemMetadataWarningFactKind,
}

// WorkItemFactKinds returns the accepted work-item fact kinds in
// source-contract order.
func WorkItemFactKinds() []string {
	return slices.Clone(workItemFactKinds)
}
