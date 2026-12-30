// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import "testing"

// TestAttachJavaScriptSemanticsLanguageGate pins #13596 item 5 on
// package repository's AttachJavaScriptSemantics copy: non-JS/TS
// languages (including Go) must never receive a javascript_semantics
// bundle from generic docstring/method_kind metadata.
func TestAttachJavaScriptSemanticsLanguageGate(t *testing.T) {
	t.Parallel()

	metadata := map[string]any{
		"docstring":   "ServeHTTP handles requests.",
		"method_kind": "method",
	}
	for _, tc := range []struct {
		language string
		wantJS   bool
	}{
		{"", false},
		{"go", false},
		{"python", false},
		{"rust", false},
		{"javascript", true},
		{"jsx", true},
		{"typescript", true},
		{"tsx", true},
	} {
		got := AttachJavaScriptSemantics(map[string]any{
			"name":     "ServeHTTP",
			"language": tc.language,
		}, metadata)
		_, present := got["javascript_semantics"]
		if present != tc.wantJS {
			t.Errorf("language %q: javascript_semantics present = %v, want %v", tc.language, present, tc.wantJS)
		}
	}
}
