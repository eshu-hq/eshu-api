// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package scoperetirement

import (
	"context"
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

var scopeRetirementRetractLabels = []string{
	"Attestation",
	"CloudSecurityFinding",
	"ContainerImage",
	"ContainerImageDescriptor",
	"ContainerImageIndex",
	"ContainerImageTagObservation",
	"DNSRecord",
	"DocumentationDocument",
	"IAMWildcardScope",
	"OciImageReferrer",
	"OciRegistryRepository",
	"Package",
	"PackageArtifact",
	"PackageDependency",
	"PackageVersion",
	"RegistryEvent",
	"ResourceVulnerabilityPosture",
	"SBOMDocument",
	"SecretsIAMSecretMetadataPath",
	"SecretsIAMServiceAccount",
	"SecretsIAMVaultAuthRole",
	"SecretsIAMVaultPolicy",
	"SecurityAlert",
	"SourceLocalRecord",
	"ToxicCombinationFinding",
	"TrustedAdvisorCheck",
	"WorkItem",
}

var scopeRetirementSBOMImageLabels = []string{
	"ContainerImage",
	"ContainerImageIndex",
}

type scopeRetirementGraphCounts struct {
	Nodes         int64
	Relationships int64
}

func previewStandaloneScopeGraph(
	ctx context.Context,
	reader querycontract.GraphQuery,
	scopeID string,
) (scopeRetirementGraphCounts, error) {
	scopeID = strings.TrimSpace(scopeID)
	if scopeID == "" {
		return scopeRetirementGraphCounts{}, fmt.Errorf("scope retirement graph preview: empty scope_id")
	}
	if reader == nil {
		return scopeRetirementGraphCounts{}, nil
	}
	params := map[string]any{"scope_id": scopeID}
	var nodes, rels int64
	for _, label := range scopeRetirementRetractLabels {
		edgeCypher := fmt.Sprintf(`MATCH (n:%s {scope_id: $scope_id})-[r]-(other)
WHERE r.scope_id = $scope_id
  AND (startNode(r) = n OR coalesce(other.scope_id, '') <> $scope_id)
RETURN count(DISTINCT r) AS total`, label)
		edgeCount, err := querySingleInt64(ctx, reader, edgeCypher, params, "total")
		if err != nil {
			return scopeRetirementGraphCounts{}, fmt.Errorf("scope retirement graph preview edges %s: %w", label, err)
		}
		rels += edgeCount
		nodeCypher := fmt.Sprintf(`MATCH (n:%s {scope_id: $scope_id})
RETURN count(n) AS total`, label)
		nodeCount, err := querySingleInt64(ctx, reader, nodeCypher, params, "total")
		if err != nil {
			return scopeRetirementGraphCounts{}, fmt.Errorf("scope retirement graph preview %s: %w", label, err)
		}
		nodes += nodeCount
	}
	for _, imgLabel := range scopeRetirementSBOMImageLabels {
		compCypher := fmt.Sprintf(`MATCH (s:SBOMDocument {scope_id: $scope_id})
WHERE s.subject_digest IS NOT NULL
MATCH (img:%s {digest: s.subject_digest})-[r:CONTAINS_COMPONENT {document_id: s.id}]->(t)
WHERE r.scope_id = $scope_id
  AND coalesce(img.scope_id, '') <> $scope_id
  AND coalesce(t.scope_id, '') <> $scope_id
RETURN count(DISTINCT r) AS total`, imgLabel)
		compCount, err := querySingleInt64(ctx, reader, compCypher, params, "total")
		if err != nil {
			return scopeRetirementGraphCounts{}, fmt.Errorf("scope retirement graph preview sbom component edges %s: %w", imgLabel, err)
		}
		rels += compCount
	}
	return scopeRetirementGraphCounts{Nodes: nodes, Relationships: rels}, nil
}

func querySingleInt64(
	ctx context.Context,
	reader querycontract.GraphQuery,
	cypher string,
	params map[string]any,
	key string,
) (int64, error) {
	rows, err := reader.Run(ctx, cypher, params)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	raw, ok := rows[0][key]
	if !ok || raw == nil {
		return 0, nil
	}
	switch v := raw.(type) {
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case float64:
		return int64(v), nil
	default:
		return 0, fmt.Errorf("unexpected count type %T for %q", raw, key)
	}
}
