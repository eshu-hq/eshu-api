// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWave2TriageSecurityOpenAPIFragmentIsValidAndScoped(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(Wave2TriageRoutes), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal security Wave2TriageRoutes fragment: %v", err)
	}
	wantOps := map[string]string{
		"/api/v0/security/findings/coverage":   "getCloudSecurityFindingsCoverage",
		"/api/v0/security/cloudtrail/activity": "listSecurityCloudTrailActivity",
	}
	if len(parsed) != len(wantOps) {
		t.Fatalf("Wave2TriageRoutes has %d paths, want %d", len(parsed), len(wantOps))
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
