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
