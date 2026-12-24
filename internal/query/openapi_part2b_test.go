// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/testutil"
)

func TestOpenAPISpec_ContentEntitySchemasExposeMetadataPart2(t *testing.T) {
	var spec map[string]any
	if err := json.Unmarshal([]byte(OpenAPISpec()), &spec); err != nil {
		t.Fatalf("json.Unmarshal(OpenAPISpec()) error = %v, want nil", err)
	}

	paths := testutil.MustMapField(t, spec, "paths")
	schemas := testutil.MustMapField(t, testutil.MustMapField(t, spec, "components"), "schemas")
	deadCodePath := testutil.MustMapField(t, paths, "/api/v0/code/dead-code")
	deadCodePost := testutil.MustMapField(t, deadCodePath, "post")
	deadCodeBody := testutil.MustMapField(t, testutil.MustMapField(t, deadCodePost, "requestBody"), "content")
	deadCodeJSON := testutil.MustMapField(t, deadCodeBody, "application/json")
	deadCodeSchema := testutil.MustMapField(t, testutil.MustMapField(t, deadCodeJSON, "schema"), "properties")
	if _, ok := deadCodeSchema["repo_id"]; !ok {
		t.Fatal("code/dead-code request schema missing repo_id")
	}
	if _, ok := deadCodeSchema["limit"]; !ok {
		t.Fatal("code/dead-code request schema missing limit")
	}
	if _, ok := deadCodeSchema["exclude_decorated_with"]; !ok {
		t.Fatal("code/dead-code request schema missing exclude_decorated_with")
	}
	deadCodeResponses := testutil.MustMapField(t, deadCodePost, "responses")
	deadCodeOK := testutil.MustMapField(t, deadCodeResponses, "200")
	deadCodeContent := testutil.MustMapField(t, testutil.MustMapField(t, deadCodeOK, "content"), "application/json")
	deadCodeResponse := testutil.MustMapField(t, testutil.MustMapField(t, deadCodeContent, "schema"), "properties")
	if _, ok := deadCodeResponse["analysis"]; !ok {
		t.Fatal("code/dead-code response schema missing analysis")
	}
	if _, ok := deadCodeResponse["truncated"]; !ok {
		t.Fatal("code/dead-code response schema missing truncated")
	}
	deadCodeAnalysis := testutil.MustMapField(t, testutil.MustMapField(t, deadCodeResponse, "analysis"), "properties")
	if _, ok := deadCodeAnalysis["modeled_public_api"]; !ok {
		t.Fatal("code/dead-code analysis schema missing modeled_public_api")
	}
	if _, ok := deadCodeAnalysis["dead_code_language_exactness_blockers"]; !ok {
		t.Fatal("code/dead-code analysis schema missing dead_code_language_exactness_blockers")
	}
	if _, ok := deadCodeAnalysis["dead_code_observed_exactness_blockers"]; !ok {
		t.Fatal("code/dead-code analysis schema missing dead_code_observed_exactness_blockers")
	}
	if _, ok := deadCodeAnalysis["frameworks_without_root_model"]; !ok {
		t.Fatal("code/dead-code analysis schema missing frameworks_without_root_model")
	}

	deadIaCPath := testutil.MustMapField(t, paths, "/api/v0/iac/dead")
	deadIaCPost := testutil.MustMapField(t, deadIaCPath, "post")
	deadIaCBody := testutil.MustMapField(t, testutil.MustMapField(t, deadIaCPost, "requestBody"), "content")
	deadIaCJSON := testutil.MustMapField(t, deadIaCBody, "application/json")
	deadIaCSchema := testutil.MustMapField(t, testutil.MustMapField(t, deadIaCJSON, "schema"), "properties")
	if _, ok := deadIaCSchema["repo_ids"]; !ok {
		t.Fatal("iac/dead request schema missing repo_ids")
	}
	if _, ok := deadIaCSchema["include_ambiguous"]; !ok {
		t.Fatal("iac/dead request schema missing include_ambiguous")
	}
	if _, ok := deadIaCSchema["offset"]; !ok {
		t.Fatal("iac/dead request schema missing offset")
	}
	deadIaCResponses := testutil.MustMapField(t, deadIaCPost, "responses")
	deadIaCOK := testutil.MustMapField(t, deadIaCResponses, "200")
	deadIaCContent := testutil.MustMapField(t, testutil.MustMapField(t, deadIaCOK, "content"), "application/json")
	deadIaCResponse := testutil.MustMapField(t, testutil.MustMapField(t, deadIaCContent, "schema"), "properties")
	if _, ok := deadIaCResponse["findings"]; !ok {
		t.Fatal("iac/dead response schema missing findings")
	}
	if _, ok := deadIaCResponse["total_findings_count"]; !ok {
		t.Fatal("iac/dead response schema missing total_findings_count")
	}
	if _, ok := deadIaCResponse["truncated"]; !ok {
		t.Fatal("iac/dead response schema missing truncated")
	}
	if _, ok := deadIaCResponse["next_offset"]; !ok {
		t.Fatal("iac/dead response schema missing next_offset")
	}

	unmanagedPath := testutil.MustMapField(t, paths, "/api/v0/iac/unmanaged-resources")
	unmanagedPost := testutil.MustMapField(t, unmanagedPath, "post")
	unmanagedBody := testutil.MustMapField(t, testutil.MustMapField(t, unmanagedPost, "requestBody"), "content")
	unmanagedJSON := testutil.MustMapField(t, unmanagedBody, "application/json")
	unmanagedSchema := testutil.MustMapField(t, testutil.MustMapField(t, unmanagedJSON, "schema"), "properties")
	if _, ok := unmanagedSchema["scope_id"]; !ok {
		t.Fatal("iac/unmanaged-resources request schema missing scope_id")
	}
	if _, ok := unmanagedSchema["account_id"]; !ok {
		t.Fatal("iac/unmanaged-resources request schema missing account_id")
	}
	if _, ok := unmanagedSchema["finding_kinds"]; !ok {
		t.Fatal("iac/unmanaged-resources request schema missing finding_kinds")
	}
	unmanagedResponses := testutil.MustMapField(t, unmanagedPost, "responses")
	unmanagedOK := testutil.MustMapField(t, unmanagedResponses, "200")
	unmanagedContent := testutil.MustMapField(t, testutil.MustMapField(t, unmanagedOK, "content"), "application/json")
	unmanagedResponse := testutil.MustMapField(t, testutil.MustMapField(t, unmanagedContent, "schema"), "properties")
	if _, ok := unmanagedResponse["findings"]; !ok {
		t.Fatal("iac/unmanaged-resources response schema missing findings")
	}
	if _, ok := unmanagedResponse["total_findings_count"]; !ok {
		t.Fatal("iac/unmanaged-resources response schema missing total_findings_count")
	}
	if _, ok := unmanagedResponse["graph_projection_note"]; !ok {
		t.Fatal("iac/unmanaged-resources response schema missing graph_projection_note")
	}
	if _, ok := unmanagedResponse["story"]; !ok {
		t.Fatal("iac/unmanaged-resources response schema missing story")
	}
	if _, ok := unmanagedResponse["finding_groups"]; !ok {
		t.Fatal("iac/unmanaged-resources response schema missing finding_groups")
	}
	unmanagedFindings := testutil.MustMapField(t, unmanagedResponse, "findings")
	unmanagedFindingItems := testutil.MustMapField(t, unmanagedFindings, "items")
	unmanagedFindingProps := testutil.MustMapField(t, unmanagedFindingItems, "properties")
	for _, field := range []string{
		"management_status",
		"tags",
		"matched_terraform_state_address",
		"matched_terraform_config_file",
		"matched_terraform_module_path",
		"matched_other_iac_source",
		"service_candidates",
		"environment_candidates",
		"dependency_paths",
		"warning_flags",
	} {
		if _, ok := unmanagedFindingProps[field]; !ok {
			t.Fatalf("iac/unmanaged-resources finding schema missing %s", field)
		}
	}
	if _, ok := deadIaCResponse["limitations"]; !ok {
		t.Fatal("iac/dead response schema missing limitations")
	}

	statusPath := testutil.MustMapField(t, paths, "/api/v0/iac/management-status")
	statusPost := testutil.MustMapField(t, statusPath, "post")
	statusBody := testutil.MustMapField(t, testutil.MustMapField(t, statusPost, "requestBody"), "content")
	statusJSON := testutil.MustMapField(t, statusBody, "application/json")
	statusSchema := testutil.MustMapField(t, testutil.MustMapField(t, statusJSON, "schema"), "properties")
	if _, ok := statusSchema["arn"]; !ok {
		t.Fatal("iac/management-status request schema missing arn")
	}
	if _, ok := statusSchema["resource_id"]; !ok {
		t.Fatal("iac/management-status request schema missing resource_id")
	}
	statusResponses := testutil.MustMapField(t, statusPost, "responses")
	statusOK := testutil.MustMapField(t, statusResponses, "200")
	statusResponse := testutil.MustMapField(t, testutil.MustMapField(t, testutil.MustMapField(t, statusOK, "content"), "application/json"), "schema")
	statusProps := testutil.MustMapField(t, statusResponse, "properties")
	if _, ok := statusProps["management_status"]; !ok {
		t.Fatal("iac/management-status response schema missing management_status")
	}
	if _, ok := statusProps["story"]; !ok {
		t.Fatal("iac/management-status response schema missing story")
	}

	explainPath := testutil.MustMapField(t, paths, "/api/v0/iac/management-status/explain")
	explainPost := testutil.MustMapField(t, explainPath, "post")
	explainResponses := testutil.MustMapField(t, explainPost, "responses")
	explainOK := testutil.MustMapField(t, explainResponses, "200")
	explainProps := testutil.MustMapField(t, testutil.MustMapField(t, testutil.MustMapField(t, testutil.MustMapField(t, explainOK, "content"), "application/json"), "schema"), "properties")
	if _, ok := explainProps["evidence_groups"]; !ok {
		t.Fatal("iac/management-status/explain response schema missing evidence_groups")
	}

	relationshipsPath := testutil.MustMapField(t, paths, "/api/v0/code/relationships")
	relationshipsPost := testutil.MustMapField(t, relationshipsPath, "post")
	relationshipsBody := testutil.MustMapField(t, testutil.MustMapField(t, relationshipsPost, "requestBody"), "content")
	relationshipsJSON := testutil.MustMapField(t, relationshipsBody, "application/json")
	relationshipsSchema := testutil.MustMapField(t, testutil.MustMapField(t, relationshipsJSON, "schema"), "properties")
	if _, ok := relationshipsSchema["entity_id"]; !ok {
		t.Fatal("code/relationships request schema missing entity_id")
	}
	if _, ok := relationshipsSchema["name"]; !ok {
		t.Fatal("code/relationships request schema missing name")
	}
	if _, ok := relationshipsSchema["direction"]; !ok {
		t.Fatal("code/relationships request schema missing direction")
	}
	if _, ok := relationshipsSchema["relationship_type"]; !ok {
		t.Fatal("code/relationships request schema missing relationship_type")
	}
	if _, ok := relationshipsSchema["transitive"]; !ok {
		t.Fatal("code/relationships request schema missing transitive")
	}
	if _, ok := relationshipsSchema["max_depth"]; !ok {
		t.Fatal("code/relationships request schema missing max_depth")
	}

	traceDeploymentPath := testutil.MustMapField(t, paths, "/api/v0/impact/trace-deployment-chain")
	traceDeploymentPost := testutil.MustMapField(t, traceDeploymentPath, "post")
	traceDeploymentBody := testutil.MustMapField(t, testutil.MustMapField(t, traceDeploymentPost, "requestBody"), "content")
	traceDeploymentJSON := testutil.MustMapField(t, traceDeploymentBody, "application/json")
	traceDeploymentSchema := testutil.MustMapField(t, testutil.MustMapField(t, traceDeploymentJSON, "schema"), "properties")
	if _, ok := traceDeploymentSchema["service_name"]; !ok {
		t.Fatal("impact/trace-deployment-chain request schema missing service_name")
	}

	traceDeploymentResponses := testutil.MustMapField(t, traceDeploymentPost, "responses")
	traceDeploymentOK := testutil.MustMapField(t, traceDeploymentResponses, "200")
	traceDeploymentContent := testutil.MustMapField(t, testutil.MustMapField(t, traceDeploymentOK, "content"), "application/json")
	traceDeploymentResponse := testutil.MustMapField(t, testutil.MustMapField(t, traceDeploymentContent, "schema"), "properties")
	for _, field := range []string{
		"subject",
		"hostnames",
		"entrypoints",
		"network_paths",
		"observed_config_environments",
		"api_surface",
		"dependents",
		"deployment_sources",
		"cloud_resources",
		"k8s_resources",
		"image_refs",
		"k8s_relationships",
		"deployment_facts",
		"controller_driven_paths",
		"delivery_paths",
		"story_sections",
		"deployment_overview",
		"gitops_overview",
		"consumer_repositories",
		"provisioning_source_chains",
		"deployment_evidence",
		"documentation_overview",
		"support_overview",
		"controller_overview",
		"runtime_overview",
		"deployment_fact_summary",
		"drilldowns",
	} {
		if _, ok := traceDeploymentResponse[field]; !ok {
			t.Fatalf("impact/trace-deployment-chain response schema missing %s", field)
		}
	}
	controllerOverview := testutil.MustMapField(t, traceDeploymentResponse, "controller_overview")
	controllerOverviewProperties := testutil.MustMapField(t, controllerOverview, "properties")
	if _, ok := controllerOverviewProperties["entities"]; !ok {
		t.Fatal("impact/trace-deployment-chain controller_overview schema missing entities")
	}

	repositoryStoryPath := testutil.MustMapField(t, paths, "/api/v0/repositories/{repo_id}/story")
	repositoryStoryGet := testutil.MustMapField(t, repositoryStoryPath, "get")
	repositoryStoryResponses := testutil.MustMapField(t, repositoryStoryGet, "responses")
	repositoryStoryOK := testutil.MustMapField(t, repositoryStoryResponses, "200")
	repositoryStoryContent := testutil.MustMapField(t, testutil.MustMapField(t, repositoryStoryOK, "content"), "application/json")
	repositoryStorySchema := testutil.MustMapField(t, testutil.MustMapField(t, repositoryStoryContent, "schema"), "properties")
	for _, field := range []string{
		"repository",
		"subject",
		"story",
		"story_sections",
		"semantic_overview",
		"deployment_overview",
		"gitops_overview",
		"documentation_overview",
		"support_overview",
		"coverage_summary",
		"limitations",
		"drilldowns",
	} {
		if _, ok := repositoryStorySchema[field]; !ok {
			t.Fatalf("repositories/{repo_id}/story response schema missing %s", field)
		}
	}

	serviceContextPath := testutil.MustMapField(t, paths, "/api/v0/services/{service_name}/context")
	serviceContextGet := testutil.MustMapField(t, serviceContextPath, "get")
	serviceContextResponses := testutil.MustMapField(t, serviceContextGet, "responses")
	serviceContextOK := testutil.MustMapField(t, serviceContextResponses, "200")
	serviceContextContent := testutil.MustMapField(t, testutil.MustMapField(t, serviceContextOK, "content"), "application/json")
	serviceContextSchema := testutil.MustMapField(t, serviceContextContent, "schema")
	if got, want := serviceContextSchema["$ref"], "#/components/schemas/WorkloadContext"; got != want {
		t.Fatalf("services/{service_name}/context schema ref = %#v, want %#v", got, want)
	}
	workloadContextSchema := testutil.MustMapField(t, schemas, "WorkloadContext")
	workloadContextProperties := testutil.MustMapField(t, workloadContextSchema, "properties")
	for _, field := range []string{"deployment_evidence", "entrypoints", "network_paths", "dependents", "ingress_posture"} {
		if _, ok := workloadContextProperties[field]; !ok {
			t.Fatalf("WorkloadContext schema missing %s", field)
		}
	}

	repositoryCoveragePath := testutil.MustMapField(t, paths, "/api/v0/repositories/{repo_id}/coverage")
	repositoryCoverageGet := testutil.MustMapField(t, repositoryCoveragePath, "get")
	repositoryCoverageResponses := testutil.MustMapField(t, repositoryCoverageGet, "responses")
	repositoryCoverageOK := testutil.MustMapField(t, repositoryCoverageResponses, "200")
	repositoryCoverageContent := testutil.MustMapField(t, testutil.MustMapField(t, repositoryCoverageOK, "content"), "application/json")
	repositoryCoverageSchema := testutil.MustMapField(t, testutil.MustMapField(t, repositoryCoverageContent, "schema"), "properties")
	for _, field := range []string{
		"repo_id",
		"completeness_state",
		"graph_available",
		"server_content_available",
		"graph_gap_count",
		"content_gap_count",
		"file_count",
		"entity_count",
		"content_last_indexed_at",
		"last_error",
		"languages",
		"summary",
	} {
		if _, ok := repositoryCoverageSchema[field]; !ok {
			t.Fatalf("repositories/{repo_id}/coverage response schema missing %s", field)
		}
	}

	languageQueryPath := testutil.MustMapField(t, paths, "/api/v0/code/language-query")
	languageQueryPost := testutil.MustMapField(t, languageQueryPath, "post")
	languageQueryBody := testutil.MustMapField(t, testutil.MustMapField(t, languageQueryPost, "requestBody"), "content")
	languageQueryJSON := testutil.MustMapField(t, languageQueryBody, "application/json")
	languageQuerySchema := testutil.MustMapField(t, testutil.MustMapField(t, languageQueryJSON, "schema"), "properties")
	entityType := testutil.MustMapField(t, languageQuerySchema, "entity_type")
	enumValues, ok := entityType["enum"].([]any)
	if !ok {
		t.Fatalf("language-query entity_type enum type = %T, want []any", entityType["enum"])
	}
	if !containsValue(enumValues, "type_alias") ||
		!containsValue(enumValues, "annotation") ||
		!containsValue(enumValues, "protocol") ||
		!containsValue(enumValues, "impl_block") ||
		!containsValue(enumValues, "type_annotation") ||
		!containsValue(enumValues, "typedef") ||
		!containsValue(enumValues, "component") ||
		!containsValue(enumValues, "terraform_module") ||
		!containsValue(enumValues, "terragrunt_config") ||
		!containsValue(enumValues, "terragrunt_dependency") ||
		!containsValue(enumValues, "terragrunt_local") ||
		!containsValue(enumValues, "terragrunt_input") ||
		!containsValue(enumValues, "sql_table") ||
		!containsValue(enumValues, "sql_view") ||
		!containsValue(enumValues, "sql_function") ||
		!containsValue(enumValues, "sql_trigger") ||
		!containsValue(enumValues, "sql_index") ||
		!containsValue(enumValues, "sql_column") {
		t.Fatalf("language-query entity_type enum = %#v, want content-backed entity types", enumValues)
	}
}
