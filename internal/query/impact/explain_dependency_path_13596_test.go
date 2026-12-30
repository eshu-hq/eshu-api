// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/impact/deployment"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// TestExplainDependencyPathTraversesOnlyDependencyEdges pins #13596
// item 3: the shortestPath pattern must be typed to dependency edges so a
// service-to-service explanation can never route through an advisory
// node over AFFECTED_BY_WORKLOAD supply-chain edges.
func TestExplainDependencyPathTraversesOnlyDependencyEdges(t *testing.T) {
	t.Parallel()

	var pathCypher string
	handler := &Handler{
		Profile: querycontract.ProfileLocalAuthoritative,
		Neo4j: graph.FakeGraphReaderWithSingle{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if strings.Contains(cypher, "shortestPath") {
					pathCypher = cypher
					return nil, nil
				}
				if _, ok := params["source_id"]; ok {
					return map[string]any{"label": "Workload", "id": "workload:source", "name": "source", "labels": []any{"Workload"}}, nil
				}
				return map[string]any{"label": "Workload", "id": "workload:target", "name": "target", "labels": []any{"Workload"}}, nil
			},
		},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/impact/explain-dependency-path",
		bytes.NewBufferString(`{"source":"workload:source","target":"workload:target"}`))
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	handler.explainDependencyPath(rec, req)
	_ = testutil.DecodeImpactEnvelopeData(t, rec)

	if strings.Contains(pathCypher, "-[*1..8]-") {
		t.Fatalf("shortestPath must not traverse untyped edges: %s", pathCypher)
	}
	tokens := make(map[string]struct{})
	for _, tok := range ExtractRelationshipTypeTokens(pathCypher) {
		tokens[tok] = struct{}{}
	}
	for _, forbidden := range []string{
		"EXPOSES",
		"AFFECTED_BY_WORKLOAD",
		"AFFECTED_BY_IMAGE",
		"AFFECTED_BY",
		"REFERENCES_ADVISORY",
		"HAS_VULNERABILITY",
		"VULNERABLE_TO",
	} {
		if _, found := tokens[forbidden]; found {
			t.Fatalf("shortestPath must exclude edge type %s: %s", forbidden, pathCypher)
		}
	}
	for _, edge := range []string{
		"DEPENDS_ON",
		"DEFINES",
		"CALLS",
		"RUNS_ON",
		"USES",
		"RUNS_IMAGE",
		"BUILT_FROM",
		"EXPOSES_ENDPOINT",
		"HANDLES_ROUTE",
		"INHERITS",
		"IMPLEMENTS",
		"EXTENDS_BASE",
		"TRIGGERS",
		"INDEXES",
		"MIGRATES",
		"APPLIED_AS",
		"APPLIED_FROM_MODULE",
		"DEPLOYS_TO",
		"DEPLOYMENT_SOURCE",
		"PUBLISHES",
		"HAS_VERSION",
		"DECLARES_DEPENDENCY",
		"DEPENDS_ON_PACKAGE",
	} {
		if _, found := tokens[edge]; !found {
			t.Fatalf("shortestPath must keep dependency edge %s: %s", edge, pathCypher)
		}
	}
}

// staticDependencyPathProbe returns caller-specified path nodes and hops so
// tests can prove both accepted provenance paths and rejected advisory paths
// end-to-end through Handler.explainDependencyPath.
type staticDependencyPathProbe struct {
	stubImpactPathProbe
	nodes []deployment.ImpactNodeIdentity
	hops  []map[string]any
}

func (*staticDependencyPathProbe) ResolveAnchor(_ context.Context, _ querycontract.GraphQuery, _, id string) (*deployment.ResolvedImpactAnchor, error) {
	return &deployment.ResolvedImpactAnchor{ID: id, Name: id, Label: "Workload", Labels: []string{"Workload"}}, nil
}

func (p *staticDependencyPathProbe) PathHasNodes(any) bool { return len(p.nodes) > 0 }

func (p *staticDependencyPathProbe) PathNodes(any) []deployment.ImpactNodeIdentity {
	return p.nodes
}

func (p *staticDependencyPathProbe) DependencyHops(_, _ any) []map[string]any {
	return p.hops
}

func runExplainDependencyPathWithProbe(t *testing.T, probe PathProbeBackend, sourceID, targetID string) map[string]any {
	t.Helper()
	handler := &Handler{
		Profile:   querycontract.ProfileLocalAuthoritative,
		PathProbe: probe,
		Neo4j: graph.FakeGraphReaderWithSingle{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if strings.Contains(cypher, "shortestPath") {
					depth := 1
					if sp, ok := probe.(*staticDependencyPathProbe); ok && len(sp.hops) > 0 {
						depth = len(sp.hops)
					}
					return map[string]any{"depth": depth, "ns": "backend-path", "rels": "backend-relationships"}, nil
				}
				if _, ok := params["source_id"]; ok {
					return map[string]any{"label": "Workload", "id": sourceID, "name": sourceID, "labels": []any{"Workload"}}, nil
				}
				return map[string]any{"label": "Workload", "id": targetID, "name": targetID, "labels": []any{"Workload"}}, nil
			},
		},
	}
	body := `{"source":"` + sourceID + `","target":"` + targetID + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v0/impact/explain-dependency-path", bytes.NewBufferString(body))
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	handler.explainDependencyPath(rec, req)
	return testutil.DecodeImpactEnvelopeData(t, rec)
}

// TestExplainDependencyPathSuppressesAdvisoryTraversal pins the Go-side
// guard: even if a backend returns an advisory-routed path (GHSA/CVE nodes,
// AFFECTED_BY_WORKLOAD, or REFERENCES_ADVISORY), the handler must not present
// it as a dependency explanation.
func TestExplainDependencyPathSuppressesAdvisoryTraversal(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		nodes []deployment.ImpactNodeIdentity
		hops  []map[string]any
	}{
		{
			name: "ghsa_affected_by_workload",
			nodes: []deployment.ImpactNodeIdentity{
				{ID: "workload:source", Labels: []string{"Workload"}},
				{ID: "GHSA-0000-0000-0000", Name: "GHSA-0000-0000-0000", Labels: []string{"AdvisoryGroup"}},
				{ID: "workload:target", Labels: []string{"Workload"}},
			},
			hops: []map[string]any{
				{"from_id": "workload:source", "to_id": "GHSA-0000-0000-0000", "type": "AFFECTED_BY_WORKLOAD"},
				{"from_id": "GHSA-0000-0000-0000", "to_id": "workload:target", "type": "AFFECTED_BY_WORKLOAD"},
			},
		},
		{
			name: "cve_interior_node",
			nodes: []deployment.ImpactNodeIdentity{
				{ID: "workload:source", Labels: []string{"Workload"}},
				{ID: "CVE-2026-1234", Name: "CVE-2026-1234", Labels: []string{"CVE"}},
				{ID: "workload:target", Labels: []string{"Workload"}},
			},
			hops: []map[string]any{
				{"from_id": "workload:source", "to_id": "CVE-2026-1234", "type": "DEPENDS_ON"},
				{"from_id": "CVE-2026-1234", "to_id": "workload:target", "type": "DEPENDS_ON"},
			},
		},
		{
			name: "references_advisory_edge",
			nodes: []deployment.ImpactNodeIdentity{
				{ID: "workload:source", Labels: []string{"Workload"}},
				{ID: "alert:sec-1", Name: "sec-1", Labels: []string{"SecurityAlert"}},
				{ID: "workload:target", Labels: []string{"Workload"}},
			},
			hops: []map[string]any{
				{"from_id": "workload:source", "to_id": "alert:sec-1", "type": "REFERENCES_ADVISORY"},
				{"from_id": "alert:sec-1", "to_id": "workload:target", "type": "DEPENDS_ON"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			probe := &staticDependencyPathProbe{nodes: tc.nodes, hops: tc.hops}
			data := runExplainDependencyPathWithProbe(t, probe, "workload:source", "workload:target")
			if path, ok := data["path"]; ok && path != nil {
				t.Fatalf("advisory path %s must be suppressed, got %#v", tc.name, path)
			}
			if source, _ := data["source"].(map[string]any); source["id"] != "workload:source" {
				t.Fatalf("source = %#v, want the resolved source", data["source"])
			}
		})
	}
}

// TestExplainDependencyPathAllowsValidNonAdvisoryProvenancePaths pins that
// real non-advisory provenance traversals (RUNS_IMAGE -> BUILT_FROM and USES)
// succeed end-to-end and return their hops.
func TestExplainDependencyPathAllowsValidNonAdvisoryProvenancePaths(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		sourceID  string
		targetID  string
		nodes     []deployment.ImpactNodeIdentity
		hops      []map[string]any
		wantDepth float64
	}{
		{
			name:     "runs_image_built_from",
			sourceID: "workload:checkout",
			targetID: "repository:r_checkout",
			nodes: []deployment.ImpactNodeIdentity{
				{ID: "workload:checkout", Name: "checkout", Labels: []string{"Workload"}},
				{ID: "image:sha256:abc", Name: "checkout:v1", Labels: []string{"ContainerImage"}},
				{ID: "repository:r_checkout", Name: "checkout-api", Labels: []string{"Repository"}},
			},
			hops: []map[string]any{
				{"from_id": "workload:checkout", "to_id": "image:sha256:abc", "type": "RUNS_IMAGE"},
				{"from_id": "image:sha256:abc", "to_id": "repository:r_checkout", "type": "BUILT_FROM"},
			},
			wantDepth: 2,
		},
		{
			name:     "uses_cloud_resource",
			sourceID: "workload-instance:checkout-prod",
			targetID: "cloud-resource:rds-orders",
			nodes: []deployment.ImpactNodeIdentity{
				{ID: "workload-instance:checkout-prod", Name: "checkout-prod", Labels: []string{"WorkloadInstance"}},
				{ID: "cloud-resource:rds-orders", Name: "rds-orders", Labels: []string{"CloudResource"}},
			},
			hops: []map[string]any{
				{"from_id": "workload-instance:checkout-prod", "to_id": "cloud-resource:rds-orders", "type": "USES"},
			},
			wantDepth: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			probe := &staticDependencyPathProbe{nodes: tc.nodes, hops: tc.hops}
			data := runExplainDependencyPathWithProbe(t, probe, tc.sourceID, tc.targetID)
			path, ok := data["path"].(map[string]any)
			if !ok || path == nil {
				t.Fatalf("valid non-advisory path %s must not be suppressed; data=%#v", tc.name, data)
			}
			if got := path["depth"]; got != tc.wantDepth {
				t.Fatalf("path.depth = %#v, want %v", got, tc.wantDepth)
			}
			hops, ok := path["hops"].([]any)
			if !ok || len(hops) != len(tc.hops) {
				t.Fatalf("path.hops = %#v, want %d hops", path["hops"], len(tc.hops))
			}
		})
	}
}

// TestExplainDependencyPathAdvisoryHelpersClassifyNodesAndEdges pins
// both the negative advisory guards (CVE/GHSA prefixes and
// AFFECTED_BY_IMAGE / REFERENCES_ADVISORY edges) and the positive dependency
// path case so legitimate service dependency hops are never suppressed.
func TestExplainDependencyPathAdvisoryHelpersClassifyNodesAndEdges(t *testing.T) {
	t.Parallel()

	cvePath := []deployment.ImpactNodeIdentity{
		{ID: "workload:source", Labels: []string{"Workload"}},
		{ID: "CVE-2026-1234", Name: "CVE-2026-1234"},
		{ID: "workload:target", Labels: []string{"Workload"}},
	}
	if !containsAdvisoryPathNode(cvePath) {
		t.Fatal("interior CVE- node must be rejected even without an Advisory label")
	}

	cleanPath := []deployment.ImpactNodeIdentity{
		{ID: "workload:source", Labels: []string{"Workload"}},
		{ID: "repository:r_shared", Name: "shared-lib", Labels: []string{"Repository"}},
		{ID: "workload:target", Labels: []string{"Workload"}},
	}
	if containsAdvisoryPathNode(cleanPath) {
		t.Fatal("clean Workload -> Repository -> Workload path must not be treated as advisory")
	}

	if !dependencyPathUsesExcludedEdge([]map[string]any{{"type": "AFFECTED_BY_IMAGE"}}) {
		t.Fatal("AFFECTED_BY_IMAGE must be excluded")
	}
	if !dependencyPathUsesExcludedEdge([]map[string]any{{"type": "REFERENCES_ADVISORY"}}) {
		t.Fatal("REFERENCES_ADVISORY must be excluded")
	}
	if dependencyPathUsesExcludedEdge([]map[string]any{{"type": "DEPENDS_ON"}, {"type": "DEFINES"}, {"type": "RUNS_IMAGE"}, {"type": "BUILT_FROM"}, {"type": "USES"}}) {
		t.Fatal("DEPENDS_ON / DEFINES / RUNS_IMAGE / BUILT_FROM / USES hops must be allowed")
	}
}
