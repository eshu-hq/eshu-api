// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestBuildRepositoryDeploymentOverviewIncludesWorkflowInputRepositoriesInDeliveryPaths(t *testing.T) {
	t.Parallel()

	got := BuildRepositoryDeploymentOverview(
		[]string{"payments-api"},
		[]string{"github_actions"},
		[]string{"github_actions"},
		map[string]any{
			"deployment_artifacts": map[string]any{
				"workflow_artifacts": []map[string]any{
					{
						"relative_path":                  ".github/workflows/dispatch.yaml",
						"artifact_type":                  "github_actions_workflow",
						"workflow_name":                  "dispatch",
						"reusable_workflow_repositories": []string{"example-org/shared-automation"},
						"workflow_input_repositories":    []string{"example-org/automation-fallback", "example-org/shared-automation"},
						"signals":                        []string{"workflow_file", "reusable_workflow_refs", "workflow_input_repositories"},
					},
				},
			},
		},
	)

	deliveryPaths, ok := got["delivery_paths"].([]map[string]any)
	if !ok {
		t.Fatalf("delivery_paths type = %T, want []map[string]any", got["delivery_paths"])
	}
	if len(deliveryPaths) != 1 {
		t.Fatalf("len(delivery_paths) = %d, want 1", len(deliveryPaths))
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "workflow_input_repositories"), []string{"example-org/automation-fallback", "example-org/shared-automation"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivery_paths[0].workflow_input_repositories = %#v, want %#v", got, want)
	}

	topologyStory, ok := got["topology_story"].([]string)
	if !ok {
		t.Fatalf("topology_story type = %T, want []string", got["topology_story"])
	}
	if len(topologyStory) != 1 {
		t.Fatalf("len(topology_story) = %d, want 1", len(topologyStory))
	}
	if got, want := topologyStory[0], "Workflow delivery paths include .github/workflows/dispatch.yaml as github_actions_workflow dispatch via reusable workflow repos example-org/shared-automation and workflow input repos example-org/automation-fallback, example-org/shared-automation (workflow_file, reusable_workflow_refs, workflow_input_repositories)."; got != want {
		t.Fatalf("topology_story[0] = %q, want %q", got, want)
	}
}

func TestBuildRepositoryDeploymentOverviewIncludesCheckoutRepositoriesInDeliveryPaths(t *testing.T) {
	t.Parallel()

	got := BuildRepositoryDeploymentOverview(
		[]string{"payments-api"},
		[]string{"github_actions"},
		[]string{"github_actions"},
		map[string]any{
			"deployment_artifacts": map[string]any{
				"workflow_artifacts": []map[string]any{
					{
						"relative_path":         ".github/workflows/deploy.yaml",
						"artifact_type":         "github_actions_workflow",
						"workflow_name":         "deploy",
						"checkout_repositories": []string{"example-org/deployment-helm", "example-org/deployment-kustomize"},
						"signals":               []string{"workflow_file", "checkout_repositories"},
					},
				},
			},
		},
	)

	deliveryPaths, ok := got["delivery_paths"].([]map[string]any)
	if !ok {
		t.Fatalf("delivery_paths type = %T, want []map[string]any", got["delivery_paths"])
	}
	if len(deliveryPaths) != 1 {
		t.Fatalf("len(delivery_paths) = %d, want 1", len(deliveryPaths))
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "checkout_repositories"), []string{"example-org/deployment-helm", "example-org/deployment-kustomize"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivery_paths[0].checkout_repositories = %#v, want %#v", got, want)
	}

	topologyStory, ok := got["topology_story"].([]string)
	if !ok {
		t.Fatalf("topology_story type = %T, want []string", got["topology_story"])
	}
	if len(topologyStory) != 1 {
		t.Fatalf("len(topology_story) = %d, want 1", len(topologyStory))
	}
	if got, want := topologyStory[0], "Workflow delivery paths include .github/workflows/deploy.yaml as github_actions_workflow deploy via checkout repos example-org/deployment-helm, example-org/deployment-kustomize (workflow_file, checkout_repositories)."; got != want {
		t.Fatalf("topology_story[0] = %q, want %q", got, want)
	}
}

func TestBuildRepositoryDeploymentOverviewIncludesActionRepositoriesInDeliveryPaths(t *testing.T) {
	t.Parallel()

	got := BuildRepositoryDeploymentOverview(
		[]string{"payments-api"},
		[]string{"github_actions"},
		[]string{"github_actions"},
		map[string]any{
			"deployment_artifacts": map[string]any{
				"workflow_artifacts": []map[string]any{
					{
						"relative_path":       ".github/workflows/update-providers.yml",
						"artifact_type":       "github_actions_workflow",
						"workflow_name":       "update-providers",
						"action_repositories": []string{"hashicorp/setup-terraform", "peter-evans/create-pull-request"},
						"signals":             []string{"workflow_file", "action_repositories"},
					},
				},
			},
		},
	)

	deliveryPaths, ok := got["delivery_paths"].([]map[string]any)
	if !ok {
		t.Fatalf("delivery_paths type = %T, want []map[string]any", got["delivery_paths"])
	}
	if len(deliveryPaths) != 1 {
		t.Fatalf("len(delivery_paths) = %d, want 1", len(deliveryPaths))
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "action_repositories"), []string{"hashicorp/setup-terraform", "peter-evans/create-pull-request"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivery_paths[0].action_repositories = %#v, want %#v", got, want)
	}

	topologyStory, ok := got["topology_story"].([]string)
	if !ok {
		t.Fatalf("topology_story type = %T, want []string", got["topology_story"])
	}
	if len(topologyStory) != 1 {
		t.Fatalf("len(topology_story) = %d, want 1", len(topologyStory))
	}
	if got, want := topologyStory[0], "Workflow delivery paths include .github/workflows/update-providers.yml as github_actions_workflow update-providers via action repos hashicorp/setup-terraform, peter-evans/create-pull-request (workflow_file, action_repositories)."; got != want {
		t.Fatalf("topology_story[0] = %q, want %q", got, want)
	}
}

func TestBuildRepositoryDeploymentOverviewIncludesWorkflowTriggerAndMatrixMetadata(t *testing.T) {
	t.Parallel()

	got := BuildRepositoryDeploymentOverview(
		[]string{"payments-api"},
		[]string{"argocd_application"},
		[]string{"github_actions"},
		map[string]any{
			"deployment_artifacts": map[string]any{
				"workflow_artifacts": []map[string]any{
					{
						"relative_path":            ".github/workflows/deploy-matrix.yaml",
						"artifact_type":            "github_actions_workflow",
						"workflow_name":            "deploy-matrix",
						"trigger_events":           []string{"push", "workflow_dispatch"},
						"workflow_inputs":          []string{"deploy_enabled"},
						"matrix_keys":              []string{"region", "runtime"},
						"matrix_combination_count": 4,
						"signals":                  []string{"workflow_file", "workflow_triggers", "matrix_strategy"},
					},
				},
			},
		},
	)

	deliveryPaths, ok := got["delivery_paths"].([]map[string]any)
	if !ok {
		t.Fatalf("delivery_paths type = %T, want []map[string]any", got["delivery_paths"])
	}
	if len(deliveryPaths) != 1 {
		t.Fatalf("len(delivery_paths) = %d, want 1", len(deliveryPaths))
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "trigger_events"), []string{"push", "workflow_dispatch"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivery_paths[0].trigger_events = %#v, want %#v", got, want)
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "workflow_inputs"), []string{"deploy_enabled"}; len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("delivery_paths[0].workflow_inputs = %#v, want %#v", got, want)
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "matrix_keys"), []string{"region", "runtime"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivery_paths[0].matrix_keys = %#v, want %#v", got, want)
	}
	if got, want := deliveryPaths[0]["matrix_combination_count"], 4; got != want {
		t.Fatalf("delivery_paths[0].matrix_combination_count = %#v, want %#v", got, want)
	}

	topologyStory, ok := got["topology_story"].([]string)
	if !ok {
		t.Fatalf("topology_story type = %T, want []string", got["topology_story"])
	}
	if len(topologyStory) != 1 {
		t.Fatalf("len(topology_story) = %d, want 1", len(topologyStory))
	}
	if got, want := topologyStory[0], "Workflow delivery paths include .github/workflows/deploy-matrix.yaml as github_actions_workflow deploy-matrix triggered by push, workflow_dispatch with workflow inputs deploy_enabled and matrix region, runtime (4 combination(s)) (workflow_file, workflow_triggers, matrix_strategy)."; got != want {
		t.Fatalf("topology_story[0] = %q, want %q", got, want)
	}
}

func TestBuildRepositoryDeploymentOverviewIncludesWorkflowGovernanceMetadataInDeliveryPaths(t *testing.T) {
	t.Parallel()

	got := BuildRepositoryDeploymentOverview(
		[]string{"payments-api"},
		[]string{"github_actions"},
		[]string{"github_actions"},
		map[string]any{
			"deployment_artifacts": map[string]any{
				"workflow_artifacts": []map[string]any{
					{
						"relative_path":      ".github/workflows/deploy-governed.yaml",
						"artifact_type":      "github_actions_workflow",
						"workflow_name":      "deploy-governed",
						"permission_scopes":  []string{"contents:read", "deployments:write", "id-token:write"},
						"concurrency_groups": []string{"deploy-${{ github.ref }}", "deploy-production"},
						"environments":       []string{"production"},
						"job_timeout_minutes": []string{
							"deploy:30",
						},
						"signals": []string{
							"workflow_file",
							"workflow_permissions",
							"workflow_concurrency",
							"workflow_environments",
							"workflow_timeouts",
						},
					},
				},
			},
		},
	)

	deliveryPaths, ok := got["delivery_paths"].([]map[string]any)
	if !ok {
		t.Fatalf("delivery_paths type = %T, want []map[string]any", got["delivery_paths"])
	}
	if len(deliveryPaths) != 1 {
		t.Fatalf("len(delivery_paths) = %d, want 1", len(deliveryPaths))
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "permission_scopes"), []string{"contents:read", "deployments:write", "id-token:write"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("delivery_paths[0].permission_scopes = %#v, want %#v", got, want)
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "concurrency_groups"), []string{"deploy-${{ github.ref }}", "deploy-production"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivery_paths[0].concurrency_groups = %#v, want %#v", got, want)
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "environments"), []string{"production"}; len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("delivery_paths[0].environments = %#v, want %#v", got, want)
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "job_timeout_minutes"), []string{"deploy:30"}; len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("delivery_paths[0].job_timeout_minutes = %#v, want %#v", got, want)
	}

	topologyStory, ok := got["topology_story"].([]string)
	if !ok {
		t.Fatalf("topology_story type = %T, want []string", got["topology_story"])
	}
	if len(topologyStory) != 1 {
		t.Fatalf("len(topology_story) = %d, want 1", len(topologyStory))
	}
	if got, want := topologyStory[0], "Workflow delivery paths include .github/workflows/deploy-governed.yaml as github_actions_workflow deploy-governed with permissions contents:read, deployments:write, id-token:write, concurrency deploy-${{ github.ref }}, deploy-production, environments production, and job timeouts deploy:30 (workflow_file, workflow_permissions, workflow_concurrency, workflow_environments, workflow_timeouts)."; got != want {
		t.Fatalf("topology_story[0] = %q, want %q", got, want)
	}
}

func TestBuildRepositoryDeploymentOverviewIncludesLocalWorkflowCallPaths(t *testing.T) {
	t.Parallel()

	got := BuildRepositoryDeploymentOverview(
		[]string{"payments-api"},
		[]string{"github_actions"},
		[]string{"github_actions"},
		map[string]any{
			"deployment_artifacts": map[string]any{
				"workflow_artifacts": []map[string]any{
					{
						"relative_path":                 ".github/workflows/deploy-local.yaml",
						"artifact_type":                 "github_actions_workflow",
						"workflow_name":                 "deploy-local",
						"local_reusable_workflow_paths": []string{".github/workflows/release.yaml", ".github/workflows/verify.yaml"},
						"signals":                       []string{"workflow_file", "local_reusable_workflow_refs"},
					},
				},
			},
		},
	)

	deliveryPaths, ok := got["delivery_paths"].([]map[string]any)
	if !ok {
		t.Fatalf("delivery_paths type = %T, want []map[string]any", got["delivery_paths"])
	}
	if len(deliveryPaths) != 1 {
		t.Fatalf("len(delivery_paths) = %d, want 1", len(deliveryPaths))
	}
	if got, want := querycontract.StringSliceVal(deliveryPaths[0], "local_reusable_workflow_paths"), []string{".github/workflows/release.yaml", ".github/workflows/verify.yaml"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivery_paths[0].local_reusable_workflow_paths = %#v, want %#v", got, want)
	}

	topologyStory, ok := got["topology_story"].([]string)
	if !ok {
		t.Fatalf("topology_story type = %T, want []string", got["topology_story"])
	}
	if len(topologyStory) != 1 {
		t.Fatalf("len(topology_story) = %d, want 1", len(topologyStory))
	}
	if got, want := topologyStory[0], "Workflow delivery paths include .github/workflows/deploy-local.yaml as github_actions_workflow deploy-local via local reusable workflow paths .github/workflows/release.yaml, .github/workflows/verify.yaml (workflow_file, local_reusable_workflow_refs)."; got != want {
		t.Fatalf("topology_story[0] = %q, want %q", got, want)
	}
}

func TestBuildRepositoryDeploymentOverviewSynthesizesDualDeliveryFamilies(t *testing.T) {
	t.Parallel()

	got := BuildRepositoryDeploymentOverview(
		[]string{"payments-api"},
		nil,
		[]string{"cloudformation", "jenkins"},
		map[string]any{
			"deployment_artifacts": map[string]any{
				"controller_artifacts": []map[string]any{
					{
						"path":            "Jenkinsfile",
						"controller_kind": "jenkins_pipeline",
					},
				},
				"deployment_artifacts": []map[string]any{
					{
						"relative_path": "infra/serverless.yml",
						"artifact_type": "cloudformation_serverless",
						"artifact_name": "payments-stack",
						"signals":       []string{"template_file", "serverless_transform"},
					},
				},
			},
		},
	)

	deliveryFamilyPaths, ok := got["delivery_family_paths"].([]map[string]any)
	if !ok {
		t.Fatalf("delivery_family_paths type = %T, want []map[string]any", got["delivery_family_paths"])
	}
	if len(deliveryFamilyPaths) != 2 {
		t.Fatalf("len(delivery_family_paths) = %d, want 2", len(deliveryFamilyPaths))
	}

	jenkins := requireDeliveryFamilyPath(t, deliveryFamilyPaths, "jenkins")
	if got, want := jenkins["mode"], "controller_delivery"; got != want {
		t.Fatalf("jenkins.mode = %#v, want %#v", got, want)
	}
	if got, want := jenkins["path"], "Jenkinsfile"; got != want {
		t.Fatalf("jenkins.path = %#v, want %#v", got, want)
	}
	if got, want := jenkins["production_evidence"], true; got != want {
		t.Fatalf("jenkins.production_evidence = %#v, want %#v", got, want)
	}

	cloudFormation := requireDeliveryFamilyPath(t, deliveryFamilyPaths, "cloudformation")
	if got, want := cloudFormation["mode"], "serverless_delivery"; got != want {
		t.Fatalf("cloudformation.mode = %#v, want %#v", got, want)
	}
	if got, want := cloudFormation["path"], "infra/serverless.yml"; got != want {
		t.Fatalf("cloudformation.path = %#v, want %#v", got, want)
	}
	if got, want := cloudFormation["artifact_type"], "cloudformation_serverless"; got != want {
		t.Fatalf("cloudformation.artifact_type = %#v, want %#v", got, want)
	}
	if got, want := cloudFormation["production_evidence"], true; got != want {
		t.Fatalf("cloudformation.production_evidence = %#v, want %#v", got, want)
	}

	deliveryFamilyStory, ok := got["delivery_family_story"].([]string)
	if !ok {
		t.Fatalf("delivery_family_story type = %T, want []string", got["delivery_family_story"])
	}
	wantStory := []string{
		"CloudFormation serverless delivery is evidenced by infra/serverless.yml via cloudformation_serverless.",
		"Jenkins delivery is evidenced by Jenkinsfile via jenkins_pipeline.",
	}
	if len(deliveryFamilyStory) != len(wantStory) {
		t.Fatalf("len(delivery_family_story) = %d, want %d", len(deliveryFamilyStory), len(wantStory))
	}
	for index, want := range wantStory {
		if deliveryFamilyStory[index] != want {
			t.Fatalf("delivery_family_story[%d] = %q, want %q", index, deliveryFamilyStory[index], want)
		}
	}
}
