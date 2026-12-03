// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"testing"
)

// TestCodeStoresComputeFlagParses pins the canonical flag
// literals: "1"/"true" (trimmed, case-insensitive) is on, every
// other value is off, and a nil getenv is off.
func TestCodeStoresComputeFlagParses(t *testing.T) {
	t.Parallel()

	for _, on := range []string{"1", "true", " TRUE ", "True"} {
		if !codeStoresComputeEnabled(func(string) string { return on }, CodeBundlesComputeEnvVar) {
			t.Errorf("flag %q: got off, want on", on)
		}
	}
	for _, off := range []string{"", "0", "false", "yes", "2"} {
		if codeStoresComputeEnabled(func(string) string { return off }, CodeBundlesComputeEnvVar) {
			t.Errorf("flag %q: got on, want off", off)
		}
	}
	if codeStoresComputeEnabled(nil, CodeBundlesComputeEnvVar) {
		t.Error("nil getenv: got on, want off")
	}
	// Sibling flags do not enable this lane.
	env := func(k string) string {
		if k == CodeSearchComputeEnvVar {
			return "1"
		}
		return ""
	}
	if codeStoresComputeEnabled(env, CodeBundlesComputeEnvVar) {
		t.Error("sibling flag on: bundles lane must stay off")
	}
}

// TestCodeStoresComputeFlagsAreCanonical pins the canonical list:
// 24 distinct ESHU_API_CODE_*_COMPUTE flags, one per non-flow code
// route, in route order.
func TestCodeStoresComputeFlagsAreCanonical(t *testing.T) {
	t.Parallel()

	if len(codeStoresComputeEnvVars) != 24 {
		t.Fatalf("flags = %d, want the 24 non-flow code route flags", len(codeStoresComputeEnvVars))
	}
	seen := map[string]bool{}
	for _, envVar := range codeStoresComputeEnvVars {
		if seen[envVar] {
			t.Errorf("duplicate flag %q", envVar)
		}
		seen[envVar] = true
	}
	want := []string{
		"ESHU_API_CODE_SCAN_BUNDLES_COMPUTE",
		"ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPUTE",
		"ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPARE_COMPUTE",
		"ESHU_API_CODE_GRAPH_CALL_GRAPH_METRICS_COMPUTE",
		"ESHU_API_CODE_SCAN_COMPLEXITY_COMPUTE",
		"ESHU_API_CODE_CYPHER_COMPUTE",
		"ESHU_API_CODE_DEAD_CODE_COMPUTE",
		"ESHU_API_CODE_DEAD_CODE_CROSS_REPO_COMPUTE",
		"ESHU_API_CODE_DEAD_CODE_INVESTIGATE_COMPUTE",
		"ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE",
		"ESHU_API_CODE_DIVERGENCE_INVESTIGATE_COMPUTE",
		"ESHU_API_CODE_DIVERGENCE_REPORT_COMPUTE",
		"ESHU_API_CODE_SCAN_IMPORTS_INVESTIGATE_COMPUTE",
		"ESHU_API_CODE_LANGUAGE_QUERY_COMPUTE",
		"ESHU_API_CODE_SCAN_QUALITY_INSPECT_COMPUTE",
		"ESHU_API_CODE_RELATIONSHIPS_COMPUTE",
		"ESHU_API_CODE_RELATIONSHIPS_STORY_COMPUTE",
		"ESHU_API_CODE_GRAPH_ROUTES_CALLERS_COMPUTE",
		"ESHU_API_CODE_SEARCH_COMPUTE",
		"ESHU_API_CODE_SECRETS_COMPUTE",
		"ESHU_API_CODE_STRUCTURE_INVENTORY_COMPUTE",
		"ESHU_API_CODE_SYMBOL_SEARCH_COMPUTE",
		"ESHU_API_CODE_TOPICS_INVESTIGATE_COMPUTE",
		"ESHU_API_CODE_VISUALIZE_COMPUTE",
	}
	for i, w := range want {
		if codeStoresComputeEnvVars[i] != w {
			t.Errorf("flag %d = %q, want %q (route order)", i, codeStoresComputeEnvVars[i], w)
		}
	}
}

// TestAnyCodeStoresComputeEnabled pins the any-lane gate: any one
// flag opens the shared stores, OFF everywhere opens nothing.
func TestAnyCodeStoresComputeEnabled(t *testing.T) {
	t.Parallel()

	if AnyCodeStoresComputeEnabled(func(string) string { return "" }) {
		t.Error("all off: got on, want off")
	}
	if AnyCodeStoresComputeEnabled(nil) {
		t.Error("nil getenv: got on, want off")
	}
	for _, envVar := range codeStoresComputeEnvVars {
		getenv := func(k string) string {
			if k == envVar {
				return "1"
			}
			return ""
		}
		if !AnyCodeStoresComputeEnabled(getenv) {
			t.Errorf("only %s on: got off, want on", envVar)
		}
	}
}
