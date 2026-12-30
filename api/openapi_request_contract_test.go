// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	clisupport "github.com/eshu-hq/eshu-api/internal/cli/support"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-api/internal/query/contentread"
	"github.com/eshu-hq/eshu-api/internal/query/freshness"
	"github.com/eshu-hq/eshu-api/internal/query/manifest"
	"github.com/eshu-hq/eshu-api/internal/query/package/registry"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/openapi"
)

// OpenAPI-vs-handler request contract (eshu-hq/eshu#13598). The test
// parses the in-process openapi.Spec() document, extracts the declared
// request constraints for the nine operations below, and drives the
// real mounted handlers with boundary inputs derived from those
// constraints. Every case pins an explicit wantStatus: a request the
// spec declares invalid must answer exactly 400, and a minimally valid
// request must answer the exact status the mounted handler produces
// against the nil/fake backends here (200, the relationships
// entity-not-found 404, 501, or 503). No case accepts 500, and no
// valid case may pass on a generic unmounted-route 404: the mux mounts
// every handler under test, so a 404 is only ever the relationships
// handler's own not-found answer. Sections 5-9 live in
// openapi_request_contract_cases_test.go.

type contractFakeGraph struct{}

func (contractFakeGraph) Run(context.Context, string, map[string]any) ([]map[string]any, error) {
	return nil, nil
}

func (contractFakeGraph) RunSingle(context.Context, string, map[string]any) (map[string]any, error) {
	return nil, nil
}

func contractDoc(t *testing.T) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(openapi.Spec()), &doc); err != nil {
		t.Fatalf("openapi.Spec() is not valid JSON: %v", err)
	}
	return doc
}

func contractOp(t *testing.T, doc map[string]any, method, path string) map[string]any {
	t.Helper()
	paths, _ := doc["paths"].(map[string]any)
	item, _ := paths[path].(map[string]any)
	op, _ := item[method].(map[string]any)
	if op == nil {
		t.Fatalf("spec lacks %s %s", strings.ToUpper(method), path)
	}
	return op
}

func contractQueryParam(t *testing.T, op map[string]any, name string) map[string]any {
	t.Helper()
	params, _ := op["parameters"].([]any)
	for _, raw := range params {
		param, _ := raw.(map[string]any)
		if param["name"] == name && param["in"] == "query" {
			return param
		}
	}
	t.Fatalf("spec operation lacks query parameter %q", name)
	return nil
}

func contractBodySchema(t *testing.T, op map[string]any) map[string]any {
	t.Helper()
	body, _ := op["requestBody"].(map[string]any)
	content, _ := body["content"].(map[string]any)
	jsonContent, _ := content["application/json"].(map[string]any)
	schema, _ := jsonContent["schema"].(map[string]any)
	if schema == nil {
		t.Fatal("spec operation lacks application/json requestBody schema")
	}
	return schema
}

func contractProp(t *testing.T, schema map[string]any, name string) map[string]any {
	t.Helper()
	props, _ := schema["properties"].(map[string]any)
	prop, _ := props[name].(map[string]any)
	if prop == nil {
		t.Fatalf("spec schema lacks property %q", name)
	}
	return prop
}

func contractStringList(raw any) []string {
	items, _ := raw.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func contractSameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := map[string]bool{}
	for _, s := range got {
		seen[s] = true
	}
	for _, s := range want {
		if !seen[s] {
			return false
		}
	}
	return true
}

// contractQueryConstraints decodes x-query-parameter-constraints: a list
// of objects with kind any_of|exactly_one_of|all_or_none (parameters [])
// or kind requires (parameter plus requires_any_of []).
func contractQueryConstraints(t *testing.T, op map[string]any) []map[string]any {
	t.Helper()
	raw, ok := op["x-query-parameter-constraints"].([]any)
	if !ok || len(raw) == 0 {
		t.Fatalf("spec operation lacks x-query-parameter-constraints: %v", op["x-query-parameter-constraints"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		constraint, _ := item.(map[string]any)
		out = append(out, constraint)
	}
	return out
}

func contractHasConstraint(constraints []map[string]any, kind string, params []string) bool {
	for _, c := range constraints {
		if c["kind"] == kind && contractSameStrings(contractStringList(c["parameters"]), params) {
			return true
		}
	}
	return false
}

func contractHasRequires(constraints []map[string]any, param string, anyOf []string) bool {
	for _, c := range constraints {
		if c["kind"] == "requires" && c["parameter"] == param &&
			contractSameStrings(contractStringList(c["requires_any_of"]), anyOf) {
			return true
		}
	}
	return false
}

func contractCombos(schema map[string]any, key string) [][]string {
	raw, _ := schema[key].([]any)
	out := make([][]string, 0, len(raw))
	for _, item := range raw {
		combo, _ := item.(map[string]any)
		out = append(out, contractStringList(combo["required"]))
	}
	return out
}

func contractHasCombo(combos [][]string, want []string) bool {
	for _, combo := range combos {
		if contractSameStrings(combo, want) {
			return true
		}
	}
	return false
}

func contractNum(t *testing.T, schema map[string]any, key string) float64 {
	t.Helper()
	value, ok := schema[key].(float64)
	if !ok {
		t.Fatalf("spec schema %q = %v, want a number", key, schema[key])
	}
	return value
}

func contractMux() *http.ServeMux {
	mux := http.NewServeMux()
	(&freshness.Handler{}).Mount(mux)
	(&registry.Handler{Neo4j: contractFakeGraph{}}).Mount(mux)
	(&manifest.Handler{}).Mount(mux)
	(&codequery.CodeHandler{Profile: querycontract.ProfileLocalFullStack}).Mount(mux)
	(&contentread.ContentHandler{}).Mount(mux)
	(&clisupport.Handlers{}).Mount(mux)
	return mux
}

type contractCase struct {
	name       string
	method     string
	target     string
	body       string
	wantStatus int
}

func contractRunCases(t *testing.T, mux http.Handler, cases []contractCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
			if tc.method == http.MethodPost {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestOpenAPIRequestContract13598(t *testing.T) {
	t.Parallel()
	doc := contractDoc(t)
	mux := contractMux()

	// 1. GET /freshness/changed-since
	op := contractOp(t, doc, "get", "/api/v0/freshness/changed-since")
	constraints := contractQueryConstraints(t, op)
	if !contractHasConstraint(constraints, "exactly_one_of", []string{"scope_id", "repository"}) {
		t.Errorf("changed-since constraints = %v, want exactly_one_of scope_id|repository", constraints)
	}
	if !contractHasConstraint(constraints, "any_of", []string{"since_generation_id", "since_observed_at"}) {
		t.Errorf("changed-since constraints = %v, want any_of since_generation_id|since_observed_at", constraints)
	}
	if desc, _ := op["description"].(string); !strings.Contains(desc, "mutually exclusive") {
		t.Errorf("changed-since description must state scope selectors are mutually exclusive")
	}
	contractRunCases(t, mux, []contractCase{
		{"changed-since missing all", http.MethodGet, "/api/v0/freshness/changed-since", "", http.StatusBadRequest},
		{"changed-since scope without since", http.MethodGet, "/api/v0/freshness/changed-since?scope_id=s1", "", http.StatusBadRequest},
		{"changed-since both scope selectors", http.MethodGet, "/api/v0/freshness/changed-since?scope_id=s1&repository=r1&since_generation_id=g1", "", http.StatusBadRequest},
		{"changed-since since without scope selector", http.MethodGet, "/api/v0/freshness/changed-since?since_generation_id=g1", "", http.StatusBadRequest},
		{"changed-since scope and generation", http.MethodGet, "/api/v0/freshness/changed-since?scope_id=s1&since_generation_id=g1", "", http.StatusServiceUnavailable},
		{"changed-since repository and observed_at", http.MethodGet, "/api/v0/freshness/changed-since?repository=r1&since_observed_at=2026-01-01T00:00:00Z", "", http.StatusServiceUnavailable},
		{"changed-since both since references", http.MethodGet, "/api/v0/freshness/changed-since?scope_id=s1&since_generation_id=g1&since_observed_at=2026-01-01T00:00:00Z", "", http.StatusServiceUnavailable},
	})

	// 2. GET /package-registry/packages
	op = contractOp(t, doc, "get", "/api/v0/package-registry/packages")
	constraints = contractQueryConstraints(t, op)
	if !contractHasConstraint(constraints, "any_of", []string{"package_id", "ecosystem"}) {
		t.Errorf("packages constraints = %v, want any_of package_id|ecosystem", constraints)
	}
	if !contractHasRequires(constraints, "name", []string{"package_id", "ecosystem"}) {
		t.Errorf("packages constraints = %v, want name requires package_id|ecosystem", constraints)
	}
	limit := contractQueryParam(t, op, "limit")
	if limit["required"] != true {
		t.Errorf("packages limit required = %v, want true", limit["required"])
	}
	limitSchema, _ := limit["schema"].(map[string]any)
	if contractNum(t, limitSchema, "minimum") != 1 || contractNum(t, limitSchema, "maximum") != 200 {
		t.Errorf("packages limit schema = %v, want minimum 1 maximum 200", limitSchema)
	}
	contractRunCases(t, mux, []contractCase{
		{"packages missing selector", http.MethodGet, "/api/v0/package-registry/packages?limit=5", "", http.StatusBadRequest},
		{"packages name without anchor", http.MethodGet, "/api/v0/package-registry/packages?name=left-pad&limit=5", "", http.StatusBadRequest},
		{"packages missing limit", http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm", "", http.StatusBadRequest},
		{"packages limit zero", http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm&limit=0", "", http.StatusBadRequest},
		{"packages limit over maximum", http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm&limit=201", "", http.StatusBadRequest},
		{"packages ecosystem browse", http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm&limit=5", "", http.StatusOK},
		{"packages name with package_id", http.MethodGet, "/api/v0/package-registry/packages?package_id=p1&name=left-pad&limit=5", "", http.StatusOK},
		{"packages package_id alone", http.MethodGet, "/api/v0/package-registry/packages?package_id=p1&limit=5", "", http.StatusOK},
		{"packages ecosystem and name", http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm&name=left-pad&limit=5", "", http.StatusOK},
	})

	// 3. GET /package-registry/correlations
	op = contractOp(t, doc, "get", "/api/v0/package-registry/correlations")
	constraints = contractQueryConstraints(t, op)
	if !contractHasConstraint(constraints, "any_of", []string{"package_id", "repository_id"}) {
		t.Errorf("correlations constraints = %v, want any_of package_id|repository_id", constraints)
	}
	if contractQueryParam(t, op, "limit")["required"] != true {
		t.Errorf("correlations limit must be required")
	}
	contractRunCases(t, mux, []contractCase{
		{"correlations missing anchor", http.MethodGet, "/api/v0/package-registry/correlations?limit=5", "", http.StatusBadRequest},
		{"correlations missing limit", http.MethodGet, "/api/v0/package-registry/correlations?package_id=p1", "", http.StatusBadRequest},
		{"correlations package anchor", http.MethodGet, "/api/v0/package-registry/correlations?package_id=p1&limit=5", "", http.StatusServiceUnavailable},
	})

	// 4. GET /repository/manifest-dependencies
	op = contractOp(t, doc, "get", "/api/v0/repository/manifest-dependencies")
	if contractQueryParam(t, op, "repository_id")["required"] != true {
		t.Errorf("manifest-dependencies repository_id must be required:true")
	}
	constraints = contractQueryConstraints(t, op)
	if !contractHasConstraint(constraints, "all_or_none", []string{"after_observed_at", "after_fact_id"}) {
		t.Errorf("manifest-dependencies constraints = %v, want all_or_none cursor pair", constraints)
	}
	contractRunCases(t, mux, []contractCase{
		{"manifest missing repository_id", http.MethodGet, "/api/v0/repository/manifest-dependencies", "", http.StatusBadRequest},
		{"manifest half cursor fact only", http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1&after_fact_id=f1", "", http.StatusBadRequest},
		{"manifest half cursor observed only", http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1&after_observed_at=2026-01-01T00:00:00Z", "", http.StatusBadRequest},
		{"manifest repository only", http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1", "", http.StatusServiceUnavailable},
		{"manifest full cursor pair", http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1&after_observed_at=2026-01-01T00:00:00Z&after_fact_id=f1", "", http.StatusServiceUnavailable},
	})

	// Sections 5-9 (body-schema operations) live in
	// openapi_request_contract_cases_test.go.
	contractCheckSymbolsSearch(t, doc, mux)
	contractCheckRelationships(t, doc, mux)
	contractCheckPHPConfig(t, doc, mux)
	contractCheckDivergence(t, doc, mux)
	contractCheckScore(t, doc, mux)
}
