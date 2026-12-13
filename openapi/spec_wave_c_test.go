// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package openapi

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestSpec_WaveCRepositoryComponents pins the Wave C component additions in
// openapi.Spec(): Repository role summary fields (#12678) and the structured
// RepositoryRefConflict response + RepositoryRefConflictError schema (#12492).
func TestSpec_WaveCRepositoryComponents(t *testing.T) {
	t.Parallel()

	var doc map[string]any
	if err := json.Unmarshal([]byte(Spec()), &doc); err != nil {
		t.Fatalf("unmarshal Spec(): %v", err)
	}
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	responses, _ := components["responses"].(map[string]any)

	repo, _ := schemas["Repository"].(map[string]any)
	repoProps, ok := repo["properties"].(map[string]any)
	if !ok {
		t.Fatal("components.schemas.Repository missing properties")
	}
	role, _ := repoProps["role"].(map[string]any)
	if got, want := role["enum"], []any{"service", "iac", "library", "repository"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Repository.role enum = %#v, want %#v", got, want)
	}
	workloads, _ := repoProps["workload_count"].(map[string]any)
	if workloads["type"] != "integer" || workloads["minimum"] != float64(0) {
		t.Errorf("Repository.workload_count = %#v, want integer minimum 0", workloads)
	}
	for _, field := range []string{"platforms", "infra_families"} {
		prop, _ := repoProps[field].(map[string]any)
		items, _ := prop["items"].(map[string]any)
		if prop["type"] != "array" || items["type"] != "string" {
			t.Errorf("Repository.%s = %#v, want array of strings", field, prop)
		}
	}

	if _, ok := responses["RepositoryRefConflict"].(map[string]any); !ok {
		t.Fatal("components.responses missing RepositoryRefConflict")
	}
	conflictErr, ok := schemas["RepositoryRefConflictError"].(map[string]any)
	if !ok {
		t.Fatal("components.schemas missing RepositoryRefConflictError")
	}
	if got, want := conflictErr["required"], []any{"code", "requested_ref", "indexed_ref"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RepositoryRefConflictError.required = %#v, want %#v", got, want)
	}
}
