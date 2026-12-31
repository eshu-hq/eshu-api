// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package openapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSpec_MethodNotAllowedContract pins that the served OpenAPI document
// defines components.responses.MethodNotAllowed (with the Allow header and
// ErrorResponse schema) and references it from every registered operation's
// 405 response.
func TestSpec_MethodNotAllowedContract(t *testing.T) {
	t.Parallel()

	var doc map[string]any
	if err := json.Unmarshal([]byte(Spec()), &doc); err != nil {
		t.Fatalf("Spec() is not valid JSON: %v", err)
	}

	components, _ := doc["components"].(map[string]any)
	responses, _ := components["responses"].(map[string]any)
	mna, ok := responses["MethodNotAllowed"].(map[string]any)
	if !ok {
		t.Fatalf("components.responses lacks MethodNotAllowed")
	}
	desc, _ := mna["description"].(string)
	if !strings.Contains(desc, "method_not_allowed") || !strings.Contains(desc, "Allow") {
		t.Errorf("MethodNotAllowed description = %q, want mention of method_not_allowed and Allow", desc)
	}
	headers, _ := mna["headers"].(map[string]any)
	allowHeader, ok := headers["Allow"].(map[string]any)
	if !ok {
		t.Fatalf("MethodNotAllowed lacks headers.Allow")
	}
	allowSchema, _ := allowHeader["schema"].(map[string]any)
	if allowSchema["type"] != "string" {
		t.Errorf("MethodNotAllowed headers.Allow.schema.type = %v, want string", allowSchema["type"])
	}
	content, _ := mna["content"].(map[string]any)
	appJSON, _ := content["application/json"].(map[string]any)
	errSchema, _ := appJSON["schema"].(map[string]any)
	if errSchema["$ref"] != "#/components/schemas/ErrorResponse" {
		t.Errorf("MethodNotAllowed schema $ref = %v, want #/components/schemas/ErrorResponse", errSchema["$ref"])
	}

	paths, _ := doc["paths"].(map[string]any)
	if len(paths) == 0 {
		t.Fatalf("Spec() has no paths")
	}
	checked := 0
	for path, rawItem := range paths {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		for _, method := range openAPIOperationMethods {
			op, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			checked++
			opResponses, _ := op["responses"].(map[string]any)
			resp405, ok := opResponses["405"].(map[string]any)
			if !ok {
				t.Errorf("%s %s responses lacks 405", strings.ToUpper(method), path)
				continue
			}
			if resp405["$ref"] != methodNotAllowedResponseRef {
				t.Errorf("%s %s 405 $ref = %v, want %s", strings.ToUpper(method), path, resp405["$ref"], methodNotAllowedResponseRef)
			}
		}
	}
	if checked == 0 {
		t.Fatalf("checked 0 operations in Spec()")
	}
}

func TestAttachMethodNotAllowedResponses_EdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("malformed JSON returns error", func(t *testing.T) {
		t.Parallel()
		if _, err := attachMethodNotAllowedResponses(`"/broken": {`); err == nil {
			t.Fatal("expected error for malformed JSON, got nil")
		}
	})

	t.Run("creates missing responses map and preserves existing 405", func(t *testing.T) {
		t.Parallel()
		raw := `
"/api/v0/no-responses": {"get": {"summary": "s"}, "parameters": []},
"/api/v0/empty-op": {"post": {}},
"/api/v0/empty-responses": {"get": {"responses": {}}},
"/api/v0/single-line": {"get": {"responses": {"200": {"description": "ok"}}}},
"/api/v0/custom-405": {"post": {"responses": {"405": {"description": "custom"}}}},
"non-object": "ignored"
`
		out, err := attachMethodNotAllowedResponses(raw)
		if err != nil {
			t.Fatalf("attachMethodNotAllowedResponses error = %v", err)
		}
		var paths map[string]any
		if err := json.Unmarshal([]byte("{"+out+"}"), &paths); err != nil {
			t.Fatalf("unmarshal output: %v", err)
		}
		for _, tc := range []struct {
			path   string
			method string
		}{
			{"/api/v0/no-responses", "get"},
			{"/api/v0/empty-op", "post"},
			{"/api/v0/empty-responses", "get"},
			{"/api/v0/single-line", "get"},
		} {
			resp := paths[tc.path].(map[string]any)[tc.method].(map[string]any)["responses"].(map[string]any)
			if got := resp["405"].(map[string]any)["$ref"]; got != methodNotAllowedResponseRef {
				t.Errorf("%s %s 405 $ref = %v, want %s", tc.method, tc.path, got, methodNotAllowedResponseRef)
			}
		}
		custom := paths["/api/v0/custom-405"].(map[string]any)["post"].(map[string]any)["responses"].(map[string]any)
		if got := custom["405"].(map[string]any)["description"]; got != "custom" {
			t.Errorf("custom-405 405 description = %v, want custom", got)
		}
	})
}
