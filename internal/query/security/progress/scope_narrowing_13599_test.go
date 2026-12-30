// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package progress

import (
	"context"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/security/remediation"
)

// TestProgressAdaptersNarrowScopeCollectorKind guards #13599:
// remediation progress work-item and AMI regression adapters must narrow
// ingestion_scopes by collector_kind so Postgres probes only Jira / AWS scopes
// instead of all 24k active ingestion scopes.
func TestProgressAdaptersNarrowScopeCollectorKind(t *testing.T) {
	t.Parallel()

	qWI := &stubQueryer{
		responses: map[string][][]any{
			"'work_item.record'": {
				{
					"fact-1", "jira:demo", "1.0.0",
					[]byte(`{"provider":"jira","provider_work_item_id":"1001","work_item_key":"DEMO-42","project_key":"DEMO","status_id":"3","status_name":"Done"}`),
				},
			},
		},
	}
	if _, err := NewPostgresWorkItemReader(qWI).ListWorkItems(context.Background(), remediation.WorkItemFilter{Limit: 10}); err != nil {
		t.Fatalf("ListWorkItems: %v", err)
	}
	if len(qWI.queries) != 3 {
		t.Fatalf("ListWorkItems emitted %d queries, want 3", len(qWI.queries))
	}
	for i, q := range qWI.queries {
		if !strings.Contains(q, "s.collector_kind IN ('jira', 'jira_cloud')") {
			t.Errorf("work-item query[%d] missing s.collector_kind IN ('jira', 'jira_cloud'):\n%s", i, q)
		}
	}

	qRegr := &stubQueryer{}
	if _, err := NewPostgresRegressionReader(qRegr).ListAMIRegressions(context.Background(), remediation.RegressionFilter{
		AccountID: "123456789012",
		Region:    "us-east-1",
		Limit:     10,
	}); err != nil {
		t.Fatalf("ListAMIRegressions: %v", err)
	}
	if len(qRegr.queries) != 1 {
		t.Fatalf("ListAMIRegressions emitted %d queries, want 1", len(qRegr.queries))
	}
	if !strings.Contains(qRegr.queries[0], "s.collector_kind IN ('aws', 'aws_cloud')") {
		t.Errorf("regression query missing s.collector_kind narrowing:\n%s", qRegr.queries[0])
	}
	if !strings.Contains(qRegr.queries[0], "s.scope_id = $") {
		t.Errorf("regression query missing s.scope_id filter pushdown:\n%s", qRegr.queries[0])
	}
}
