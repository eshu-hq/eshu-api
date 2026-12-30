// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/querycontract/fields"
)

func TestCodeGraphFieldProjection(t *testing.T) {
	t.Parallel()

	writeProjected := func(t *testing.T, target string, payload any) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		querycontract.WriteSuccess(rec, req, http.StatusOK, payload, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("WriteSuccess(%s) status = %d, want 200 (body=%s)", target, rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal response (%s): %v", target, err)
		}
		return out
	}

	t.Run("projects changed_symbols and hubs row fields", func(t *testing.T) {
		changePayload := map[string]any{
			"risk": "low",
			"changed_symbols": []any{
				map[string]any{
					"symbol":        map[string]any{"name": "Serve", "path": "pkg/api/serve.go"},
					"total_callers": 3,
					"callers":       []any{"a"},
				},
			},
		}
		set, err := fields.Parse([]string{"symbol.name", "total_callers"})
		if err != nil {
			t.Fatalf("fields.Parse: %v", err)
		}
		for _, got := range []map[string]any{
			set.Project(changePayload).(map[string]any),
			writeProjected(t, "/x?fields=symbol.name,total_callers", changePayload),
		} {
			if got["risk"] != "low" {
				t.Fatalf("risk = %v, want low", got["risk"])
			}
			row := got["changed_symbols"].([]any)[0].(map[string]any)
			sym := row["symbol"].(map[string]any)
			if sym["name"] != "Serve" {
				t.Fatalf("symbol.name = %v, want Serve", sym["name"])
			}
			if _, exists := sym["path"]; exists {
				t.Fatalf("unselected symbol.path survived: %v", sym)
			}
			if _, exists := row["callers"]; exists {
				t.Fatalf("unselected callers survived: %v", row)
			}
		}

		hubsPayload := map[string]any{
			"byte_size": 100,
			"hubs": []any{
				map[string]any{"name": "Engine", "path": "pkg/core/engine.go", "in_degree": 9},
			},
		}
		hubSet, err := fields.Parse([]string{"name", "in_degree"})
		if err != nil {
			t.Fatalf("fields.Parse: %v", err)
		}
		for _, got := range []map[string]any{
			hubSet.Project(hubsPayload).(map[string]any),
			writeProjected(t, "/x?fields=name,in_degree", hubsPayload),
		} {
			hub := got["hubs"].([]any)[0].(map[string]any)
			if hub["name"] != "Engine" {
				t.Fatalf("hub.name = %v, want Engine", hub["name"])
			}
			if _, exists := hub["in_degree"]; !exists {
				t.Fatalf("hub.in_degree missing: %v", hub)
			}
			if _, exists := hub["path"]; exists {
				t.Fatalf("unselected hub.path survived: %v", hub)
			}
		}
	})

	t.Run("empty changed_symbols and hubs survive top-level-only selection", func(t *testing.T) {
		changePayload := map[string]any{
			"risk":            "none",
			"changed_files":   []any{"a.go"},
			"changed_symbols": []any{},
		}
		got := writeProjected(t, "/x?fields=risk", changePayload)
		if got["risk"] != "none" {
			t.Fatalf("risk = %v, want none", got["risk"])
		}
		if _, exists := got["changed_files"]; exists {
			t.Fatalf("unselected changed_files survived: %v", got)
		}
		if rows, ok := got["changed_symbols"].([]any); !ok || len(rows) != 0 {
			t.Fatalf("empty changed_symbols = %#v, want empty slice", got["changed_symbols"])
		}

		hubsPayload := map[string]any{
			"byte_size": 42,
			"languages": []any{"go"},
			"hubs":      []any{},
		}
		gotHubs := writeProjected(t, "/x?fields=byte_size", hubsPayload)
		if gotHubs["byte_size"] != float64(42) {
			t.Fatalf("byte_size = %v, want 42", gotHubs["byte_size"])
		}
		if _, exists := gotHubs["languages"]; exists {
			t.Fatalf("unselected languages survived: %v", gotHubs)
		}
		if rows, ok := gotHubs["hubs"].([]any); !ok || len(rows) != 0 {
			t.Fatalf("empty hubs = %#v, want empty slice", gotHubs["hubs"])
		}
	})

	t.Run("unknown field produces empty object rows on changed_symbols and hubs", func(t *testing.T) {
		set, err := fields.Parse([]string{"does_not_exist"})
		if err != nil {
			t.Fatalf("fields.Parse: %v", err)
		}
		changeGot := set.Project(map[string]any{
			"risk":            "low",
			"changed_symbols": []any{map[string]any{"name": "Serve"}},
		}).(map[string]any)
		if row := changeGot["changed_symbols"].([]any)[0].(map[string]any); len(row) != 0 {
			t.Fatalf("unknown field changed_symbols row = %v, want empty map", row)
		}

		hubsGot := writeProjected(t, "/x?fields=does_not_exist", map[string]any{
			"byte_size": 100,
			"hubs":      []any{map[string]any{"name": "Engine", "in_degree": 9}},
		})
		if row := hubsGot["hubs"].([]any)[0].(map[string]any); len(row) != 0 {
			t.Fatalf("unknown field hubs row = %v, want empty map", row)
		}
	})

	t.Run("preserves row markers on projected changed_symbols and hubs rows", func(t *testing.T) {
		payload := map[string]any{
			"changed_symbols": []any{
				map[string]any{
					"name":                 "Serve",
					"body":                 "omitted",
					"page_position":        1,
					"source_cache_clipped": true,
					"docstring_clipped":    true,
				},
			},
			"hubs": []any{
				map[string]any{
					"name":                 "Engine",
					"path":                 "omitted",
					"page_position":        2,
					"source_cache_clipped": false,
					"docstring_clipped":    true,
				},
			},
		}
		got := writeProjected(t, "/x?fields=name", payload)
		for _, key := range []string{"changed_symbols", "hubs"} {
			row := got[key].([]any)[0].(map[string]any)
			if _, exists := row["body"]; exists {
				t.Fatalf("%s kept unselected body: %v", key, row)
			}
			if _, exists := row["path"]; exists {
				t.Fatalf("%s kept unselected path: %v", key, row)
			}
			for _, marker := range []string{"page_position", "source_cache_clipped", "docstring_clipped"} {
				if _, exists := row[marker]; !exists {
					t.Fatalf("%s dropped row marker %q: %v", key, marker, row)
				}
			}
		}
	})

	t.Run("preserves rank_walk entity_id on projected hubs rows", func(t *testing.T) {
		payload := map[string]any{
			"rank_walk": map[string]any{"cursor": "tok-1"},
			"hubs": []any{
				map[string]any{
					"entity_id": "ent-42",
					"name":      "Engine",
					"path":      "pkg/core/engine.go",
				},
			},
		}
		got := writeProjected(t, "/x?fields=name", payload)
		if _, exists := got["rank_walk"]; !exists {
			t.Fatalf("rank_walk control key dropped: %v", got)
		}
		hub := got["hubs"].([]any)[0].(map[string]any)
		if hub["entity_id"] != "ent-42" || hub["name"] != "Engine" {
			t.Fatalf("hub = %v, want entity_id=ent-42 and name=Engine", hub)
		}
		if _, exists := hub["path"]; exists {
			t.Fatalf("unselected hub.path survived: %v", hub)
		}
	})

	t.Run("projects mixed results with hubs and changed_symbols cleanly", func(t *testing.T) {
		mixedHubs := map[string]any{
			"count": 2,
			"results": []any{
				map[string]any{"name": "Alpha", "extra": "drop-r"},
			},
			"hubs": []any{
				map[string]any{"name": "Engine", "extra": "drop-h"},
			},
		}
		gotHubs := writeProjected(t, "/x?fields=name", mixedHubs)
		if r := gotHubs["results"].([]any)[0].(map[string]any); r["name"] != "Alpha" || len(r) != 1 {
			t.Fatalf("mixed results = %v, want only name=Alpha", r)
		}
		if h := gotHubs["hubs"].([]any)[0].(map[string]any); h["name"] != "Engine" || len(h) != 1 {
			t.Fatalf("mixed hubs = %v, want only name=Engine", h)
		}

		mixedChanges := map[string]any{
			"count": 2,
			"results": []any{
				map[string]any{"name": "Beta", "extra": "drop-r"},
			},
			"changed_symbols": []any{
				map[string]any{"name": "Serve", "extra": "drop-c"},
			},
		}
		set, err := fields.Parse([]string{"name"})
		if err != nil {
			t.Fatalf("fields.Parse: %v", err)
		}
		gotChanges := set.Project(mixedChanges).(map[string]any)
		if r := gotChanges["results"].([]any)[0].(map[string]any); r["name"] != "Beta" || len(r) != 1 {
			t.Fatalf("mixed results = %v, want only name=Beta", r)
		}
		if c := gotChanges["changed_symbols"].([]any)[0].(map[string]any); c["name"] != "Serve" || len(c) != 1 {
			t.Fatalf("mixed changed_symbols = %v, want only name=Serve", c)
		}
	})
}
