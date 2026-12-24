// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetRepositoryContextReturnsEnrichedResponse(t *testing.T) {
	t.Parallel()

	handler := &RepositoryHandler{
		Neo4j: fakeRepoGraphReader{
			runSingleByMatch: map[string]map[string]any{
				// Base repo query — must return repo + counts
				"INSTANCE_OF": {
					"id":               "repo-1",
					"name":             "order-service",
					"path":             "/repos/order-service",
					"local_path":       "/repos/order-service",
					"remote_url":       "https://github.com/org/order-service",
					"repo_slug":        "org/order-service",
					"has_remote":       true,
					"file_count":       int64(120),
					"workload_count":   int64(2),
					"platform_count":   int64(1),
					"dependency_count": int64(5),
				},
			},
			runByMatch: map[string][]map[string]any{
				// Entry points query
				"fn.name IN": {
					{
						"name":          "main",
						"relative_path": "cmd/server/main.go",
						"language":      "go",
					},
					{
						"name":          "handler",
						"relative_path": "internal/api/handler.go",
						"language":      "go",
					},
				},
				// Infrastructure entities query
				"WHERE infra:K8sResource": {
					{
						"type":      "K8sResource",
						"name":      "order-deployment",
						"kind":      "Deployment",
						"file_path": "k8s/deployment.yaml",
					},
				},
				// Language distribution query
				"f.language IS NOT NULL": {
					{
						"language":   "go",
						"file_count": int64(80),
					},
					{
						"language":   "yaml",
						"file_count": int64(30),
					},
					{
						"language":   "dockerfile",
						"file_count": int64(10),
					},
				},
				// Cross-repo relationships (outgoing)
				"MATCH (r:Repository {id: $repo_id})-[rel:DEPENDS_ON|USES_MODULE|DEPLOYS_FROM|DISCOVERS_CONFIG_IN|PROVISIONS_DEPENDENCY_FOR|READS_CONFIG_FROM|RUNS_ON|CORRELATES_DEPLOYABLE_UNIT]->(target:Repository)": {
					{
						"type":          "DEPENDS_ON",
						"target_name":   "auth-service",
						"target_id":     "repo-2",
						"evidence_type": "terraform_module_source",
					},
					{
						"type":          "USES_MODULE",
						"target_name":   "terraform-modules-shared",
						"target_id":     "repo-6",
						"evidence_type": "terraform_module_source",
					},
					{
						"type":          "DEPLOYS_FROM",
						"target_name":   "infra-configs",
						"target_id":     "repo-3",
						"evidence_type": "argocd_source",
					},
					{
						"type":          "PROVISIONS_DEPENDENCY_FOR",
						"target_name":   "platform-infra",
						"target_id":     "repo-5",
						"evidence_type": "terraform_source",
					},
					{
						"type":          "RUNS_ON",
						"target_name":   "eks-platform",
						"target_id":     "repo-7",
						"evidence_type": "terraform_runtime_family",
					},
				},
				// Consumer repositories (incoming)
				"MATCH (r:Repository {id: $repo_id})<-[rel:DEPENDS_ON|USES_MODULE|DEPLOYS_FROM|DISCOVERS_CONFIG_IN|PROVISIONS_DEPENDENCY_FOR|READS_CONFIG_FROM|RUNS_ON|CORRELATES_DEPLOYABLE_UNIT]-(consumer:Repository)": {
					{
						"consumer_name": "checkout-service",
						"consumer_id":   "repo-4",
					},
				},
			},
		},
	}

	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-1/context", nil)
	req.SetPathValue("repo_id", "repo-1")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	// Verify base repository ref
	repo, ok := resp["repository"].(map[string]any)
	if !ok {
		t.Fatalf("resp[repository] type = %T, want map", resp["repository"])
	}
	if got, want := repo["id"], "repo-1"; got != want {
		t.Fatalf("repository.id = %v, want %v", got, want)
	}

	// Verify counts preserved
	if got, want := resp["file_count"], float64(120); got != want {
		t.Fatalf("file_count = %v, want %v", got, want)
	}
	if got, want := resp["workload_count"], float64(2); got != want {
		t.Fatalf("workload_count = %v, want %v", got, want)
	}
	if got, want := resp["dependency_count"], float64(5); got != want {
		t.Fatalf("dependency_count = %v, want %v", got, want)
	}

	// Verify entry points
	entryPoints, ok := resp["entry_points"].([]any)
	if !ok {
		t.Fatalf("entry_points type = %T, want []any", resp["entry_points"])
	}
	if len(entryPoints) != 2 {
		t.Fatalf("len(entry_points) = %d, want 2", len(entryPoints))
	}
	ep0, ok := entryPoints[0].(map[string]any)
	if !ok {
		t.Fatalf("entry_points[0] type = %T", entryPoints[0])
	}
	if got, want := ep0["name"], "main"; got != want {
		t.Fatalf("entry_points[0].name = %v, want %v", got, want)
	}

	// Verify infrastructure entities
	infraEntities, ok := resp["infrastructure"].([]any)
	if !ok {
		t.Fatalf("infrastructure type = %T, want []any", resp["infrastructure"])
	}
	if len(infraEntities) != 1 {
		t.Fatalf("len(infrastructure) = %d, want 1", len(infraEntities))
	}
	infra0, ok := infraEntities[0].(map[string]any)
	if !ok {
		t.Fatalf("infrastructure[0] type = %T", infraEntities[0])
	}
	if got, want := infra0["type"], "K8sResource"; got != want {
		t.Fatalf("infrastructure[0].type = %v, want %v", got, want)
	}

	// Verify language distribution
	languages, ok := resp["languages"].([]any)
	if !ok {
		t.Fatalf("languages type = %T, want []any", resp["languages"])
	}
	if len(languages) != 3 {
		t.Fatalf("len(languages) = %d, want 3", len(languages))
	}

	// Verify cross-repo relationships
	relationships, ok := resp["relationships"].([]any)
	if !ok {
		t.Fatalf("relationships type = %T, want []any", resp["relationships"])
	}
	if len(relationships) != 5 {
		t.Fatalf("len(relationships) = %d, want 5", len(relationships))
	}
	rel0, ok := relationships[0].(map[string]any)
	if !ok {
		t.Fatalf("relationships[0] type = %T", relationships[0])
	}
	if got, want := rel0["type"], "DEPENDS_ON"; got != want {
		t.Fatalf("relationships[0].type = %v, want %v", got, want)
	}
	if got, want := rel0["target_name"], "auth-service"; got != want {
		t.Fatalf("relationships[0].target_name = %v, want %v", got, want)
	}

	relTypes := make(map[string]struct{}, len(relationships))
	for _, rel := range relationships {
		row, ok := rel.(map[string]any)
		if !ok {
			t.Fatalf("relationship type = %T, want map[string]any", rel)
		}
		relTypes[row["type"].(string)] = struct{}{}
	}
	for _, want := range []string{"DEPENDS_ON", "USES_MODULE", "DEPLOYS_FROM", "PROVISIONS_DEPENDENCY_FOR", "RUNS_ON"} {
		if _, ok := relTypes[want]; !ok {
			t.Fatalf("missing relationship type %q", want)
		}
	}

	// Verify consumer repositories
	consumers, ok := resp["consumers"].([]any)
	if !ok {
		t.Fatalf("consumers type = %T, want []any", resp["consumers"])
	}
	if len(consumers) != 1 {
		t.Fatalf("len(consumers) = %d, want 1", len(consumers))
	}
	con0, ok := consumers[0].(map[string]any)
	if !ok {
		t.Fatalf("consumers[0] type = %T", consumers[0])
	}
	if got, want := con0["name"], "checkout-service"; got != want {
		t.Fatalf("consumers[0].name = %v, want %v", got, want)
	}
}

func TestGetRepositoryContextReturnsNotFoundForMissingRepo(t *testing.T) {
	t.Parallel()

	handler := &RepositoryHandler{
		Neo4j: fakeRepoGraphReader{
			runSingleByMatch: map[string]map[string]any{},
			runByMatch:       map[string][]map[string]any{},
		},
	}

	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/unknown/context", nil)
	req.SetPathValue("repo_id", "unknown")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusNotFound; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
}

func TestGetRepositoryContextPartitionsControllerWorkflowAndIaCRelationships(t *testing.T) {
	t.Parallel()

	handler := &RepositoryHandler{
		Neo4j: fakeRepoGraphReader{
			runSingleByMatch: map[string]map[string]any{
				"INSTANCE_OF": {
					"id":               "repo-2",
					"name":             "platform-service",
					"path":             "/repos/platform-service",
					"local_path":       "/repos/platform-service",
					"remote_url":       "https://github.com/acme/platform-service",
					"repo_slug":        "acme/platform-service",
					"has_remote":       true,
					"file_count":       int64(18),
					"workload_count":   int64(1),
					"platform_count":   int64(1),
					"dependency_count": int64(5),
				},
			},
			runByMatch: map[string][]map[string]any{
				"MATCH (r:Repository {id: $repo_id})-[rel:DEPENDS_ON|USES_MODULE|DEPLOYS_FROM|DISCOVERS_CONFIG_IN|PROVISIONS_DEPENDENCY_FOR|READS_CONFIG_FROM|RUNS_ON|CORRELATES_DEPLOYABLE_UNIT]->(target:Repository)": {
					{
						"type":          "DEPLOYS_FROM",
						"target_name":   "infra-configs",
						"target_id":     "repo-3",
						"evidence_type": "argocd_application_source",
					},
					{
						"type":          "DEPLOYS_FROM",
						"target_name":   "ci-workflows",
						"target_id":     "repo-4",
						"evidence_type": "github_actions_reusable_workflow_ref",
					},
					{
						"type":          "DISCOVERS_CONFIG_IN",
						"target_name":   "controller-pipelines",
						"target_id":     "repo-5",
						"evidence_type": "jenkins_shared_library",
					},
					{
						"type":          "DEPENDS_ON",
						"target_name":   "ansible-ops",
						"target_id":     "repo-6",
						"evidence_type": "ansible_role_reference",
					},
					{
						"type":          "DEPENDS_ON",
						"target_name":   "terraform-modules",
						"target_id":     "repo-7",
						"evidence_type": "terraform_module_source",
					},
				},
			},
		},
	}

	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-2/context", nil)
	req.SetPathValue("repo_id", "repo-2")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	overview, ok := resp["relationship_overview"].(map[string]any)
	if !ok {
		t.Fatalf("relationship_overview type = %T, want map[string]any", resp["relationship_overview"])
	}
	if got, want := overview["relationship_count"], float64(5); got != want {
		t.Fatalf("relationship_overview.relationship_count = %#v, want %#v", got, want)
	}

	controllerDriven, ok := overview["controller_driven"].([]any)
	if !ok {
		t.Fatalf("controller_driven type = %T, want []any", overview["controller_driven"])
	}
	if len(controllerDriven) != 3 {
		t.Fatalf("len(controller_driven) = %d, want 3", len(controllerDriven))
	}
	controllerEvidence := map[string]struct{}{}
	for _, item := range controllerDriven {
		row, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("controller_driven item type = %T, want map[string]any", item)
		}
		controllerEvidence[StringVal(row, "evidence_type")] = struct{}{}
	}
	for _, want := range []string{"argocd_application_source", "jenkins_shared_library", "ansible_role_reference"} {
		if _, ok := controllerEvidence[want]; !ok {
			t.Fatalf("controller_driven missing evidence_type %q", want)
		}
	}

	workflowDriven, ok := overview["workflow_driven"].([]any)
	if !ok {
		t.Fatalf("workflow_driven type = %T, want []any", overview["workflow_driven"])
	}
	if len(workflowDriven) != 1 {
		t.Fatalf("len(workflow_driven) = %d, want 1", len(workflowDriven))
	}
	workflowRow, ok := workflowDriven[0].(map[string]any)
	if !ok {
		t.Fatalf("workflow_driven[0] type = %T, want map[string]any", workflowDriven[0])
	}
	if got, want := workflowRow["evidence_type"], "github_actions_reusable_workflow_ref"; got != want {
		t.Fatalf("workflow_driven[0].evidence_type = %#v, want %#v", got, want)
	}

	iacDriven, ok := overview["iac_driven"].([]any)
	if !ok {
		t.Fatalf("iac_driven type = %T, want []any", overview["iac_driven"])
	}
	if len(iacDriven) != 1 {
		t.Fatalf("len(iac_driven) = %d, want 1", len(iacDriven))
	}
	iacRow, ok := iacDriven[0].(map[string]any)
	if !ok {
		t.Fatalf("iac_driven[0] type = %T, want map[string]any", iacDriven[0])
	}
	if got, want := iacRow["evidence_type"], "terraform_module_source"; got != want {
		t.Fatalf("iac_driven[0].evidence_type = %#v, want %#v", got, want)
	}

	story, ok := overview["story"].(string)
	if !ok {
		t.Fatalf("story type = %T, want string", overview["story"])
	}
	lowerStory := strings.ToLower(story)
	for _, want := range []string{"controller-driven", "workflow-driven", "iac-driven", "argocd_application_source", "github_actions_reusable_workflow_ref"} {
		if !strings.Contains(lowerStory, strings.ToLower(want)) {
			t.Fatalf("story = %q, want evidence lane %q", story, want)
		}
	}
}
