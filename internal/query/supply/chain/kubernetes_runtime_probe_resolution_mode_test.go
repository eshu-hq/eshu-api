// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package chain

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
)

type syntheticRunsImageEdge struct {
	workloadUID      string
	digest           string
	sourceDigest     string
	evidenceSource   string
	resolutionMode   string
	edgeScopeID      string
	edgeGenerationID string
}

// modeFilteringKubernetesGraph models the RUNS_IMAGE edge predicates enforced
// by KubernetesRuntimeProbeCypher so tests fail when the Cypher or query
// parameters drop an exact resolution mode or admit a non-exact one.
type modeFilteringKubernetesGraph struct {
	edges  []syntheticRunsImageEdge
	cypher string
	params map[string]any
}

func (g *modeFilteringKubernetesGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.cypher = cypher
	g.params = params
	digests, _ := params["subject_digests"].([]string)
	evidenceSource, _ := params["evidence_source"].(string)
	allowedModes := extractAllowedResolutionModes(cypher, params)
	var rows []map[string]any
	for _, edge := range g.edges {
		if !slices.Contains(digests, edge.digest) {
			continue
		}
		if edge.evidenceSource != evidenceSource || edge.sourceDigest != edge.digest {
			continue
		}
		if !slices.Contains(allowedModes, edge.resolutionMode) {
			continue
		}
		rows = append(rows, map[string]any{
			"matched_digest":     edge.digest,
			"workload_uid":       edge.workloadUID,
			"edge_scope_id":      edge.edgeScopeID,
			"edge_generation_id": edge.edgeGenerationID,
		})
	}
	return rows, nil
}

func (g *modeFilteringKubernetesGraph) RunSingle(context.Context, string, map[string]any) (map[string]any, error) {
	return nil, nil
}

func extractAllowedResolutionModes(cypher string, params map[string]any) []string {
	if strings.Contains(cypher, "rel.resolution_mode IN $resolution_modes") {
		modes, _ := params["resolution_modes"].([]string)
		return modes
	}
	if strings.Contains(cypher, "rel.resolution_mode = $resolution_mode") {
		if mode, ok := params["resolution_mode"].(string); ok && mode != "" {
			return []string{mode}
		}
	}
	return nil
}

func TestApplySupplyChainKubernetesRuntimeEvidenceIncludesOwnedPodCRIDigestControllerAndExcludesNonExactModes(t *testing.T) {
	t.Parallel()

	digest := "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	graph := &modeFilteringKubernetesGraph{
		edges: []syntheticRunsImageEdge{
			{
				workloadUID:      "kw-deployment-api",
				digest:           digest,
				sourceDigest:     digest,
				evidenceSource:   KubernetesRuntimeEvidenceSource,
				resolutionMode:   "owned_pod_cri_digest",
				edgeScopeID:      "scope-cluster-a",
				edgeGenerationID: "gen-1",
			},
			{
				workloadUID:      "kw-pod-api-0",
				digest:           digest,
				sourceDigest:     digest,
				evidenceSource:   KubernetesRuntimeEvidenceSource,
				resolutionMode:   "digest",
				edgeScopeID:      "scope-cluster-a",
				edgeGenerationID: "gen-1",
			},
			{
				workloadUID:      "kw-deployment-disagreeing-pods",
				digest:           digest,
				sourceDigest:     digest,
				evidenceSource:   KubernetesRuntimeEvidenceSource,
				resolutionMode:   "owned_pod_cri_digest_disagreement",
				edgeScopeID:      "scope-cluster-a",
				edgeGenerationID: "gen-1",
			},
			{
				workloadUID:      "kw-deployment-tag-only",
				digest:           digest,
				sourceDigest:     digest,
				evidenceSource:   KubernetesRuntimeEvidenceSource,
				resolutionMode:   "tag_only",
				edgeScopeID:      "scope-cluster-a",
				edgeGenerationID: "gen-1",
			},
			{
				workloadUID:      "kw-deployment-unconfirmed",
				digest:           digest,
				sourceDigest:     digest,
				evidenceSource:   KubernetesRuntimeEvidenceSource,
				resolutionMode:   "unconfirmed",
				edgeScopeID:      "scope-cluster-a",
				edgeGenerationID: "gen-1",
			},
			{
				workloadUID:      "kw-deployment-unauthorized",
				digest:           digest,
				sourceDigest:     digest,
				evidenceSource:   KubernetesRuntimeEvidenceSource,
				resolutionMode:   "owned_pod_cri_digest",
				edgeScopeID:      "scope-cluster-denied",
				edgeGenerationID: "gen-denied",
			},
		},
	}
	inventory := &stubKubernetesWorkloadInventory{
		rows: []KubernetesRuntimeWorkloadMatch{
			{
				Digest: digest,
				WorkloadRef: packet.KubernetesRuntimeWorkloadRef{
					UID: "kw-deployment-api", ClusterID: "cluster-a", Namespace: "payments", Name: "api",
				},
			},
			{
				Digest: digest,
				WorkloadRef: packet.KubernetesRuntimeWorkloadRef{
					UID: "kw-pod-api-0", ClusterID: "cluster-a", Namespace: "payments", Name: "api-0",
				},
			},
			// Even if the inventory returned matches for non-exact edges, the
			// graph must never nominate them as candidates.
			{
				Digest: digest,
				WorkloadRef: packet.KubernetesRuntimeWorkloadRef{
					UID: "kw-deployment-disagreeing-pods", ClusterID: "cluster-a", Namespace: "payments", Name: "disagreeing",
				},
			},
			{
				Digest: digest,
				WorkloadRef: packet.KubernetesRuntimeWorkloadRef{
					UID: "kw-deployment-tag-only", ClusterID: "cluster-a", Namespace: "payments", Name: "tag-only",
				},
			},
			{
				Digest: digest,
				WorkloadRef: packet.KubernetesRuntimeWorkloadRef{
					UID: "kw-deployment-unconfirmed", ClusterID: "cluster-a", Namespace: "payments", Name: "unconfirmed",
				},
			},
		},
	}
	handler := &Handler{Neo4j: graph, KubernetesWorkloadInventory: inventory}
	rows := []impact.FindingRow{{FindingID: "finding-1", SubjectDigest: digest}}

	access := querycontract.RepositoryAccessFilter{
		AllowedRepositoryIDs: []string{"repository:payments"},
		AllowedScopeIDs:      []string{"scope-cluster-a"},
	}
	if err := handler.applySupplyChainKubernetesRuntimeEvidence(context.Background(), access, rows); err != nil {
		t.Fatalf("applySupplyChainKubernetesRuntimeEvidence() error = %v", err)
	}

	gotCandidateUIDs := make([]string, 0, len(inventory.candidates))
	for _, candidate := range inventory.candidates {
		gotCandidateUIDs = append(gotCandidateUIDs, candidate.WorkloadUID)
	}
	wantCandidateUIDs := []string{"kw-deployment-api", "kw-deployment-unauthorized", "kw-pod-api-0"}
	if !slices.Equal(gotCandidateUIDs, wantCandidateUIDs) {
		t.Fatalf("graph candidates = %v, want %v (must include exact digest + owned_pod_cri_digest and exclude non-exact modes)", gotCandidateUIDs, wantCandidateUIDs)
	}

	gotRefUIDs := make([]string, 0, len(rows[0].KubernetesRuntimeWorkloadRefs))
	for _, ref := range rows[0].KubernetesRuntimeWorkloadRefs {
		gotRefUIDs = append(gotRefUIDs, ref.UID)
	}
	wantRefUIDs := []string{"kw-deployment-api", "kw-pod-api-0"}
	if !slices.Equal(gotRefUIDs, wantRefUIDs) {
		t.Fatalf("kubernetes_runtime_workload_refs = %v, want %v", gotRefUIDs, wantRefUIDs)
	}
}
