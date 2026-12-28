// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import "testing"

func TestDeploymentConfigPortableRowStripsFilenameEnvironment(t *testing.T) {
	t.Parallel()

	poisoned := deploymentConfigPortableRow(map[string]any{
		"artifact_family": "argocd",
		"evidence_kind":   "ARGOCD_APPLICATION_SOURCE",
		"relative_path":   "argocd/apps/dev-service.yaml",
		"environment":     "dev-service.yaml",
	})
	if env, ok := poisoned["environment"]; ok {
		t.Fatalf("deploymentConfigPortableRow emitted poisoned environment = %#v, want omitted", env)
	}

	valid := deploymentConfigPortableRow(map[string]any{
		"artifact_family": "argocd",
		"evidence_kind":   "ARGOCD_APPLICATION_SOURCE",
		"relative_path":   "overlays/prod/dev-service.yaml",
		"environment":     "prod",
	})
	if got := valid["environment"]; got != "prod" {
		t.Fatalf("deploymentConfigPortableRow environment = %#v, want %q", got, "prod")
	}

	if !deploymentConfigEnvironmentMatches(map[string]any{"environment": "dev-service.yaml"}, "prod") {
		t.Fatalf("poisoned filename environment should be treated as unset when matching requested environment")
	}
}

// TestRenderedDeploymentConfigTargetsStripsFilenameEnvironment is the F2
// regression: a poisoned k8s_resources or controller_entities row must never
// leak a filename-shaped environment into rendered_targets, even when the
// caller filters on a real environment.
func TestRenderedDeploymentConfigTargetsStripsFilenameEnvironment(t *testing.T) {
	t.Parallel()

	targets := renderedDeploymentConfigTargets(
		[]map[string]any{{"id": "k8s:1", "name": "svc", "kind": "Deployment", "environment": "dev-service.yaml"}},
		[]map[string]any{{"entity_id": "ctl:1", "entity_name": "svc-ctl", "environment": "dev-service.yaml"}},
		"prod",
	)
	if len(targets) != 2 {
		t.Fatalf("rendered targets = %#v, want 2 rows (poisoned env matches as unset)", targets)
	}
	for _, target := range targets {
		if env, ok := target["environment"]; ok {
			t.Fatalf("rendered target leaked environment = %#v, want omitted: %#v", env, target)
		}
	}

	valid := renderedDeploymentConfigTargets(
		[]map[string]any{{"id": "k8s:2", "name": "svc", "environment": "prod"}},
		nil, "prod",
	)
	if len(valid) != 1 || valid[0]["environment"] != "prod" {
		t.Fatalf("valid rendered targets = %#v, want one row with environment prod", valid)
	}
}
