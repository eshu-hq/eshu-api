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
	if strings.Contains(pathCypher, "AFFECTED_BY_WORKLOAD") {
		t.Fatalf("shortestPath must exclude AFFECTED_BY_WORKLOAD: %s", pathCypher)
	}
	for _, edge := range []string{"DEPENDS_ON", "DEFINES", "CALLS", "RUNS_ON"} {
		if !strings.Contains(pathCypher, edge) {
			t.Fatalf("shortestPath must keep dependency edge %s: %s", edge, pathCypher)
		}
	}
}

// advisoryPathProbe returns a decoded path that routes through a GHSA
// advisory node over AFFECTED_BY_WORKLOAD hops, the shape a backend that
// ignored the typed pattern could still hand back.
type advisoryPathProbe struct {
	stubImpactPathProbe
}

func (*advisoryPathProbe) ResolveAnchor(_ context.Context, _ querycontract.GraphQuery, _, id string) (*deployment.ResolvedImpactAnchor, error) {
	return &deployment.ResolvedImpactAnchor{ID: id, Name: id, Label: "Workload", Labels: []string{"Workload"}}, nil
}

func (*advisoryPathProbe) PathHasNodes(any) bool { return true }

func (*advisoryPathProbe) PathNodes(any) []deployment.ImpactNodeIdentity {
	return []deployment.ImpactNodeIdentity{
		{ID: "workload:source", Labels: []string{"Workload"}},
		{ID: "GHSA-0000-0000-0000", Name: "GHSA-0000-0000-0000", Labels: []string{"AdvisoryGroup"}},
		{ID: "workload:target", Labels: []string{"Workload"}},
	}
}

func (*advisoryPathProbe) DependencyHops(_, _ any) []map[string]any {
	return []map[string]any{
		{"from_id": "workload:source", "to_id": "GHSA-0000-0000-0000", "type": "AFFECTED_BY_WORKLOAD"},
		{"from_id": "GHSA-0000-0000-0000", "to_id": "workload:target", "type": "AFFECTED_BY_WORKLOAD"},
	}
}

// TestExplainDependencyPathSuppressesAdvisoryTraversal pins the Go-side
// guard: even if a backend returns an advisory-routed path, the handler
// must not present it as a dependency explanation.
func TestExplainDependencyPathSuppressesAdvisoryTraversal(t *testing.T) {
	t.Parallel()

	handler := &Handler{
		Profile:   querycontract.ProfileLocalAuthoritative,
		PathProbe: &advisoryPathProbe{},
		Neo4j: graph.FakeGraphReaderWithSingle{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if strings.Contains(cypher, "shortestPath") {
					return map[string]any{"depth": 2, "ns": "backend-path", "rels": "backend-relationships"}, nil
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

	data := testutil.DecodeImpactEnvelopeData(t, rec)
	if path, ok := data["path"]; ok && path != nil {
		t.Fatalf("path routed through an advisory node must be suppressed, got %#v", path)
	}
	if source, _ := data["source"].(map[string]any); source["id"] != "workload:source" {
		t.Fatalf("source = %#v, want the resolved source", data["source"])
	}
}

// TestExplainDependencyPathAdvisoryHelpersClassifyNodesAndEdges pins
// both the negative advisory guards (CVE/GHSA prefixes and
// AFFECTED_BY_IMAGE edges) and the positive dependency path case so
// legitimate service dependency hops are never suppressed.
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
	if dependencyPathUsesExcludedEdge([]map[string]any{{"type": "DEPENDS_ON"}, {"type": "DEFINES"}}) {
		t.Fatal("DEPENDS_ON / DEFINES hops must be allowed")
	}
}
