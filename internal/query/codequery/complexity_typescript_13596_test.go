// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"testing"
)

// TestComplexityListRanksTypeScriptFunctionsCarryingComplexity pins
// #13596 item 5's read side: the complexity list anchors on
// (e:Function) with coalesce(e.cyclomatic_complexity, 0) > 0, which
// TypeScript Function rows satisfy identically to Go rows when the
// parser stamped the property. The dogfood 0-row result on a
// 1,205-function TypeScript repo therefore cannot be a read-side
// lookup bug: eshu-parser's javascript package (which also parses
// TypeScript) emits no cyclomatic_complexity at all, unlike
// golang/language.go and the other per-language complexity.go arms —
// tracked as a parser-side follow-up in the lane return packet.
//
// The mixed-language rows also pin the javascript_semantics gate at the
// handler level: the Go row must not carry the bundle, the TypeScript
// row may.
func TestComplexityListRanksTypeScriptFunctionsCarryingComplexity(t *testing.T) {
	t.Parallel()

	data := complexityListData(t, []map[string]any{
		{
			"id": "function:ts-1", "name": "renderDashboard", "labels": []any{"Function"}, "file_path": "src/dashboard.tsx",
			"repo_id": "repo-ts", "repo_name": "web", "language": "typescript",
			"start_line": int64(10), "end_line": int64(90), "complexity": int64(17),
			"docstring": "Renders the dashboard.", "method_kind": "method",
		},
		{
			"id": "function:go-1", "name": "ServeHTTP", "labels": []any{"Function"}, "file_path": "internal/server.go",
			"repo_id": "repo-ts", "repo_name": "web", "language": "go",
			"start_line": int64(1), "end_line": int64(40), "complexity": int64(21),
			"docstring": "ServeHTTP handles requests.", "method_kind": "method",
		},
	}, nil)

	results, _ := data["results"].([]any)
	if len(results) != 2 {
		t.Fatalf("results = %v, want both rows ranked", data["results"])
	}
	byName := map[string]map[string]any{}
	for _, raw := range results {
		row, _ := raw.(map[string]any)
		byName[StringVal(row, "name")] = row
	}
	tsRow := byName["renderDashboard"]
	if tsRow == nil {
		t.Fatalf("typescript row missing from results: %v", results)
	}
	if got, want := IntVal(tsRow, "complexity"), 17; got != want {
		t.Fatalf("typescript complexity = %d, want %d", got, want)
	}
	if _, ok := tsRow["javascript_semantics"]; !ok {
		t.Fatalf("typescript row should keep javascript_semantics: %#v", tsRow)
	}
	goRow := byName["ServeHTTP"]
	if goRow == nil {
		t.Fatalf("go row missing from results: %v", results)
	}
	if _, leaked := goRow["javascript_semantics"]; leaked {
		t.Fatalf("go row leaked javascript_semantics with its Go docstring: %#v", goRow["javascript_semantics"])
	}
}
