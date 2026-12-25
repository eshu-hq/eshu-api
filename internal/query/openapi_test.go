// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-api/openapi"
)

func TestServeOpenAPI(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/v0/openapi.json", nil)
	w := httptest.NewRecorder()

	ServeOpenAPI(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}

	contentType := w.Header().Get("Content-Type")
	if contentType != "application/json; charset=utf-8" {
		t.Errorf("expected Content-Type application/json; charset=utf-8, got %s", contentType)
	}

	// Verify it's valid JSON
	var spec map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &spec); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	// Verify required OpenAPI fields
	if spec["openapi"] != "3.0.3" {
		t.Errorf("expected openapi version 3.0.3, got %v", spec["openapi"])
	}

	info, ok := spec["info"].(map[string]interface{})
	if !ok {
		t.Fatal("info field missing or invalid")
	}

	if info["title"] != "Eshu API" {
		t.Errorf("unexpected title: %v", info["title"])
	}
	if got, want := info["version"], openapi.SpecVersion; got != want {
		t.Fatalf("expected info.version %v, got %v", want, got)
	}

	paths, ok := spec["paths"].(map[string]interface{})
	if !ok {
		t.Fatal("paths field missing or invalid")
	}

	// Verify some key endpoints exist
	expectedPaths := []string{
		"/api/v0/repositories",
		"/api/v0/repositories/by-language",
		"/api/v0/repositories/language-inventory",
		"/api/v0/repositories/{repo_id}/context",
		"/api/v0/entities/resolve",
		"/api/v0/evidence/relationships/{resolved_id}",
		"/api/v0/documentation/findings",
		"/api/v0/documentation/findings/{finding_id}/evidence-packet",
		"/api/v0/documentation/evidence-packets/{packet_id}/freshness",
		"/api/v0/package-registry/packages",
		"/api/v0/package-registry/versions",
		"/api/v0/package-registry/dependencies",
		"/api/v0/code/search",
		"/api/v0/code/bundles",
		"/api/v0/code/dead-code/investigate",
		"/api/v0/code/call-chain",
		"/api/v0/code/language-query",
		"/api/v0/content/files/read",
		"/api/v0/infra/resources/search",
		"/api/v0/iac/dead",
		"/api/v0/iac/unmanaged-resources",
		"/api/v0/iac/terraform-import-plan/candidates",
		"/api/v0/replatforming/plans",
		"/api/v0/impact/trace-deployment-chain",
		"/api/v0/impact/blast-radius",
		"/api/v0/impact/change-surface/investigate",
		"/api/v0/status/pipeline",
		"/api/v0/compare/environments",
		"/api/v0/ask",
		"/api/v0/openapi.json",
	}

	for _, path := range expectedPaths {
		if _, exists := paths[path]; !exists {
			t.Errorf("expected path %s not found in spec", path)
		}
	}

	// Verify components section exists
	components, ok := spec["components"].(map[string]interface{})
	if !ok {
		t.Fatal("components field missing or invalid")
	}

	schemas, ok := components["schemas"].(map[string]interface{})
	if !ok {
		t.Fatal("components.schemas missing or invalid")
	}

	// Verify some key schemas
	expectedSchemas := []string{"Repository", "EntityRef", "ErrorResponse", "Relationship"}
	for _, schema := range expectedSchemas {
		if _, exists := schemas[schema]; !exists {
			t.Errorf("expected schema %s not found", schema)
		}
	}

	repositoryContextPath := testutil.MustMapField(t, paths, "/api/v0/repositories/{repo_id}/context")
	repositoryContextGet := testutil.MustMapField(t, repositoryContextPath, "get")
	repositoryContextResponses := testutil.MustMapField(t, repositoryContextGet, "responses")
	repositoryContextOK := testutil.MustMapField(t, repositoryContextResponses, "200")
	repositoryContextContent := testutil.MustMapField(t, testutil.MustMapField(t, repositoryContextOK, "content"), "application/json")
	repositoryContextSchema := testutil.MustMapField(t, testutil.MustMapField(t, repositoryContextContent, "schema"), "properties")
	for _, field := range []string{
		"relationships",
		"relationship_overview",
		"api_surface",
		"consumers",
	} {
		if _, ok := repositoryContextSchema[field]; !ok {
			t.Fatalf("repositories/{repo_id}/context response schema missing %s", field)
		}
	}
}

func TestOpenAPIAskSSEDescribesValidatedTokenEvents(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/v0/openapi.json", nil)
	w := httptest.NewRecorder()

	ServeOpenAPI(w, req)

	var spec map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &spec); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	paths := testutil.MustMapField(t, spec, "paths")
	askPath := testutil.MustMapField(t, paths, "/api/v0/ask")
	askPost := testutil.MustMapField(t, askPath, "post")
	responses := testutil.MustMapField(t, askPost, "responses")
	okResponse := testutil.MustMapField(t, responses, "200")

	responseDescription, ok := okResponse["description"].(string)
	if !ok {
		t.Fatal("ask 200 response description missing or not a string")
	}
	assertAskSSEValidatedTokenDescription(t, responseDescription)

	content := testutil.MustMapField(t, okResponse, "content")
	eventStream := testutil.MustMapField(t, content, "text/event-stream")
	eventStreamSchema := testutil.MustMapField(t, eventStream, "schema")
	eventStreamDescription, ok := eventStreamSchema["description"].(string)
	if !ok {
		t.Fatal("ask SSE schema description missing or not a string")
	}
	assertAskSSEValidatedTokenDescription(t, eventStreamDescription)
}

func TestOpenAPIAskDescribesRuntimeAnswerGuardrails(t *testing.T) {
	var spec map[string]any
	if err := json.Unmarshal([]byte(OpenAPISpec()), &spec); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	paths := testutil.MustMapField(t, spec, "paths")
	askPath := testutil.MustMapField(t, paths, "/api/v0/ask")
	askPost := testutil.MustMapField(t, askPath, "post")
	responses := testutil.MustMapField(t, askPost, "responses")
	okResponse := testutil.MustMapField(t, responses, "200")
	responseDescription, ok := okResponse["description"].(string)
	if !ok {
		t.Fatal("ask 200 response description missing or not a string")
	}
	for _, required := range []string{
		"runtime citation-coverage and publish-safety guardrails",
		"suppress those fields",
		"partial=true",
	} {
		if !strings.Contains(responseDescription, required) {
			t.Fatalf("ask 200 response description missing %q: %s", required, responseDescription)
		}
	}
}

func assertAskSSEValidatedTokenDescription(t *testing.T, description string) {
	t.Helper()
	for _, forbidden := range []string{
		"per-provider-token",
		"provider text-token delta carrying assistant prose",
	} {
		if strings.Contains(description, forbidden) {
			t.Fatalf("Ask SSE OpenAPI description still contains stale provider-token wording %q: %s", forbidden, description)
		}
	}
	for _, required := range []string{
		"validated narration prose",
		"Raw provider text-token deltas are never emitted",
	} {
		if !strings.Contains(description, required) {
			t.Fatalf("Ask SSE OpenAPI description missing %q: %s", required, description)
		}
	}
}

func TestAPIRouter_OpenAPIEndpoint(t *testing.T) {
	router := &APIRouter{}
	mux := http.NewServeMux()
	router.Mount(mux)

	req := httptest.NewRequest("GET", "/api/v0/openapi.json", nil)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}

	var spec map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &spec); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	if spec["openapi"] != "3.0.3" {
		t.Errorf("expected openapi version 3.0.3, got %v", spec["openapi"])
	}
}

func TestAPIRouter_OpenAPIDocumentationEndpoints(t *testing.T) {
	router := &APIRouter{}
	mux := http.NewServeMux()
	router.Mount(mux)

	tests := []struct {
		name     string
		path     string
		contains []string
	}{
		{
			name: "swagger ui",
			path: "/api/v0/docs",
			contains: []string{
				"Swagger UI",
				"/api/v0/openapi.json",
				"swagger-ui",
			},
		},
		{
			name: "redoc",
			path: "/api/v0/redoc",
			contains: []string{
				"ReDoc",
				"/api/v0/openapi.json",
				"redoc",
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			w := httptest.NewRecorder()

			mux.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want %d", tt.path, w.Code, http.StatusOK)
			}
			if got, want := w.Header().Get("Content-Type"), "text/html; charset=utf-8"; got != want {
				t.Fatalf("GET %s Content-Type = %q, want %q", tt.path, got, want)
			}
			body := w.Body.String()
			for _, want := range tt.contains {
				if !strings.Contains(body, want) {
					t.Fatalf("GET %s body missing %q", tt.path, want)
				}
			}
		})
	}
}
