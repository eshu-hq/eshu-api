// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package infrastructure

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEcosystemDependencyGraphOpenAPIFragmentIsValidAndScoped(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(Routes), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal infrastructure Routes fragment: %v", err)
	}
	const wantPath = "/api/v0/ecosystem/dependency-graph"
	op, ok := parsed[wantPath]["get"]
	if !ok {
		t.Fatalf("missing GET %s operation", wantPath)
	}
	if op["operationId"] != "getEcosystemDependencyGraph" {
		t.Errorf("GET %s operationId = %v, want %q", wantPath, op["operationId"], "getEcosystemDependencyGraph")
	}
	if scoped, ok := op["x-scoped-token-support"].(bool); !ok || !scoped {
		t.Errorf("GET %s x-scoped-token-support = %v, want true", wantPath, op["x-scoped-token-support"])
	}
	params, _ := op["parameters"].([]any)
	paramNames := map[string]bool{}
	for _, rawParam := range params {
		if m, ok := rawParam.(map[string]any); ok {
			if name, ok := m["name"].(string); ok {
				paramNames[name] = true
			}
		}
	}
	for _, want := range []string{
		"scope",
		"match",
		"include_summaries",
		"include_edges",
		"org",
		"include_stubs",
		"verbs",
		"exclude_tools",
		"limit",
		"cursor",
	} {
		if !paramNames[want] {
			t.Errorf("GET %s missing query parameter %q", wantPath, want)
		}
	}
	responses, _ := op["responses"].(map[string]any)
	for _, code := range []string{"200", "400", "403", "500", "501", "503", "504"} {
		if _, ok := responses[code]; !ok {
			t.Errorf("GET %s missing response %s", wantPath, code)
		}
	}
	okResp, _ := responses["200"].(map[string]any)
	content, _ := okResp["content"].(map[string]any)
	appJSON, _ := content["application/json"].(map[string]any)
	schema, _ := appJSON["schema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	for _, wantProp := range []string{"total_repos", "total_count", "has_more", "next_cursor", "truncated", "edges_truncated"} {
		if _, ok := props[wantProp]; !ok {
			t.Errorf("GET %s 200 schema missing property %q", wantPath, wantProp)
		}
	}
}

func TestRelationshipEdgesOpenAPIFragmentIncludesWaveCContracts(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(Relationships), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal infrastructure Relationships fragment: %v", err)
	}
	const wantPath = "/api/v0/relationships/edges"
	op, ok := parsed[wantPath]["post"]
	if !ok {
		t.Fatalf("missing POST %s operation", wantPath)
	}

	reqBody, _ := op["requestBody"].(map[string]any)
	reqContent, _ := reqBody["content"].(map[string]any)
	reqJSON, _ := reqContent["application/json"].(map[string]any)
	reqSchema, _ := reqJSON["schema"].(map[string]any)
	reqProps, _ := reqSchema["properties"].(map[string]any)
	if _, ok := reqProps["cursor"]; !ok {
		t.Errorf("POST %s requestBody missing cursor property", wantPath)
	}
	sourceTool, _ := reqProps["source_tool"].(map[string]any)
	enumVals, _ := sourceTool["enum"].([]any)
	hasComposer := false
	for _, v := range enumVals {
		if s, _ := v.(string); s == "composer" {
			hasComposer = true
			break
		}
	}
	if !hasComposer {
		t.Errorf("POST %s source_tool enum missing \"composer\": %v", wantPath, enumVals)
	}

	responses, _ := op["responses"].(map[string]any)
	okResp, _ := responses["200"].(map[string]any)
	respContent, _ := okResp["content"].(map[string]any)
	respJSON, _ := respContent["application/json"].(map[string]any)
	respSchema, _ := respJSON["schema"].(map[string]any)
	respProps, _ := respSchema["properties"].(map[string]any)
	for _, wantProp := range []string{"truncated", "has_more", "next_cursor"} {
		if _, ok := respProps[wantProp]; !ok {
			t.Errorf("POST %s 200 schema missing property %q", wantPath, wantProp)
		}
	}

	// The endpoint context fields (eshu/go 527a1f832f68) document what
	// query.relationshipEdge emits for each edge.
	edges, _ := respProps["edges"].(map[string]any)
	items, _ := edges["items"].(map[string]any)
	itemProps, _ := items["properties"].(map[string]any)
	for _, wantProp := range []string{
		"source_label", "source_repo_id", "source_file_path",
		"target_label", "target_repo_id", "target_file_path",
	} {
		if _, ok := itemProps[wantProp]; !ok {
			t.Errorf("POST %s 200 edges[] schema missing endpoint context property %q", wantPath, wantProp)
		}
	}
}

// TestRelationshipsFragmentOwnsCatalogAndEdges pins the upstream split:
// Relationships carries exactly the catalog and edges path items, and
// Routes no longer repeats either.
func TestRelationshipsFragmentOwnsCatalogAndEdges(t *testing.T) {
	t.Parallel()

	parse := func(name, fragment string) map[string]any {
		var parsed map[string]any
		raw := "{" + strings.TrimRight(strings.TrimSpace(fragment), ",") + "}"
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("unmarshal infrastructure %s fragment: %v", name, err)
		}
		return parsed
	}
	rel := parse("Relationships", Relationships)
	routes := parse("Routes", Routes)
	for _, path := range []string{"/api/v0/relationships/catalog", "/api/v0/relationships/edges"} {
		if _, ok := rel[path]; !ok {
			t.Errorf("Relationships missing %s", path)
		}
		if _, ok := routes[path]; ok {
			t.Errorf("Routes still carries %s: it moved to Relationships", path)
		}
	}
	if len(rel) != 2 {
		t.Errorf("Relationships has %d paths, want 2", len(rel))
	}
}

func TestEcosystemOverviewOpenAPIFragmentDocumentsIndexedRepoCount(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(Routes), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal infrastructure Routes fragment: %v", err)
	}
	op, ok := parsed["/api/v0/ecosystem/overview"]["get"]
	if !ok {
		t.Fatal("missing GET /api/v0/ecosystem/overview operation")
	}
	responses, _ := op["responses"].(map[string]any)
	okResp, _ := responses["200"].(map[string]any)
	content, _ := okResp["content"].(map[string]any)
	appJSON, _ := content["application/json"].(map[string]any)
	schema, _ := appJSON["schema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	repoCount, _ := props["repo_count"].(map[string]any)
	desc, _ := repoCount["description"].(string)
	if !strings.Contains(desc, "projector/canonical") || !strings.Contains(desc, "GET /repositories") {
		t.Errorf("repo_count description = %q, want indexed-repository parity contract with GET /repositories", desc)
	}
}
