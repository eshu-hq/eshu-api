// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSharedShapes_ValidJSON verifies every constant in the verbatim-mirrored
// upstream shared_shapes.go parses as valid JSON so future upstream schema
// additions stay well-formed even when referenced only by unmounted subsets.
func TestSharedShapes_ValidJSON(t *testing.T) {
	t.Parallel()
	shapes := map[string]string{
		"queueSnapshotSchema":                queueSnapshotSchema,
		"healthSchema":                       healthSchema,
		"stageSummaryItemSchema":             stageSummaryItemSchema,
		"domainBacklogItemSchema":            domainBacklogItemSchema,
		"queueBlockageItemSchema":            queueBlockageItemSchema,
		"scopeActivitySchema":                scopeActivitySchema,
		"namedCountItemSchema":               namedCountItemSchema,
		"coordinatorSchema":                  coordinatorSchema,
		"diagnosticPathItemSchema":           diagnosticPathItemSchema,
		"semanticQueueSchema":                semanticQueueSchema,
		"semanticBudgetSchema":               semanticBudgetSchema,
		"semanticAuditSchema":                semanticAuditSchema,
		"awsMaterializationSchema":           awsMaterializationSchema,
		"semanticProviderProfilesSchema":     semanticProviderProfilesSchema,
		"semanticExtractionSchema":           semanticExtractionSchema,
		"terraformStateSchema":               terraformStateSchema,
		"awsMaterializationDomainItemSchema": awsMaterializationDomainItemSchema,
	}
	for name, raw := range shapes {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Errorf("%s is invalid JSON: %v", name, err)
		}
	}
}

func TestStatusOpenAPIFragmentsExposeReconciledCounts(t *testing.T) {
	t.Parallel()

	var queueSchema map[string]any
	if err := json.Unmarshal([]byte(queueSnapshotSchema), &queueSchema); err != nil {
		t.Fatalf("unmarshal queueSnapshotSchema: %v", err)
	}
	queueProps, _ := queueSchema["properties"].(map[string]any)
	for _, field := range []string{
		"fact_outstanding",
		"fact_in_flight",
		"domain_backlog_outstanding_total",
		"domain_backlog_in_flight_total",
		"shared_projection_outstanding",
		"shared_projection_in_flight",
		"combined_outstanding",
		"combined_in_flight",
	} {
		if _, ok := queueProps[field]; !ok {
			t.Errorf("queueSnapshotSchema missing reconciled field %q", field)
		}
	}

	var readinessSchema map[string]any
	if err := json.Unmarshal([]byte(collectorReadinessResponseSchema), &readinessSchema); err != nil {
		t.Fatalf("unmarshal collectorReadinessResponseSchema: %v", err)
	}
	readinessProps, _ := readinessSchema["properties"].(map[string]any)
	if _, ok := readinessProps["status_counts"]; !ok {
		t.Error("collectorReadinessResponseSchema missing status_counts")
	}

	for name, fragment := range map[string]struct {
		raw  string
		want string
	}{
		"Operations":        {raw: Operations, want: `"domain_backlogs_truncated"`},
		"StatusReads":       {raw: StatusReads, want: `"domain_backlog_outstanding_total"`},
		"StatusExtraReads":  {raw: StatusExtraReads, want: `"node_count"`},
		"StatusIndexLegacy": {raw: StatusIndexLegacy, want: `"relationship_count"`},
	} {
		var parsed map[string]any
		wrapped := "{" + strings.TrimRight(strings.TrimSpace(fragment.raw), ",") + "}"
		if err := json.Unmarshal([]byte(wrapped), &parsed); err != nil {
			t.Errorf("%s is invalid JSON: %v", name, err)
		}
		if !strings.Contains(fragment.raw, fragment.want) {
			t.Errorf("%s missing expected reconciled schema token %s", name, fragment.want)
		}
	}
}
