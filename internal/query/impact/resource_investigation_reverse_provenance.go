// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"context"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/impact/deployment"
	"github.com/eshu-hq/eshu-api/internal/query/impact/reverse"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// appendCloudReversePaths is the CloudResource failover behind
// loadResourceInvestigationSectionsWithCloud (#13595). The bounded
// variable-depth repository traversals
// (ResourceInvestigationRepoPathsCypher, *1..maxDepth in one direction per
// read) cannot express the exact multi-leg provenance shapes the reverse
// reads use -- for example the CloudResource <-APPLIED_AS-
// TerraformStateResource <-TRACKS_STATE- TerraformBackend <-CONTAINS- File
// <-CONTAINS- Repository chain, which needs four directed hops and edges
// the generic traversal never names. When both section reads come back
// empty for a CloudResource anchor with a canonical uid (matching
// ReverseProvenanceByCloudUIDsCypher's CloudResource {uid:} lookup and
// resourceInvestigationCanUseCloudUIDAnchor), this runs the same
// reverse.LoadReverseProvenance read trace-resource-to-code uses for
// provisioning attribution and merges its derived paths into the outgoing
// set, so both surfaces resolve the identical repository from identical
// graph truth. When the generic traversal already found paths, the anchor
// is not a CloudResource, or the candidate carries no uid, the sections
// pass through untouched without issuing an extra graph read.
func (h *Handler) appendCloudReversePaths(
	ctx context.Context,
	req ResourceInvestigationRequest,
	selected *ResourceInvestigationCandidate,
	access querycontract.RepositoryAccessFilter,
	incoming []map[string]any,
	outgoing []map[string]any,
	truncated bool,
) ([]map[string]any, bool, error) {
	if selected == nil || resourceInvestigationAnchorLabel(selected) != "CloudResource" {
		return outgoing, truncated, nil
	}
	if hasProvisioningProvenancePath(incoming) || hasProvisioningProvenancePath(outgoing) {
		return outgoing, truncated, nil
	}
	uid := strings.TrimSpace(selected.UID)
	if uid == "" || h == nil || h.Neo4j == nil {
		return outgoing, truncated, nil
	}
	prov, err := reverse.LoadReverseProvenance(ctx, h.Neo4j, access, []string{uid}, nil, "", nil, req.Limit)
	if err != nil {
		return outgoing, truncated, err
	}
	if len(prov.DerivedPaths) == 0 {
		return outgoing, truncated, nil
	}
	merged := deployment.FilterRowsByRepoIDForAccess(reverseDerivedOutgoingPaths(outgoing, prov.DerivedPaths), access)
	return merged, truncated || prov.Truncated, nil
}

func hasProvisioningProvenancePath(paths []map[string]any) bool {
	for _, path := range paths {
		if isProvisioningProvenancePath(path) {
			return true
		}
	}
	return false
}

// isProvisioningProvenancePath reports whether a path carries at least one
// provisioning hop (APPLIED_AS, MATCHES_STATE, TRACKS_STATE, OWNING_REPO).
// Non-provisioning reverse paths (such as consuming_workload USES ->
// INSTANCE_OF -> DEFINES) must never be merged into provisioning_paths, or
// BuildProvenanceFromInvestigation would misclassify them as build_repo.
func isProvisioningProvenancePath(path map[string]any) bool {
	if hops, ok := path["hops"].([]map[string]any); ok {
		for _, hop := range hops {
			switch querycontract.StringVal(hop, "type") {
			case "APPLIED_AS", "MATCHES_STATE", "TRACKS_STATE", "OWNING_REPO":
				return true
			}
		}
		return false
	}
	rawHops, ok := path["hops"].([]any)
	if !ok {
		return false
	}
	for _, item := range rawHops {
		hop, _ := item.(map[string]any)
		switch querycontract.StringVal(hop, "type") {
		case "APPLIED_AS", "MATCHES_STATE", "TRACKS_STATE", "OWNING_REPO":
			return true
		}
	}
	return false
}

// reverseDerivedOutgoingPaths merges provisioning reverse derived paths into
// the section outgoing set, deduplicated by repository, so the paged response
// and the BuildProvenanceFromInvestigation synthesis downstream both see them
// as ordinary outgoing provisioning paths without misclassifying consuming
// workload or build paths.
func reverseDerivedOutgoingPaths(
	outgoing []map[string]any,
	derived []map[string]any,
) []map[string]any {
	merged := make([]map[string]any, 0, len(outgoing)+len(derived))
	seen := make(map[string]struct{}, len(outgoing)+len(derived))
	for _, path := range outgoing {
		merged = append(merged, path)
		if repoID := querycontract.StringVal(path, "repo_id"); repoID != "" {
			seen[repoID] = struct{}{}
		}
	}
	for _, path := range derived {
		if !isProvisioningProvenancePath(path) {
			continue
		}
		repoID := querycontract.StringVal(path, "repo_id")
		if repoID == "" {
			continue
		}
		if _, ok := seen[repoID]; ok {
			continue
		}
		seen[repoID] = struct{}{}
		merged = append(merged, map[string]any{
			"repo_id":   repoID,
			"repo_name": querycontract.StringVal(path, "repo_name"),
			"direction": "outgoing",
			"depth":     querycontract.IntVal(path, "depth"),
			"hops":      path["hops"],
		})
	}
	return merged
}
