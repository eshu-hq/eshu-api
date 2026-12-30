// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHandleRouteToCallerUnsupportedNamesMissingEdge pins #13600: the
// unsupported (no HANDLES_ROUTE edge) answer names the cause
// machine-readably and cites the endpoint framework, instead of an
// opaque handler: null.
func TestHandleRouteToCallerUnsupportedNamesMissingEdge(t *testing.T) {
	t.Parallel()

	handler := &CodeHandler{
		Neo4j: fakeGraphReader{
			run: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
				if isRouteToCallerEndpointQuery(cypher) {
					return []map[string]any{{
						"endpoint_id":        "endpoint-1",
						"path":               "/dynamic",
						"repo_id":            "repo-payments",
						"endpoint_framework": "spring",
					}}, nil
				}
				return nil, nil
			},
		},
		Profile: ProfileProduction,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/routes/callers",
		bytes.NewBufferString(`{"repo_id":"repo-payments","method":"GET","path":"/dynamic"}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	if got, want := resp["status"], "unsupported"; got != want {
		t.Fatalf("resp[status] = %#v, want %#v", got, want)
	}
	if resp["handler"] != nil {
		t.Fatalf("resp[handler] = %#v, want nil", resp["handler"])
	}
	if got, want := resp["reason"], "handles_route_edge_missing"; got != want {
		t.Fatalf("resp[reason] = %#v, want %#v", got, want)
	}
	omissions, ok := resp["omissions"].([]any)
	if !ok || len(omissions) != 1 {
		t.Fatalf("resp[omissions] = %#v, want one entry", resp["omissions"])
	}
	first, _ := omissions[0].(map[string]any)
	if first["code"] != "handles_route_edge_missing" {
		t.Fatalf("omissions[0].code = %#v, want handles_route_edge_missing", first["code"])
	}
	frameworks, _ := first["source_frameworks"].([]any)
	if len(frameworks) != 1 || frameworks[0] != "spring" {
		t.Fatalf("omissions[0].source_frameworks = %#v, want [spring]", first["source_frameworks"])
	}
	detail, _ := first["detail"].(string)
	if !strings.Contains(detail, "HANDLES_ROUTE") {
		t.Fatalf("omissions[0].detail = %q, want it to name the missing edge", detail)
	}
}

// TestHandleRouteToCallerResolvesHashedLegacyWorkloadShadow pins #13600 on the
// production SHA-256 endpoint-id shape: two :Endpoint nodes for the same
// (repo_id, path) — one legacy workload:<name> and one canonical
// workload:repository:<repo>:<name> — enrich their workload_id on multi-endpoint
// ambiguity and resolve deterministically to the canonical endpoint instead of
// returning 409.
func TestHandleRouteToCallerResolvesHashedLegacyWorkloadShadow(t *testing.T) {
	t.Parallel()

	const (
		repoID      = "repository:r_2004712f"
		legacyEID   = "endpoint:111111111111111111111111"
		canonicalID = "endpoint:222222222222222222222222"
	)

	handler := &CodeHandler{
		Neo4j: fakeGraphReader{
			runSingle: func(_ context.Context, cypher string, _ map[string]any) (map[string]any, error) {
				if isRouteToCallerLabelResolveQuery(cypher) {
					return map[string]any{"label": "Function"}, nil
				}
				return nil, nil
			},
			run: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
				switch {
				case isRouteToCallerEndpointQuery(cypher):
					return []map[string]any{
						{"endpoint_id": legacyEID, "path": "/orders", "repo_id": repoID, "endpoint_framework": "fastapi"},
						{"endpoint_id": canonicalID, "path": "/orders", "repo_id": repoID, "endpoint_framework": "fastapi"},
					}, nil
				case isRouteToCallerHandlerQuery(cypher):
					return []map[string]any{
						{"endpoint_id": legacyEID, "http_method": "GET", "route_framework": "fastapi", "handler_id": "fn-1", "handler_name": "listOrders"},
						{"endpoint_id": canonicalID, "http_method": "GET", "route_framework": "fastapi", "handler_id": "fn-1", "handler_name": "listOrders"},
					}, nil
				case strings.Contains(cypher, "endpoint.workload_id"):
					return []map[string]any{
						{"endpoint_id": legacyEID, "endpoint_workload_id": "workload:checkout", "graph_workload_id": ""},
						{"endpoint_id": canonicalID, "endpoint_workload_id": "", "graph_workload_id": "workload:" + repoID + ":checkout"},
					}, nil
				default:
					return nil, nil
				}
			},
		},
		Profile: ProfileProduction,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/routes/callers",
		bytes.NewBufferString(`{"repo_id":"`+repoID+`","method":"GET","path":"/orders"}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	routeObj, _ := resp["route"].(map[string]any)
	if got := routeObj["endpoint_id"]; got != canonicalID {
		t.Fatalf("route.endpoint_id = %#v, want canonical %q", got, canonicalID)
	}
	handlerObj, _ := resp["handler"].(map[string]any)
	if got := handlerObj["entity_id"]; got != "fn-1" {
		t.Fatalf("handler.entity_id = %#v, want fn-1", got)
	}
}

// TestHandleRouteToCallerDifferentWorkloadLegacyStaysConflict pins that a
// legacy endpoint belonging to a different workload name never collapses onto
// a canonical endpoint of another workload in the same repository.
func TestHandleRouteToCallerDifferentWorkloadLegacyStaysConflict(t *testing.T) {
	t.Parallel()

	const (
		repoID      = "repository:r_2004712f"
		legacyEID   = "endpoint:111111111111111111111111"
		canonicalID = "endpoint:222222222222222222222222"
	)

	handler := &CodeHandler{
		Neo4j: fakeGraphReader{
			run: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
				switch {
				case isRouteToCallerEndpointQuery(cypher):
					return []map[string]any{
						{"endpoint_id": legacyEID, "path": "/health", "repo_id": repoID},
						{"endpoint_id": canonicalID, "path": "/health", "repo_id": repoID},
					}, nil
				case strings.Contains(cypher, "endpoint.workload_id"):
					return []map[string]any{
						{"endpoint_id": legacyEID, "endpoint_workload_id": "workload:worker", "graph_workload_id": ""},
						{"endpoint_id": canonicalID, "endpoint_workload_id": "", "graph_workload_id": "workload:" + repoID + ":checkout"},
					}, nil
				default:
					return nil, nil
				}
			},
		},
		Profile: ProfileProduction,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/routes/callers",
		bytes.NewBufferString(`{"repo_id":"`+repoID+`","path":"/health"}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusConflict; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
}
