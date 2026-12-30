// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package routes

import (
	"context"
	"testing"
)

// TestSelectRoutePrefersCanonicalWorkloadEndpoint pins #13600: a legacy
// un-scoped workload:<name> shadow endpoint beside the canonical
// workload:repository:<repo>:<name> endpoint for the same
// (repo_id, path) is a duplicate of one route, not ambiguity; the
// canonical endpoint (and its handler row) wins deterministically.
func TestSelectRoutePrefersCanonicalWorkloadEndpoint(t *testing.T) {
	rows := []map[string]any{
		{"endpoint_id": "endpoint:workload:checkout:/orders", "path": "/orders", "repo_id": "repository:r_1"},
		{"endpoint_id": "endpoint:workload:repository:repository:r_1:checkout:/orders", "path": "/orders", "repo_id": "repository:r_1", "handler_id": "h1", "handler_name": "place"},
	}
	route, status, ok := SelectRoute(rows)
	if !ok || status != "ok" {
		t.Fatalf("SelectRoute = ok=%v status=%q, want true/ok", ok, status)
	}
	if route.EndpointID != "endpoint:workload:repository:repository:r_1:checkout:/orders" {
		t.Fatalf("EndpointID = %q, want the canonical endpoint", route.EndpointID)
	}
	if route.HandlerID != "h1" {
		t.Fatalf("HandlerID = %q, want the canonical handler row", route.HandlerID)
	}
}

// TestSelectRouteTwoCanonicalEndpointsStayAmbiguous pins that the
// shadow preference never picks between two genuinely distinct
// canonical endpoints.
func TestSelectRouteTwoCanonicalEndpointsStayAmbiguous(t *testing.T) {
	rows := []map[string]any{
		{"endpoint_id": "endpoint:workload:repository:repository:r_1:checkout:/orders", "path": "/orders", "repo_id": "repository:r_1"},
		{"endpoint_id": "endpoint:workload:repository:repository:r_2:checkout:/orders", "path": "/orders", "repo_id": "repository:r_2"},
	}
	_, status, ok := SelectRoute(rows)
	if ok || status != "ambiguous" {
		t.Fatalf("SelectRoute = ok=%v status=%q, want false/ambiguous", ok, status)
	}
}

// TestSelectRouteCanonicalPlusUnrelatedEndpointStaysAmbiguous pins that
// an endpoint with no workload-shadow relation to the canonical one is
// a genuine collision, not a shadow to drop.
func TestSelectRouteCanonicalPlusUnrelatedEndpointStaysAmbiguous(t *testing.T) {
	rows := []map[string]any{
		{"endpoint_id": "endpoint:workload:repository:repository:r_1:checkout:/orders", "path": "/orders", "repo_id": "repository:r_1"},
		{"endpoint_id": "e-unrelated", "path": "/orders", "repo_id": "repository:r_1"},
	}
	_, status, ok := SelectRoute(rows)
	if ok || status != "ambiguous" {
		t.Fatalf("SelectRoute = ok=%v status=%q, want false/ambiguous", ok, status)
	}
}

// TestSelectRoutePrefersCanonicalHashedEndpointByWorkloadID pins #13600 on the
// real SHA-256 endpoint-id shape: production :Endpoint nodes have hashed ids
// (endpoint:<24-hex>) and carry workload_id, so the canonical repo-scoped twin
// wins deterministically over its pre-#5385 unscoped workload:<name> shadow.
func TestSelectRoutePrefersCanonicalHashedEndpointByWorkloadID(t *testing.T) {
	rows := []map[string]any{
		{"endpoint_id": "endpoint:111111111111111111111111", "workload_id": "workload:checkout", "path": "/orders", "repo_id": "repository:r_1", "handler_id": "h1", "handler_name": "place"},
		{"endpoint_id": "endpoint:222222222222222222222222", "workload_id": "workload:repository:r_1:checkout", "path": "/orders", "repo_id": "repository:r_1", "handler_id": "h1", "handler_name": "place"},
	}
	route, status, ok := SelectRoute(rows)
	if !ok || status != "ok" {
		t.Fatalf("SelectRoute = ok=%v status=%q, want true/ok", ok, status)
	}
	if route.EndpointID != "endpoint:222222222222222222222222" {
		t.Fatalf("EndpointID = %q, want canonical hashed endpoint", route.EndpointID)
	}
}

// TestSelectRouteDifferentLegacyWorkloadNameStaysAmbiguous pins that a legacy
// endpoint from a different workload name in the same repo is NOT treated as
// a shadow twin of the canonical workload.
func TestSelectRouteDifferentLegacyWorkloadNameStaysAmbiguous(t *testing.T) {
	rows := []map[string]any{
		{"endpoint_id": "endpoint:111111111111111111111111", "workload_id": "workload:worker", "path": "/health", "repo_id": "repository:r_1"},
		{"endpoint_id": "endpoint:222222222222222222222222", "workload_id": "workload:repository:r_1:checkout", "path": "/health", "repo_id": "repository:r_1"},
	}
	_, status, ok := SelectRoute(rows)
	if ok || status != "ambiguous" {
		t.Fatalf("SelectRoute = ok=%v status=%q, want false/ambiguous", ok, status)
	}
}

type fakeWorkloadGraph struct {
	rows []map[string]any
	err  error
}

func (f fakeWorkloadGraph) Run(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	return f.rows, f.err
}

func (f fakeWorkloadGraph) RunSingle(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
	return nil, nil
}

// TestEnrichEndpointWorkloadsAttachesUniqueAndDropsConflicting pins that
// EnrichEndpointWorkloads attaches unique workload_ids and leaves an endpoint
// with multiple distinct workloads unset so SelectRoute fails closed.
func TestEnrichEndpointWorkloadsAttachesUniqueAndDropsConflicting(t *testing.T) {
	input := []map[string]any{
		{"endpoint_id": "endpoint:1111", "path": "/orders", "repo_id": "repository:r_1"},
		{"endpoint_id": "endpoint:2222", "path": "/orders", "repo_id": "repository:r_1"},
	}
	if !HasMultipleEndpoints(input) {
		t.Fatal("HasMultipleEndpoints = false, want true")
	}
	graph := fakeWorkloadGraph{rows: []map[string]any{
		{"endpoint_id": "endpoint:1111", "endpoint_workload_id": "workload:checkout", "graph_workload_id": "workload:checkout"},
		{"endpoint_id": "endpoint:2222", "endpoint_workload_id": "", "graph_workload_id": "workload:repository:r_1:checkout"},
	}}
	enriched, err := EnrichEndpointWorkloads(context.Background(), graph, input)
	if err != nil {
		t.Fatalf("EnrichEndpointWorkloads error = %v", err)
	}
	route, status, ok := SelectRoute(enriched)
	if !ok || status != "ok" || route.EndpointID != "endpoint:2222" {
		t.Fatalf("SelectRoute(enriched) = (%q, %q, %v), want endpoint:2222/ok/true", route.EndpointID, status, ok)
	}

	// Conflicting workload_ids on one endpoint fail closed to ambiguous,
	// including when endpoint.workload_id disagrees with the exposing Workload.
	conflictGraph := fakeWorkloadGraph{rows: []map[string]any{
		{"endpoint_id": "endpoint:1111", "endpoint_workload_id": "workload:checkout", "graph_workload_id": "workload:other"},
		{"endpoint_id": "endpoint:2222", "endpoint_workload_id": "workload:repository:r_1:checkout", "graph_workload_id": "workload:repository:r_1:checkout"},
	}}
	enrichedConflict, err := EnrichEndpointWorkloads(context.Background(), conflictGraph, input)
	if err != nil {
		t.Fatalf("EnrichEndpointWorkloads conflict error = %v", err)
	}
	if _, status, ok := SelectRoute(enrichedConflict); ok || status != "ambiguous" {
		t.Fatalf("SelectRoute(conflict) = ok=%v status=%q, want false/ambiguous", ok, status)
	}
}

// TestSelectRouteFallbackRefusesDistinctWorkloadsAndHandlerLoss pins that:
//  1. Without workload_id, synthetic endpoint_ids from distinct workloads never collapse.
//  2. Malformed endpoint_ids whose parsed workload name starts with '/' or whose repo
//     prefix disagrees with canonical.RepoID never collapse.
//  3. When a canonical endpoint has no handler while its legacy shadow carries one,
//     SelectRoute refuses to drop the legacy handler silently and stays ambiguous.
func TestSelectRouteFallbackRefusesDistinctWorkloadsAndHandlerLoss(t *testing.T) {
	t.Parallel()

	distinctFallback := []map[string]any{
		{"endpoint_id": "endpoint:workload:worker:/orders", "path": "/orders", "repo_id": "repository:r_1"},
		{"endpoint_id": "endpoint:workload:repository:r_1:checkout:/orders", "path": "/orders", "repo_id": "repository:r_1"},
	}
	if _, status, ok := SelectRoute(distinctFallback); ok || status != "ambiguous" {
		t.Fatalf("SelectRoute(distinctFallback) = ok=%v status=%q, want false/ambiguous", ok, status)
	}

	pathAsWorkloadName := []map[string]any{
		{"endpoint_id": "endpoint:workload:/orders", "path": "/orders", "repo_id": "repository:r_1"},
		{"endpoint_id": "endpoint:workload:repository:r_1:checkout:/orders", "path": "/orders", "repo_id": "repository:r_1"},
	}
	if _, status, ok := SelectRoute(pathAsWorkloadName); ok || status != "ambiguous" {
		t.Fatalf("SelectRoute(pathAsWorkloadName) = ok=%v status=%q, want false/ambiguous", ok, status)
	}

	crossRepoMismatch := []map[string]any{
		{"endpoint_id": "endpoint:workload:checkout:/orders", "path": "/orders", "repo_id": "repository:r_other"},
		{"endpoint_id": "endpoint:workload:repository:r_1:checkout:/orders", "path": "/orders", "repo_id": "repository:r_other"},
	}
	if _, status, ok := SelectRoute(crossRepoMismatch); ok || status != "ambiguous" {
		t.Fatalf("SelectRoute(crossRepoMismatch) = ok=%v status=%q, want false/ambiguous", ok, status)
	}

	syntheticVsPopulatedWorkload := []map[string]any{
		{"endpoint_id": "endpoint:workload:checkout:/orders", "workload_id": "workload:worker", "path": "/orders", "repo_id": "repository:r_1"},
		{"endpoint_id": "endpoint:workload:repository:r_1:checkout:/orders", "path": "/orders", "repo_id": "repository:r_1"},
	}
	if _, status, ok := SelectRoute(syntheticVsPopulatedWorkload); ok || status != "ambiguous" {
		t.Fatalf("SelectRoute(syntheticVsPopulatedWorkload) = ok=%v status=%q, want false/ambiguous", ok, status)
	}

	legacyHasHandler := []map[string]any{
		{
			"endpoint_id": "endpoint:1111", "workload_id": "workload:checkout",
			"path": "/orders", "repo_id": "repository:r_1", "handler_id": "fn-1",
		},
		{
			"endpoint_id": "endpoint:2222", "workload_id": "workload:repository:r_1:checkout",
			"path": "/orders", "repo_id": "repository:r_1", "handler_id": "",
		},
	}
	if _, status, ok := SelectRoute(legacyHasHandler); ok || status != "ambiguous" {
		t.Fatalf("SelectRoute(legacyHasHandler) = ok=%v status=%q, want false/ambiguous", ok, status)
	}
}
