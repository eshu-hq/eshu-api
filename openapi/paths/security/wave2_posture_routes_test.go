// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWave2PostureSecurityOpenAPIFragmentIsValidAndScoped(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(Wave2PostureRoutes), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal security Wave2PostureRoutes fragment: %v", err)
	}
	wantOps := map[string]string{
		"/api/v0/security/network/security-groups": "listSecurityGroupsPosture",
		"/api/v0/security/remediation/resources":   "listSecurityRemediationResources",
		"/api/v0/security/edge/cloudflare":         "listSecurityEdgeCloudflare",
	}
	if len(parsed) != len(wantOps) {
		t.Fatalf("Wave2PostureRoutes has %d paths, want %d", len(parsed), len(wantOps))
	}
	for path, wantID := range wantOps {
		op, ok := parsed[path]["get"]
		if !ok {
			t.Fatalf("missing GET %s operation", path)
		}
		if op["operationId"] != wantID {
			t.Errorf("GET %s operationId = %v, want %q", path, op["operationId"], wantID)
		}
	}
}
