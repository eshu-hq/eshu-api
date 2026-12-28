// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import "testing"

func TestDeploymentEnvironmentFromPathRejectsManifestFilenames(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		path string
		want string
	}{
		{name: "argocd_dev_service_filename", path: "argocd/apps/dev-service.yaml", want: ""},
		{name: "k8s_test_api_filename", path: "k8s/test-api.yaml", want: ""},
		{name: "bare_filename_with_env_token", path: "prod-values.yaml", want: ""},
		{name: "overlays_prod_with_dev_filename", path: "overlays/prod/dev-service.yaml", want: "prod"},
		{name: "environments_staging_values", path: "environments/staging/values.yaml", want: "stage"},
		{name: "non_marker_compound_env_directory", path: "deploy/us-east-prod/dev-service.yaml", want: "us-east-prod"},
		{name: "non_marker_staging_directory", path: "deploy/staging/test-api.yaml", want: "stage"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := deploymentEnvironmentFromPath(tc.path); got != tc.want {
				t.Fatalf("deploymentEnvironmentFromPath(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

func TestDeploymentEvidenceArtifactFromPreviewSanitizesEnvironment(t *testing.T) {
	t.Parallel()

	poisoned := deploymentEvidenceArtifactFromPreview(
		map[string]any{
			"kind": "ARGOCD_APPLICATION_SOURCE",
			"details": map[string]any{
				"path":        "argocd/apps/dev-service.yaml",
				"environment": "dev-service.yaml",
			},
		},
		"outgoing", "res-1", "gen-1", "repo:a", "a", "repo:b", "b", "DEPLOYS_FROM", 0.9,
	)
	if env, ok := poisoned["environment"]; ok {
		t.Fatalf("poisoned preview emitted environment = %#v, want omitted", env)
	}

	fallbackToDir := deploymentEvidenceArtifactFromPreview(
		map[string]any{
			"kind": "ARGOCD_APPLICATION_SOURCE",
			"details": map[string]any{
				"path":        "overlays/prod/dev-service.yaml",
				"environment": "dev-service.yaml",
			},
		},
		"outgoing", "res-2", "gen-1", "repo:a", "a", "repo:b", "b", "DEPLOYS_FROM", 0.9,
	)
	if got := StringVal(fallbackToDir, "environment"); got != "prod" {
		t.Fatalf("fallback preview environment = %q, want %q", got, "prod")
	}

	valid := deploymentEvidenceArtifactFromPreview(
		map[string]any{
			"kind": "ARGOCD_APPLICATION_SOURCE",
			"details": map[string]any{
				"path":        "argocd/apps/dev-service.yaml",
				"environment": "staging",
			},
		},
		"outgoing", "res-3", "gen-1", "repo:a", "a", "repo:b", "b", "DEPLOYS_FROM", 0.9,
	)
	if got := StringVal(valid, "environment"); got != "staging" {
		t.Fatalf("valid preview environment = %q, want %q", got, "staging")
	}
}
