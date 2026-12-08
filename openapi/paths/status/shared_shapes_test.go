// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

import (
	"encoding/json"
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
