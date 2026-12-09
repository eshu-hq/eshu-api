// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestHostBlastRadiusOpenAPIFragmentDeclaresActiveSecurityFindings(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(HostBlastRadius), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal HostBlastRadius fragment: %v", err)
	}
	op, ok := parsed["/api/v0/impact/host-blast-radius"]["post"]
	if !ok {
		t.Fatal("missing POST /api/v0/impact/host-blast-radius operation")
	}
	if op["operationId"] != "investigateHostBlastRadius" {
		t.Fatalf("operationId = %v, want investigateHostBlastRadius", op["operationId"])
	}
	if scoped, ok := op["x-scoped-token-support"].(bool); !ok || !scoped {
		t.Fatalf("x-scoped-token-support = %v, want true", op["x-scoped-token-support"])
	}
	responses := op["responses"].(map[string]any)
	okResp := responses["200"].(map[string]any)
	content := okResp["content"].(map[string]any)
	appJSON := content["application/json"].(map[string]any)
	schema := appJSON["schema"].(map[string]any)
	reqAny := schema["required"].([]any)
	req := make([]string, 0, len(reqAny))
	for _, r := range reqAny {
		req = append(req, r.(string))
	}
	if !slices.Contains(req, "active_security_findings") {
		t.Fatalf("200 response required = %v, want active_security_findings", req)
	}
	props := schema["properties"].(map[string]any)
	if _, ok := props["active_security_findings"]; !ok {
		t.Fatal("200 response properties missing active_security_findings")
	}
}
