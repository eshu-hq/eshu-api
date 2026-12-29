// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package infrastructure

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestKubernetesLiveOpenAPIFragmentDocumentsOwnershipRedaction(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(KubernetesLive), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal KubernetesLive fragment: %v", err)
	}
	for _, path := range []string{
		"/api/v0/kubernetes/resources",
		"/api/v0/kubernetes/resources/summary",
	} {
		op, ok := parsed[path]["get"]
		if !ok {
			t.Fatalf("missing GET %s operation", path)
		}
		params, _ := op["parameters"].([]any)
		var repoDesc string
		for _, item := range params {
			p, _ := item.(map[string]any)
			if p["name"] == "repo_id" {
				repoDesc, _ = p["description"].(string)
			}
		}
		if !strings.Contains(repoDesc, "repo_binding.not_granted") || !strings.Contains(repoDesc, "kubernetes_live_object_ownership_current") {
			t.Errorf("GET %s repo_id description = %q, want not_granted and ownership table docs", path, repoDesc)
		}
	}
	if !strings.Contains(KubernetesLive, "redacted to empty when the repository is outside a scoped caller's grant") {
		t.Fatal("KubernetesLive missing owning_repo_id redaction contract")
	}
}
