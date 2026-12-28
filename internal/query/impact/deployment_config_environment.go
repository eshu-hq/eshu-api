// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"strings"

	"github.com/eshu-hq/eshu-api/internal/environment"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// sanitizeDeploymentConfigEnvironment extracts row["environment"] and strips
// filename- or path-shaped values (such as poisoned Neo4j EvidenceArtifact
// properties like "dev-service.yaml") on read.
func sanitizeDeploymentConfigEnvironment(row map[string]any) string {
	return environment.SanitizeName(querycontract.StringVal(row, "environment"))
}

func deploymentConfigEnvironmentMatches(row map[string]any, env string) bool {
	if env == "" {
		return true
	}
	rowEnvironment := sanitizeDeploymentConfigEnvironment(row)
	if rowEnvironment == "" {
		return true
	}
	return strings.EqualFold(rowEnvironment, env)
}

func deploymentConfigPortableRow(row map[string]any) map[string]any {
	relativePath := querycontract.FirstNonEmptyString(querycontract.StringVal(row, "relative_path"), querycontract.StringVal(row, "path"), querycontract.StringVal(row, "file_path"), querycontract.StringVal(row, "config_path"))
	relativePath = strings.TrimPrefix(relativePath, "/")
	repoID := querycontract.FirstNonEmptyString(querycontract.StringVal(row, "source_repo_id"), querycontract.StringVal(row, "repo_id"))
	repoName := querycontract.FirstNonEmptyString(querycontract.StringVal(row, "source_repo_name"), querycontract.StringVal(row, "repo_name"))
	result := map[string]any{}
	for _, key := range []string{"artifact_family", "evidence_kind", "matched_alias", "matched_value", "resolved_id"} {
		if value := querycontract.StringVal(row, key); value != "" {
			result[key] = value
		}
	}
	if env := sanitizeDeploymentConfigEnvironment(row); env != "" {
		result["environment"] = env
	}
	if repoID != "" {
		result["repo_id"] = repoID
	}
	if repoName != "" {
		result["repo_name"] = repoName
	}
	if relativePath != "" {
		result["relative_path"] = relativePath
	}
	if line := querycontract.IntVal(row, "start_line"); line > 0 {
		result["start_line"] = line
	}
	if line := querycontract.IntVal(row, "end_line"); line > 0 {
		result["end_line"] = line
	}
	return result
}
