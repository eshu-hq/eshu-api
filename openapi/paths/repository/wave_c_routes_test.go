// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRepositoryListAndContextOpenAPIWaveCContracts(t *testing.T) {
	t.Parallel()

	rawRoutes := "{" + strings.TrimRight(strings.TrimSpace(RepositoryRoutes), ",") + "}"
	var parsedRoutes map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(rawRoutes), &parsedRoutes); err != nil {
		t.Fatalf("unmarshal RepositoryRoutes: %v", err)
	}

	const listPath = "/api/v0/repositories"
	listGet, ok := parsedRoutes[listPath]["get"]
	if !ok {
		t.Fatalf("missing GET %s", listPath)
	}
	params, _ := listGet["parameters"].([]any)
	paramNames := map[string]bool{}
	for _, rawParam := range params {
		if m, ok := rawParam.(map[string]any); ok {
			if name, _ := m["name"].(string); name != "" {
				paramNames[name] = true
			}
		}
	}
	for _, want := range []string{"limit", "offset", "name", "org", "include_stubs", "projection"} {
		if !paramNames[want] {
			t.Errorf("GET %s missing query parameter %q", listPath, want)
		}
	}
	listResponses, _ := listGet["responses"].(map[string]any)
	if _, ok := listResponses["400"]; !ok {
		t.Errorf("GET %s missing 400 response", listPath)
	}

	for _, refPath := range []string{"/api/v0/repositories/{repo_id}/tree", "/api/v0/repositories/{repo_id}/content"} {
		op, ok := parsedRoutes[refPath]["get"]
		if !ok {
			t.Fatalf("missing GET %s", refPath)
		}
		resps, _ := op["responses"].(map[string]any)
		conflict, _ := resps["409"].(map[string]any)
		if got, want := conflict["$ref"], "#/components/responses/RepositoryRefConflict"; got != want {
			t.Errorf("GET %s 409 $ref = %v, want %q", refPath, got, want)
		}
	}

	rawContext := "{" + strings.TrimRight(strings.TrimSpace(Context), ",") + "}"
	var parsedContext map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(rawContext), &parsedContext); err != nil {
		t.Fatalf("unmarshal Context: %v", err)
	}
	ctxGet, ok := parsedContext["/api/v0/repositories/{repo_id}/context"]["get"]
	if !ok {
		t.Fatal("Context missing GET /api/v0/repositories/{repo_id}/context")
	}
	if got, _ := ctxGet["operationId"].(string); got != "getRepositoryContext" {
		t.Errorf("Context operationId = %q, want getRepositoryContext", got)
	}
}

func TestRepositoryLanguageRoutesLastIndexedAtDescriptions(t *testing.T) {
	t.Parallel()

	rawRoutes := "{" + strings.TrimRight(strings.TrimSpace(RepositoryRoutes), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(rawRoutes), &parsed); err != nil {
		t.Fatalf("unmarshal RepositoryRoutes: %v", err)
	}
	getProps := func(path string) map[string]any {
		t.Helper()
		resps, _ := parsed[path]["get"]["responses"].(map[string]any)
		r200, _ := resps["200"].(map[string]any)
		content, _ := r200["content"].(map[string]any)
		appJSON, _ := content["application/json"].(map[string]any)
		schema, _ := appJSON["schema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		return props
	}
	checkDesc := func(label string, field map[string]any) {
		t.Helper()
		desc, _ := field["description"].(string)
		for _, want := range []string{"file_indexed_at", "repository_content_coverage_summaries", "MAX(content_files.indexed_at)"} {
			if !strings.Contains(desc, want) {
				t.Errorf("%s description %q missing %q", label, desc, want)
			}
		}
	}

	byLangProps := getProps("/api/v0/repositories/by-language")
	checkDesc("by-language.last_indexed_at", byLangProps["last_indexed_at"].(map[string]any))
	reposProp, _ := byLangProps["repositories"].(map[string]any)
	reposItems, _ := reposProp["items"].(map[string]any)
	allOf, _ := reposItems["allOf"].([]any)
	extObj, _ := allOf[1].(map[string]any)
	extProps, _ := extObj["properties"].(map[string]any)
	checkDesc("by-language.repositories[].last_indexed_at", extProps["last_indexed_at"].(map[string]any))

	countProps := getProps("/api/v0/repositories/by-language/count")
	checkDesc("by-language/count.last_indexed_at", countProps["last_indexed_at"].(map[string]any))

	invProps := getProps("/api/v0/repositories/language-inventory")
	langsProp, _ := invProps["languages"].(map[string]any)
	langsItems, _ := langsProp["items"].(map[string]any)
	langItemProps, _ := langsItems["properties"].(map[string]any)
	checkDesc("language-inventory.languages[].last_indexed_at", langItemProps["last_indexed_at"].(map[string]any))
}
