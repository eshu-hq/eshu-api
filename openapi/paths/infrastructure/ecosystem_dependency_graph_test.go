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
	for _, want := range []string{"scope", "match", "include_summaries"} {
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
}
