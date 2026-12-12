// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkingContextOpenAPIFragmentIsValidAndScoped(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(WorkingContext), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal repository WorkingContext fragment: %v", err)
	}
	const wantPath = "/api/v0/repositories/{repo_id}/working-context"
	if len(parsed) != 1 {
		t.Fatalf("WorkingContext has %d paths, want 1", len(parsed))
	}
	op, ok := parsed[wantPath]["get"]
	if !ok {
		t.Fatalf("missing GET %s operation", wantPath)
	}
	if op["operationId"] != "getRepositoryWorkingContext" {
		t.Errorf("GET %s operationId = %v, want %q", wantPath, op["operationId"], "getRepositoryWorkingContext")
	}
	if scoped, ok := op["x-scoped-token-support"].(bool); !ok || !scoped {
		t.Errorf("GET %s x-scoped-token-support = %v, want true", wantPath, op["x-scoped-token-support"])
	}
}
