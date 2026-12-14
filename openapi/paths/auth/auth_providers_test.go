// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package auth

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAuthProvidersOpenAPIFragmentContract(t *testing.T) {
	trimmed := strings.TrimRight(strings.TrimSpace(AuthProviders), ",")
	var doc map[string]any
	if err := json.Unmarshal([]byte("{"+trimmed+"}"), &doc); err != nil {
		t.Fatalf("AuthProviders fragment is not valid JSON: %v", err)
	}
	rawPath, ok := doc["/api/v0/auth/providers"].(map[string]any)
	if !ok {
		t.Fatalf("missing /api/v0/auth/providers path object")
	}
	getOp, ok := rawPath["get"].(map[string]any)
	if !ok {
		t.Fatalf("missing get operation on /api/v0/auth/providers")
	}
	if opID, _ := getOp["operationId"].(string); opID != "listAuthProviders" {
		t.Fatalf("operationId = %q, want listAuthProviders", opID)
	}

	params, _ := getOp["parameters"].([]any)
	seenParams := map[string]bool{}
	for _, raw := range params {
		if m, ok := raw.(map[string]any); ok {
			if name, ok := m["name"].(string); ok {
				seenParams[name] = true
			}
		}
	}
	for _, want := range []string{"tenant_id", "limit", "offset"} {
		if !seenParams[want] {
			t.Errorf("missing query parameter %q in AuthProviders fragment", want)
		}
	}

	// Verify icon_hint includes okta alongside oidc, saml, and github, and
	// pagination fields are present on the 200 response schema.
	responses, _ := getOp["responses"].(map[string]any)
	r200, _ := responses["200"].(map[string]any)
	content, _ := r200["content"].(map[string]any)
	appJSON, _ := content["application/json"].(map[string]any)
	schema, _ := appJSON["schema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	for _, field := range []string{
		"providers",
		"local_login_offered",
		"self_service_tokens_offered",
		"count",
		"limit",
		"offset",
		"truncated",
		"next_offset",
		"pagination",
	} {
		if _, exists := props[field]; !exists {
			t.Errorf("missing 200 response property %q", field)
		}
	}
	providersProp, _ := props["providers"].(map[string]any)
	items, _ := providersProp["items"].(map[string]any)
	itemProps, _ := items["properties"].(map[string]any)
	iconHint, _ := itemProps["icon_hint"].(map[string]any)
	rawEnum, _ := iconHint["enum"].([]any)
	gotEnum := map[string]bool{}
	for _, v := range rawEnum {
		if s, ok := v.(string); ok {
			gotEnum[s] = true
		}
	}
	for _, want := range []string{"oidc", "saml", "github", "okta"} {
		if !gotEnum[want] {
			t.Errorf("icon_hint enum missing %q (got %v)", want, rawEnum)
		}
	}
}
