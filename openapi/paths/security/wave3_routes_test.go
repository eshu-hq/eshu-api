// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWave3SecurityOpenAPIFragmentIsValidAndScoped(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(Wave3Routes), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal security Wave3Routes fragment: %v", err)
	}
	wantOps := map[string]string{
		"/api/v0/security/compute-posture/summary":        "countComputePosture",
		"/api/v0/security/compute-posture":                "listComputePosture",
		"/api/v0/security/remediation/progress":           "getSecurityRemediationProgress",
		"/api/v0/security/trusted-advisor/checks/summary": "countTrustedAdvisorChecks",
		"/api/v0/security/trusted-advisor/checks":         "listTrustedAdvisorChecks",
		"/api/v0/security/trusted-advisor/resources":      "listTrustedAdvisorResources",
	}
	if len(parsed) != len(wantOps) {
		t.Fatalf("Wave3Routes has %d paths, want %d", len(parsed), len(wantOps))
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
}
