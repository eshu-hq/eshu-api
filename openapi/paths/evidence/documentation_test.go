// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package evidence

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDocumentationOpenAPIFragmentIsValidAndScoped(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(Documentation), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal evidence Documentation fragment: %v", err)
	}
	factsOp, ok := parsed["/api/v0/documentation/facts"]["get"]
	if !ok {
		t.Fatal("missing GET /api/v0/documentation/facts operation")
	}
	if factsOp["operationId"] != "listDocumentationFacts" {
		t.Errorf("GET /api/v0/documentation/facts operationId = %v, want listDocumentationFacts", factsOp["operationId"])
	}
	if scoped, ok := factsOp["x-scoped-token-support"].(bool); !ok || !scoped {
		t.Errorf("GET /api/v0/documentation/facts x-scoped-token-support = %v, want true", factsOp["x-scoped-token-support"])
	}
}
