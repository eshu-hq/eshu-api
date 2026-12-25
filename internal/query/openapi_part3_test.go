// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/testutil"
)

func TestOpenAPISpecPackageRegistryPublishedAtIsDateTime(t *testing.T) {
	var spec map[string]any
	if err := json.Unmarshal([]byte(OpenAPISpec()), &spec); err != nil {
		t.Fatalf("json.Unmarshal(OpenAPISpec()) error = %v, want nil", err)
	}

	paths := testutil.MustMapField(t, spec, "paths")
	versionsPath := testutil.MustMapField(t, paths, "/api/v0/package-registry/versions")
	versionsGet := testutil.MustMapField(t, versionsPath, "get")
	responses := testutil.MustMapField(t, versionsGet, "responses")
	okResponse := testutil.MustMapField(t, responses, "200")
	content := testutil.MustMapField(t, testutil.MustMapField(t, okResponse, "content"), "application/json")
	schema := testutil.MustMapField(t, content, "schema")
	properties := testutil.MustMapField(t, schema, "properties")
	versions := testutil.MustMapField(t, properties, "versions")
	items := testutil.MustMapField(t, versions, "items")
	versionProperties := testutil.MustMapField(t, items, "properties")
	publishedAt := testutil.MustMapField(t, versionProperties, "published_at")
	if got, want := publishedAt["format"], "date-time"; got != want {
		t.Fatalf("published_at format = %#v, want %#v", got, want)
	}
}

// TestOpenAPISearchBundlesRejectsEmptyScope proves the bundle search schema
// enforces a non-empty, non-whitespace query or ecosystem so generated clients
// and docs reject blank scope the same way handleSearchBundles does (#3520
// follow-up). Without minLength/pattern the anyOf only requires the property to
// be present, so {"query": ""} would satisfy the schema while the handler trims
// and returns 400 — schema and handler must agree.
func TestOpenAPISearchBundlesRejectsEmptyScope(t *testing.T) {
	var spec map[string]any
	if err := json.Unmarshal([]byte(OpenAPISpec()), &spec); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	paths := testutil.MustMapField(t, spec, "paths")
	bundlesPath := testutil.MustMapField(t, paths, "/api/v0/code/bundles")
	post := testutil.MustMapField(t, bundlesPath, "post")
	requestBody := testutil.MustMapField(t, post, "requestBody")
	if required, _ := requestBody["required"].(bool); !required {
		t.Fatalf("bundles requestBody.required = %v, want true", requestBody["required"])
	}
	content := testutil.MustMapField(t, requestBody, "content")
	appJSON := testutil.MustMapField(t, content, "application/json")
	schema := testutil.MustMapField(t, appJSON, "schema")

	anyOf, ok := schema["anyOf"].([]any)
	if !ok || len(anyOf) != 2 {
		t.Fatalf("bundles schema anyOf = %#v, want two scope alternatives", schema["anyOf"])
	}

	properties := testutil.MustMapField(t, schema, "properties")
	for _, field := range []string{"query", "ecosystem"} {
		prop := testutil.MustMapField(t, properties, field)
		minLen, ok := prop["minLength"].(float64)
		if !ok || minLen < 1 {
			t.Fatalf("bundles schema %q minLength = %#v, want >= 1", field, prop["minLength"])
		}
		pattern, ok := prop["pattern"].(string)
		if !ok || !strings.Contains(pattern, `\S`) {
			t.Fatalf("bundles schema %q pattern = %#v, want a non-whitespace (\\S) constraint", field, prop["pattern"])
		}
	}
}

func containsValue(values []any, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
