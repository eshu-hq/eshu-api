// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"strings"
	"testing"
)

// TestBuildCloudInventoryIdentitiesNarrowsCollectorKind guards #13599:
// GET /api/v0/cloud/inventory must narrow ingestion_scopes by cloud
// collector_kind instead of joining across all 24k scopes (including
// vulnerability_intelligence) before probing reducer_cloud_resource_identity.
func TestBuildCloudInventoryIdentitiesNarrowsCollectorKind(t *testing.T) {
	t.Parallel()

	t.Run("unfiltered_narrows_to_cloud_collectors", func(t *testing.T) {
		t.Parallel()
		sqlText, _ := buildCloudInventoryIdentitiesSQL(cloudInventoryFilter{AllScopes: true, Limit: 10})
		if !strings.Contains(sqlText, "scope.collector_kind IN (") {
			t.Fatalf("unfiltered cloud inventory SQL must narrow scope.collector_kind:\n%s", sqlText)
		}
		for _, kind := range []string{"'aws'", "'gcp'", "'azure'", "'cloudflare'"} {
			if !strings.Contains(sqlText, kind) {
				t.Errorf("unfiltered cloud inventory SQL missing collector_kind %s:\n%s", kind, sqlText)
			}
		}
	})

	t.Run("provider_filter_narrows_collector_kind", func(t *testing.T) {
		t.Parallel()
		sqlText, _ := buildCloudInventoryIdentitiesSQL(cloudInventoryFilter{AllScopes: true, Provider: "aws", Limit: 10})
		if !strings.Contains(sqlText, "scope.collector_kind IN ('aws', 'aws_cloud')") {
			t.Fatalf("provider=aws cloud inventory SQL must narrow scope.collector_kind to aws/aws_cloud:\n%s", sqlText)
		}
	})

	t.Run("pre_rollout_probe_also_narrows_collector_kind", func(t *testing.T) {
		t.Parallel()
		sqlText, _ := buildCloudInventoryPreRolloutProbeSQL(cloudInventoryFilter{AllScopes: true, Provider: "gcp"})
		if !strings.Contains(sqlText, "scope.collector_kind IN ('gcp', 'gcp_cloud')") {
			t.Fatalf("pre-rollout probe SQL must narrow scope.collector_kind to gcp/gcp_cloud:\n%s", sqlText)
		}
	})
}
