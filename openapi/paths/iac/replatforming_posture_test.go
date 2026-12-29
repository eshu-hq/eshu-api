// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReplatformingPostureOpenAPIFragmentIsValidAndScoped(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(ReplatformingPosture), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal iac ReplatformingPosture fragment: %v", err)
	}
	wantOps := map[string]string{
		"/api/v0/replatforming/posture":         "getReplatformingPosture",
		"/api/v0/replatforming/rogue-resources": "listReplatformingRogueResources",
	}
	if len(parsed) != len(wantOps) {
		t.Fatalf("ReplatformingPosture has %d paths, want %d", len(parsed), len(wantOps))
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
		desc, _ := op["description"].(string)
		if !strings.Contains(desc, "target_cloud") || !strings.Contains(desc, "excluded") {
			t.Errorf("GET %s description must document target_cloud exclusion contract", path)
		}
	}
}
