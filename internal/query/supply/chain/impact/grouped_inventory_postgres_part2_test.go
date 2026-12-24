// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"strings"
	"testing"
)

// TestGroupedInventoryEnvironmentIncludesAWSImageReferenceLeg pins the #12341
// wiring contract across all four grouped inventory routes:
// GroupedInventoryByEnvironment carries the digest-anchored
// aws_image_reference leg alongside the CI/CD and Kubernetes legs, and the
// runtime-filter digest surface carries the matching account arm so
// bucket==filter parity holds. The bucket-column and guard pins live in
// TestGroupedInventoryAWSLegPinsBucketColumnAndGuards, which asserts against
// the leg and filter-CTE variables themselves (the composed query also
// satisfies bare substrings like 'account_id' through sibling legs, so it
// cannot pin them). The map-leg wiring pin lives here: the environment map
// rows must contain the AWS leg itself, so deleting the leg from
// groupedInventoryMapRowsSQL fails this test without a database.
func TestGroupedInventoryEnvironmentIncludesAWSImageReferenceLeg(t *testing.T) {
	builders := map[string]func(GroupedInventoryDimension) (string, error){
		"winners":    groupedInventoryQuery,
		"supplement": groupedInventorySupplementQuery,
		"supports":   groupedInventorySupportsQuery,
		"image":      groupedInventoryImageQuery,
	}
	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			query, err := build(GroupedInventoryByEnvironment)
			if err != nil {
				t.Fatalf("build(%s) error = %v", name, err)
			}
			for _, want := range []string{
				"'aws_image_reference'",
				"runtime_aws_environment_matches",
				"runtime_filter_digests",
			} {
				if !strings.Contains(query, want) {
					t.Fatalf("%s environment grouped query missing AWS marker %q", name, want)
				}
			}
			assertGroupedPlaceholdersBound(t, query, groupedInventoryArgCount)
		})
	}
	// The composed-query markers above are also satisfied by the
	// runtime-filter CTE, so they stay green when the grouped map leg is
	// deleted. Pin the map rows themselves: the environment map must carry
	// the digest-anchored AWS leg (ref_fact alias, account-id bucket, ECS
	// deployment-evidence guard), so removing the leg from
	// groupedInventoryMapRowsSQL fails here without a database.
	mapRows, err := groupedInventoryMapRowsSQL(GroupedInventoryByEnvironment)
	if err != nil {
		t.Fatalf("groupedInventoryMapRowsSQL(ByEnvironment) error = %v", err)
	}
	for _, want := range []string{
		"FROM fact_records AS ref_fact",
		"BTRIM(ref_fact.payload->>'account_id') AS dim_id",
		"ref_fact.payload->>'service_kind' = 'ecs'",
		"ref_fact.is_tombstone = FALSE",
	} {
		if !strings.Contains(mapRows, want) {
			t.Fatalf("environment map rows missing AWS leg marker %q", want)
		}
	}
}

// TestGroupedInventoryEnvironmentIncludesKubernetesNamespaceLeg pins the #12160
// Shape 1 SQL contract across all four grouped inventory routes:
// GroupedInventoryByEnvironment carries canonical_key and subject_digest through
// grouped_findings, joins exact digest-mode reducer_kubernetes_correlation facts
// to the current kubernetes_live_objects_current Namespace row on
// (cluster_id, namespace) with the #5434 label precedence (#12920 PR1), and
// deduplicates (canonical_key, bucket) before aggregation.
func TestGroupedInventoryEnvironmentIncludesKubernetesNamespaceLeg(t *testing.T) {
	builders := map[string]func(GroupedInventoryDimension) (string, error){
		"winners":    groupedInventoryQuery,
		"supplement": groupedInventorySupplementQuery,
		"supports":   groupedInventorySupportsQuery,
		"image":      groupedInventoryImageQuery,
	}
	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			query, err := build(GroupedInventoryByEnvironment)
			if err != nil {
				t.Fatalf("build(%s) error = %v", name, err)
			}
			for _, want := range []string{
				"canonical_key",
				"subject_digest",
				"'reducer_kubernetes_correlation'",
				"FROM kubernetes_live_objects_current AS ns_obj",
				"ns_obj.kind = 'Namespace'",
				"app.kubernetes.io/environment",
				"join_mode",
				"identity_edge_key",
				"corr_scope.scope_kind = 'cluster'",
			} {
				if !strings.Contains(query, want) {
					t.Fatalf("%s environment grouped query missing %q", name, want)
				}
			}
			assertGroupedPlaceholdersBound(t, query, groupedInventoryArgCount)
		})
	}
}
