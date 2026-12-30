// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entitysemantics

import "testing"

// TestAttachSemanticSummaryGatesJavaScriptSemanticsByLanguage pins
// #13596 item 5: the generic parser metadata keys (docstring,
// method_kind) exist for every language, so gating on their presence
// alone attached a javascript_semantics bundle carrying a Go docstring
// to Go complexity rows. Only the JS/TS language family may carry it.
func TestAttachSemanticSummaryGatesJavaScriptSemanticsByLanguage(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		language string
		wantJS   bool
	}{
		{"go", false},
		{"python", false},
		{"rust", false},
		{"javascript", true},
		{"jsx", true},
		{"typescript", true},
		{"tsx", true},
	} {
		result := map[string]any{
			"name":     "ServeHTTP",
			"language": tc.language,
			"labels":   []string{"Function"},
			"metadata": map[string]any{
				"docstring":   "ServeHTTP handles requests.",
				"method_kind": "method",
			},
		}
		AttachSemanticSummary(result)
		_, hasJS := result["javascript_semantics"]
		if hasJS != tc.wantJS {
			t.Errorf("language %q: javascript_semantics present = %v, want %v (result=%#v)", tc.language, hasJS, tc.wantJS, result)
		}
		if tc.wantJS {
			fields, _ := result["javascript_semantics"].(map[string]any)
			if fields["docstring"] != "ServeHTTP handles requests." {
				t.Errorf("language %q: javascript_semantics docstring = %#v", tc.language, fields["docstring"])
			}
		}
	}
}

// TestAttachJavaScriptSemanticsGatesByResultLanguage pins the same gate
// on the direct attach helper when the result names its language.
func TestAttachJavaScriptSemanticsGatesByResultLanguage(t *testing.T) {
	t.Parallel()

	metadata := map[string]any{"docstring": "Doc.", "method_kind": "getter"}
	goResult := AttachJavaScriptSemantics(map[string]any{"language": "go", "name": "Run"}, metadata)
	if _, leaked := goResult["javascript_semantics"]; leaked {
		t.Fatalf("go result leaked javascript_semantics: %#v", goResult)
	}
	jsResult := AttachJavaScriptSemantics(map[string]any{"language": "javascript", "name": "run"}, metadata)
	if _, ok := jsResult["javascript_semantics"]; !ok {
		t.Fatalf("javascript result must keep javascript_semantics: %#v", jsResult)
	}
}
