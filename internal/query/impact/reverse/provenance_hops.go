// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package reverse

import "github.com/eshu-hq/eshu-api/internal/query/querycontract"

func classifyHopsResolutionPath(hops []map[string]any, fallback string) string {
	var hasApplied, hasMatches, hasTracks, hasOwning, hasBuilt, hasRuns bool
	for _, h := range hops {
		switch querycontract.StringVal(h, "type") {
		case "APPLIED_AS":
			hasApplied = true
		case "MATCHES_STATE":
			hasMatches = true
		case "TRACKS_STATE":
			hasTracks = true
		case "OWNING_REPO":
			hasOwning = true
		case "BUILT_FROM":
			hasBuilt = true
		case "RUNS_IMAGE", "AWS_lambda_function_uses_image":
			hasRuns = true
		}
	}
	switch {
	case hasApplied && hasMatches:
		return "applied_as_matches_state"
	case hasApplied && hasTracks:
		return "applied_as_tracks_state"
	case hasMatches:
		return "matches_state"
	case hasTracks:
		return "tracks_state"
	case hasOwning:
		return "owning_repo_id"
	case hasApplied:
		return "applied_as"
	case hasRuns && hasBuilt:
		return "runs_image_built_from"
	case hasBuilt:
		return "built_from"
	default:
		return fallback
	}
}

func hopsForProvisioningPath(resPath string, prefix []map[string]any) []map[string]any {
	hops := append([]map[string]any{}, prefix...)
	switch resPath {
	case "applied_as_matches_state":
		hops = append(hops,
			map[string]any{"type": "APPLIED_AS", "reason": "terraform_state_resource"},
			map[string]any{"type": "MATCHES_STATE", "reason": "terraform_resource"},
			map[string]any{"type": "CONTAINS", "reason": "repository_iac"},
		)
	case "applied_as_tracks_state":
		hops = append(hops,
			map[string]any{"type": "APPLIED_AS", "reason": "terraform_state_resource"},
			map[string]any{"type": "TRACKS_STATE", "reason": "terraform_backend"},
			map[string]any{"type": "CONTAINS", "reason": "repository_iac"},
		)
	case "matches_state":
		hops = append(hops,
			map[string]any{"type": "MATCHES_STATE", "reason": "terraform_resource"},
			map[string]any{"type": "CONTAINS", "reason": "repository_iac"},
		)
	case "tracks_state":
		hops = append(hops,
			map[string]any{"type": "TRACKS_STATE", "reason": "terraform_backend"},
			map[string]any{"type": "CONTAINS", "reason": "repository_iac"},
		)
	case "applied_as":
		hops = append(hops,
			map[string]any{"type": "APPLIED_AS", "reason": "terraform_state_resource"},
		)
	default:
		hops = append(hops, map[string]any{"type": "OWNING_REPO", "reason": resPath})
	}
	return hops
}

func hopsForBuildPath(resPath string, prefix []map[string]any) []map[string]any {
	hops := append([]map[string]any{}, prefix...)
	if resPath == "workload_instance_runs_image_built_from" {
		hops = append(hops, map[string]any{"type": "USES", "reason": "workload_instance"})
	}
	hops = append(hops,
		map[string]any{"type": "RUNS_IMAGE", "reason": "container_image"},
		map[string]any{"type": "BUILT_FROM", "reason": "source_repository"},
	)
	return hops
}

func hopsForConsumingWorkloadPath(prefix []map[string]any) []map[string]any {
	hops := append([]map[string]any{}, prefix...)
	hops = append(hops,
		map[string]any{"type": "USES", "reason": "workload_instance"},
		map[string]any{"type": "INSTANCE_OF", "reason": "workload"},
		map[string]any{"type": "DEFINES", "reason": "defining_repository"},
	)
	return hops
}

func upsertDerivedPath(byRepo map[string]map[string]any, repoID, repoName string, hops []map[string]any) {
	if repoID == "" {
		return
	}
	depth := len(hops)
	if existing, ok := byRepo[repoID]; ok && querycontract.IntVal(existing, "depth") <= depth {
		return
	}
	byRepo[repoID] = map[string]any{
		"repo_id":   repoID,
		"repo_name": repoName,
		"depth":     depth,
		"hops":      hops,
	}
}
