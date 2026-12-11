// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cloud

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSSMHostInventoryOpenAPIFragmentCoversWave3SummaryAndFilters(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(SSMHostInventory), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal cloud SSMHostInventory fragment: %v", err)
	}
	wantOps := map[string]string{
		"/api/v0/cloud/ssm-host-inventory":         "listSSMHostInventory",
		"/api/v0/cloud/ssm-host-inventory/summary": "countSSMHostInventory",
	}
	if len(parsed) != len(wantOps) {
		t.Fatalf("SSMHostInventory has %d paths, want %d", len(parsed), len(wantOps))
	}
	for path, wantID := range wantOps {
		op, ok := parsed[path]["get"]
		if !ok {
			t.Fatalf("missing GET %s operation", path)
		}
		if op["operationId"] != wantID {
			t.Errorf("GET %s operationId = %v, want %q", path, op["operationId"], wantID)
		}
		if scoped, ok := op["x-scoped-token-support"].(bool); !ok || !scoped {
			t.Errorf("GET %s x-scoped-token-support = %v, want true", path, op["x-scoped-token-support"])
		}
	}

	params, ok := parsed["/api/v0/cloud/ssm-host-inventory"]["get"]["parameters"].([]any)
	if !ok {
		t.Fatalf("listSSMHostInventory parameters missing or not a list")
	}
	seen := make(map[string]bool, len(params))
	for _, rawParam := range params {
		if m, ok := rawParam.(map[string]any); ok {
			if name, ok := m["name"].(string); ok {
				seen[name] = true
			}
		}
	}
	for _, wantParam := range []string{"platform_name", "platform_version", "eol_only"} {
		if !seen[wantParam] {
			t.Errorf("listSSMHostInventory missing Wave 3 query parameter %q", wantParam)
		}
	}
}
