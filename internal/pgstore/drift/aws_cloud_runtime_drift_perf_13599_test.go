// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package drift

import (
	"strings"
	"testing"
)

// TestAWSCloudRuntimeDriftFindingsPrunesPartitionAndCollectorKind guards #13599:
// AWS runtime drift finding queries must prune fact_records to
// domain_family = 'reducer_derived' and narrow ingestion_scopes to AWS scopes
// (including pushing account/region scope_id filters onto scope.scope_id) so
// Postgres never scans unrelated partitions or non-AWS scopes.
func TestAWSCloudRuntimeDriftFindingsPrunesPartitionAndCollectorKind(t *testing.T) {
	t.Parallel()

	for _, countOnly := range []bool{false, true} {
		sqlText, _ := buildAWSCloudRuntimeDriftFindingQuery(countOnly, AWSCloudRuntimeDriftFindingFilter{
			AccountID: "123456789012",
			Limit:     100,
		})
		if !strings.Contains(sqlText, "fact.domain_family = 'reducer_derived'") {
			t.Fatalf("countOnly=%v missing fact.domain_family = 'reducer_derived':\n%s", countOnly, sqlText)
		}
		if !strings.Contains(sqlText, "scope.collector_kind IN ('aws', 'aws_cloud')") {
			t.Fatalf("countOnly=%v missing scope.collector_kind narrowing:\n%s", countOnly, sqlText)
		}
		if !strings.Contains(sqlText, "scope.scope_id LIKE") {
			t.Fatalf("countOnly=%v missing scope.scope_id LIKE pushdown for account filter:\n%s", countOnly, sqlText)
		}
	}

	for name, sqlText := range map[string]string{
		"unscoped_selector": listActiveReplatformingScopesSQL,
		"scoped_selector":   listScopedActiveReplatformingScopesSQL,
	} {
		if !strings.Contains(sqlText, "fact.domain_family = 'reducer_derived'") {
			t.Errorf("%s missing fact.domain_family = 'reducer_derived':\n%s", name, sqlText)
		}
	}
}
