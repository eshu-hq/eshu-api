// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"maps"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// isJavaScriptFamilyLanguage mirrors
// entitysemantics.IsJavaScriptFamilyLanguage (the two semantics copies
// are logic-identical, see semantic_profile.go): the
// javascript_semantics bundle may only attach to JavaScript-family
// entities, because docstring/method_kind metadata exists for every
// language (#13596).
func isJavaScriptFamilyLanguage(language string) bool {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "javascript", "jsx", "typescript", "tsx":
		return true
	default:
		return false
	}
}

// JavaScriptSemantics captures the JavaScript-specific metadata that the query
// layer promotes into first-class shared result surfaces such as
// semantic_profile and javascript_semantics.
type JavaScriptSemantics struct {
	Docstring  string
	MethodKind string
}

// ExtractJavaScriptSemantics returns the JavaScript semantics present in a
// content metadata map.
func ExtractJavaScriptSemantics(metadata map[string]any) JavaScriptSemantics {
	if len(metadata) == 0 {
		return JavaScriptSemantics{}
	}

	return JavaScriptSemantics{
		Docstring:  querycontract.MetadataString(metadata, "docstring"),
		MethodKind: querycontract.MetadataString(metadata, "method_kind"),
	}
}

// Present reports whether any JavaScript-specific semantics were found.
func (s JavaScriptSemantics) Present() bool {
	return s.Docstring != "" || s.MethodKind != ""
}

// Fields returns the semantic fields as a promotion-ready map.
func (s JavaScriptSemantics) Fields() map[string]any {
	fields := make(map[string]any, 2)
	if s.Docstring != "" {
		fields["docstring"] = s.Docstring
	}
	if s.MethodKind != "" {
		fields["method_kind"] = s.MethodKind
	}
	return fields
}

// AttachJavaScriptSemantics returns a shallow copy of result with a dedicated
// javascript_semantics bundle when the result is a JavaScript-family
// entity whose metadata contains promotable values.
func AttachJavaScriptSemantics(result map[string]any, metadata map[string]any) map[string]any {
	if result == nil {
		result = map[string]any{}
	}
	if !isJavaScriptFamilyLanguage(querycontract.StringVal(result, "language")) {
		return result
	}

	semantics := ExtractJavaScriptSemantics(metadata)
	if !semantics.Present() {
		return result
	}

	cloned := maps.Clone(result)
	cloned["javascript_semantics"] = semantics.Fields()
	return cloned
}
