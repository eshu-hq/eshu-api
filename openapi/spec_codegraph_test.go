// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package openapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSpec_ServesCodeGraphHostedEndpoints(t *testing.T) {
	assertServedPaths(t, map[string]map[string]string{
		"/api/v0/code/detect-changes": {"post": "detectCodeChanges"},
		"/api/v0/code/repo-map":       {"post": "getCodeRepoMap"},
	})
}

func TestSpec_CodeGraphOpenAPI303AndHostedContract(t *testing.T) {
	t.Parallel()

	var doc map[string]any
	if err := json.Unmarshal([]byte(Spec()), &doc); err != nil {
		t.Fatalf("unmarshal Spec(): %v", err)
	}
	paths := doc["paths"].(map[string]any)
	dcPost := paths["/api/v0/code/detect-changes"].(map[string]any)["post"].(map[string]any)

	desc, _ := dcPost["description"].(string)
	if !strings.Contains(desc, "changed_files") || !strings.Contains(desc, "400") {
		t.Fatalf("detect-changes description should document changed_files and 400 rejection of local git diff flags, got %q", desc)
	}

	resp200 := dcPost["responses"].(map[string]any)["200"].(map[string]any)
	props := resp200["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)["properties"].(map[string]any)
	nextOffset := props["next_offset"].(map[string]any)
	if typ, ok := nextOffset["type"].(string); !ok || typ != "integer" {
		t.Fatalf("next_offset.type = %#v, want OpenAPI 3.0.3 string \"integer\"", nextOffset["type"])
	}
	if nullable, ok := nextOffset["nullable"].(bool); !ok || !nullable {
		t.Fatalf("next_offset.nullable = %#v, want true", nextOffset["nullable"])
	}
}
