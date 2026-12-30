// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"fmt"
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
// constraints. A request the spec declares invalid must answer 400 and
// a minimally valid request must not answer 400 (it may answer 404,
// 501, or 503 against the nil/fake backends mounted here, because
// validation runs before any backend read).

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
	name    string
	method  string
	target  string
	body    string
	want400 bool
	want200 bool
}

func contractRunCases(t *testing.T, mux http.Handler, cases []contractCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var body *strings.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			} else {
				body = strings.NewReader("")
			}
			req := httptest.NewRequest(tc.method, tc.target, body)
			if tc.method == http.MethodPost {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			switch {
			case tc.want200 && rec.Code != http.StatusOK:
				t.Errorf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
			case tc.want400 && rec.Code != http.StatusBadRequest:
				t.Errorf("status = %d, want 400 for a spec-invalid request (body %s)", rec.Code, rec.Body.String())
			case !tc.want400 && !tc.want200 && rec.Code == http.StatusBadRequest:
				t.Errorf("status = 400, want non-400 for a spec-valid request (body %s)", rec.Body.String())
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
		{"changed-since missing all", http.MethodGet, "/api/v0/freshness/changed-since", "", true, false},
		{"changed-since scope without since", http.MethodGet, "/api/v0/freshness/changed-since?scope_id=s1", "", true, false},
		{"changed-since both scope selectors", http.MethodGet, "/api/v0/freshness/changed-since?scope_id=s1&repository=r1&since_generation_id=g1", "", true, false},
		{"changed-since scope and generation", http.MethodGet, "/api/v0/freshness/changed-since?scope_id=s1&since_generation_id=g1", "", false, false},
		{"changed-since repository and observed_at", http.MethodGet, "/api/v0/freshness/changed-since?repository=r1&since_observed_at=2026-01-01T00:00:00Z", "", false, false},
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
		{"packages missing selector", http.MethodGet, "/api/v0/package-registry/packages?limit=5", "", true, false},
		{"packages name without anchor", http.MethodGet, "/api/v0/package-registry/packages?name=left-pad&limit=5", "", true, false},
		{"packages missing limit", http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm", "", true, false},
		{"packages ecosystem browse", http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm&limit=5", "", false, false},
		{"packages name with package_id", http.MethodGet, "/api/v0/package-registry/packages?package_id=p1&name=left-pad&limit=5", "", false, false},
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
		{"correlations missing anchor", http.MethodGet, "/api/v0/package-registry/correlations?limit=5", "", true, false},
		{"correlations package anchor", http.MethodGet, "/api/v0/package-registry/correlations?package_id=p1&limit=5", "", false, false},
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
		{"manifest missing repository_id", http.MethodGet, "/api/v0/repository/manifest-dependencies", "", true, false},
		{"manifest half cursor", http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1&after_fact_id=f1", "", true, false},
		{"manifest repository only", http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1", "", false, false},
	})

	// 5. POST /code/symbols/search
	op = contractOp(t, doc, "post", "/api/v0/code/symbols/search")
	schema := contractBodySchema(t, op)
	if schema["additionalProperties"] != false {
		t.Errorf("symbols/search additionalProperties = %v, want false", schema["additionalProperties"])
	}
	combos := contractCombos(schema, "anyOf")
	if !contractHasCombo(combos, []string{"symbol"}) || !contractHasCombo(combos, []string{"query"}) {
		t.Errorf("symbols/search anyOf = %v, want symbol|query", combos)
	}
	for _, field := range []string{"symbol", "query"} {
		if contractNum(t, contractProp(t, schema, field), "minLength") != 1 {
			t.Errorf("symbols/search %s must declare minLength 1", field)
		}
	}
	contractRunCases(t, mux, []contractCase{
		{"symbols empty object", http.MethodPost, "/api/v0/code/symbols/search", `{}`, true, false},
		{"symbols empty symbol", http.MethodPost, "/api/v0/code/symbols/search", `{"symbol":""}`, true, false},
		{"symbols empty query", http.MethodPost, "/api/v0/code/symbols/search", `{"query":""}`, true, false},
		{"symbols query alias", http.MethodPost, "/api/v0/code/symbols/search", `{"query":"Foo"}`, false, false},
		{"symbols symbol", http.MethodPost, "/api/v0/code/symbols/search", `{"symbol":"Foo"}`, false, false},
	})

	// 6. POST /code/relationships
	op = contractOp(t, doc, "post", "/api/v0/code/relationships")
	schema = contractBodySchema(t, op)
	if schema["additionalProperties"] != false {
		t.Errorf("relationships additionalProperties = %v, want false", schema["additionalProperties"])
	}
	combos = contractCombos(schema, "anyOf")
	if !contractHasCombo(combos, []string{"entity_id"}) || !contractHasCombo(combos, []string{"name"}) {
		t.Errorf("relationships anyOf = %v, want entity_id|name", combos)
	}
	for _, field := range []string{"entity_id", "name"} {
		if contractNum(t, contractProp(t, schema, field), "minLength") != 1 {
			t.Errorf("relationships %s must declare minLength 1", field)
		}
	}
	entityDesc, _ := contractProp(t, schema, "entity_id")["description"].(string)
	opDesc, _ := op["description"].(string)
	if !strings.Contains(entityDesc+opDesc, "takes precedence") {
		t.Errorf("relationships must document entity_id precedence over name")
	}
	contractRunCases(t, mux, []contractCase{
		{"relationships empty object", http.MethodPost, "/api/v0/code/relationships", `{}`, true, false},
		{"relationships empty entity_id", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":""}`, true, false},
		{"relationships whitespace entity_id", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":"   "}`, true, false},
		{"relationships empty name", http.MethodPost, "/api/v0/code/relationships", `{"name":""}`, true, false},
		{"relationships entity_id", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":"e1"}`, false, false},
		{"relationships entity_id precedence", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":"e1","name":"Foo"}`, false, false},
	})

	// 7. POST /content/php-config/search
	op = contractOp(t, doc, "post", "/api/v0/content/php-config/search")
	schema = contractBodySchema(t, op)
	if schema["additionalProperties"] != false {
		t.Errorf("php-config additionalProperties = %v, want false", schema["additionalProperties"])
	}
	combos = contractCombos(schema, "oneOf")
	if !contractHasCombo(combos, []string{"directive"}) || !contractHasCombo(combos, []string{"mode"}) {
		t.Errorf("php-config oneOf = %v, want directive|mode", combos)
	}
	directive := contractProp(t, schema, "directive")
	if contractNum(t, directive, "minLength") != 1 || contractNum(t, directive, "maxLength") != 128 {
		t.Errorf("php-config directive = %v, want minLength 1 maxLength 128", directive)
	}
	if modes := contractStringList(contractProp(t, schema, "mode")["enum"]); !contractSameStrings(modes, []string{"mod_php", "php-fpm"}) {
		t.Errorf("php-config mode enum = %v", modes)
	}
	contractRunCases(t, mux, []contractCase{
		{"php-config empty object", http.MethodPost, "/api/v0/content/php-config/search", `{}`, true, false},
		{"php-config empty directive", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":""}`, true, false},
		{"php-config both selectors", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":"memory_limit","mode":"php-fpm"}`, true, false},
		{"php-config directive only", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":"memory_limit"}`, false, false},
		{"php-config mode only", http.MethodPost, "/api/v0/content/php-config/search", `{"mode":"php-fpm"}`, false, false},
	})

	// 8. POST /code/divergence/report (spec already carries maximum 10)
	op = contractOp(t, doc, "post", "/api/v0/code/divergence/report")
	schema = contractBodySchema(t, op)
	if schema["additionalProperties"] != false {
		t.Errorf("divergence/report additionalProperties = %v, want false", schema["additionalProperties"])
	}
	if required := contractStringList(schema["required"]); !contractSameStrings(required, []string{"repo_id"}) {
		t.Errorf("divergence/report required = %v, want [repo_id]", required)
	}
	limitProp := contractProp(t, schema, "limit")
	limitMax := int(contractNum(t, limitProp, "maximum"))
	if contractNum(t, limitProp, "minimum") != 1 || limitMax != 10 {
		t.Errorf("divergence/report limit = %v, want minimum 1 maximum 10", limitProp)
	}
	topProp := contractProp(t, schema, "top_per_kind")
	if contractNum(t, topProp, "minimum") != 0 || contractNum(t, topProp, "maximum") != 10 {
		t.Errorf("divergence/report top_per_kind = %v, want minimum 0 maximum 10", topProp)
	}
	contractRunCases(t, mux, []contractCase{
		{"divergence missing repo_id", http.MethodPost, "/api/v0/code/divergence/report", `{}`, true, false},
		{"divergence limit over spec maximum", http.MethodPost, "/api/v0/code/divergence/report", fmt.Sprintf(`{"repo_id":"repo-1","limit":%d}`, limitMax+10), true, false},
		{"divergence top_per_kind over maximum", http.MethodPost, "/api/v0/code/divergence/report", `{"repo_id":"repo-1","top_per_kind":11}`, true, false},
		{"divergence valid limit", http.MethodPost, "/api/v0/code/divergence/report", `{"repo_id":"repo-1","limit":5}`, false, false},
	})

	// 9. POST /answer-quality/score
	op = contractOp(t, doc, "post", "/api/v0/answer-quality/score")
	schema = contractBodySchema(t, op)
	if schema["additionalProperties"] != false {
		t.Errorf("answer-quality/score additionalProperties = %v, want false", schema["additionalProperties"])
	}
	if required := contractStringList(schema["required"]); !contractSameStrings(required, []string{"version", "prompts"}) {
		t.Errorf("answer-quality/score required = %v, want [version prompts]", required)
	}
	versions := contractStringList(contractProp(t, schema, "version")["enum"])
	if !contractSameStrings(versions, []string{"answer-quality-scorecard/v1"}) {
		t.Errorf("answer-quality/score version enum = %v, want [answer-quality-scorecard/v1]", versions)
	}
	validVersion := "answer-quality-scorecard/v1"
	if len(versions) > 0 {
		validVersion = versions[0]
	}
	contractRunCases(t, mux, []contractCase{
		{"score valid", http.MethodPost, "/api/v0/answer-quality/score", fmt.Sprintf(`{"version":%q,"prompts":[]}`, validVersion), false, true},
		{"score wrong version", http.MethodPost, "/api/v0/answer-quality/score", `{"version":"v9","prompts":[]}`, true, false},
		{"score unknown field", http.MethodPost, "/api/v0/answer-quality/score", fmt.Sprintf(`{"version":%q,"prompts":[],"bogus":1}`, validVersion), true, false},
	})
}
