// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

type symbolFreshness941Store struct {
	content.FakePortContentStore
	entities []EntityContent
}

func (s symbolFreshness941Store) SearchSymbols(_ context.Context, req SymbolSearchRequest) ([]EntityContent, error) {
	if req.Limit > 0 && len(s.entities) > req.Limit {
		return s.entities[:req.Limit], nil
	}
	return s.entities, nil
}

// symbolFallback941Store deliberately lacks SearchSymbols, so the handler
// takes the SearchEntitiesByName fallback path.
type symbolFallback941Store struct {
	content.FakePortContentStore
	entities []EntityContent
}

func (s symbolFallback941Store) SearchEntitiesByName(_ context.Context, _, _, _ string, limit int) ([]EntityContent, error) {
	if limit > 0 && len(s.entities) > limit {
		return s.entities[:limit], nil
	}
	return s.entities, nil
}

func serveSymbolSearch941(t *testing.T, handler *CodeHandler, body string) map[string]any {
	t.Helper()
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/symbols/search", bytes.NewBufferString(body))
	req.Header.Set("Accept", "application/eshu.envelope+json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var decoded map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return decoded
}

// TestFindSymbolFreshnessObservedAt941 proves #941 Part 1b/2: FindSymbol
// stamps truth.freshness.observed_at from the newest returned entity's
// indexed_at and downgrades an old content snapshot to stale.
func TestFindSymbolFreshnessObservedAt941(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		indexedAt time.Time
		wantState string
		wantObs   string
	}{
		{"recent", now.Add(-2 * time.Hour), "fresh", "2026-12-30T10:00:00Z"},
		{"two months old", time.Date(2026, 10, 30, 20, 13, 20, 0, time.UTC), "stale", "2026-10-30T20:13:20Z"},
		{"zero indexed", time.Time{}, "fresh", ""},
	}
	for _, tc := range cases {
		older := tc.indexedAt.Add(-time.Hour)
		if tc.indexedAt.IsZero() {
			older = time.Time{}
		}
		store := symbolFreshness941Store{entities: []EntityContent{
			{EntityID: "e1", RepoID: "repo-a", RelativePath: "src/a.go", EntityType: "Function", EntityName: "renderApp", StartLine: 1, EndLine: 3, IndexedAt: older},
			{EntityID: "e2", RepoID: "repo-a", RelativePath: "src/b.go", EntityType: "Function", EntityName: "renderApp", StartLine: 1, EndLine: 3, IndexedAt: tc.indexedAt},
		}}
		handler := &CodeHandler{Content: store, Profile: ProfileLocalAuthoritative, Now: func() time.Time { return now }}
		mux := http.NewServeMux()
		handler.Mount(mux)
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/symbols/search",
			bytes.NewBufferString(`{"symbol":"renderApp","repo_id":"repo-a"}`))
		req.Header.Set("Accept", "application/eshu.envelope+json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", tc.name, w.Code, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: decode: %v", tc.name, err)
		}
		fresh := body["truth"].(map[string]any)["freshness"].(map[string]any)
		if fresh["state"] != tc.wantState {
			t.Fatalf("%s: freshness=%v want state %s", tc.name, fresh, tc.wantState)
		}
		if tc.wantObs == "" {
			if _, ok := fresh["observed_at"]; ok {
				t.Fatalf("%s: unexpected observed_at %v", tc.name, fresh)
			}
		} else if fresh["observed_at"] != tc.wantObs {
			t.Fatalf("%s: freshness=%v want observed_at %s", tc.name, fresh, tc.wantObs)
		}
		if _, ok := fresh["cause"]; ok {
			t.Fatalf("%s: invented cause %v", tc.name, fresh)
		}
	}
}

// TestFindSymbolFallbackFreshnessObservedAt941 proves the
// SearchEntitiesByName fallback stamps observed_at from the entities in the
// returned page only: rows skipped by offset never contribute, and a page
// past the end carries no observed_at.
func TestFindSymbolFallbackFreshnessObservedAt941(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	newest := now.Add(-time.Hour)
	older := now.Add(-3 * time.Hour)
	store := symbolFallback941Store{entities: []EntityContent{
		{EntityID: "e1", RepoID: "repo-a", RelativePath: "src/a.go", EntityType: "Function", EntityName: "renderApp", StartLine: 1, EndLine: 3, IndexedAt: newest},
		{EntityID: "e2", RepoID: "repo-a", RelativePath: "src/b.go", EntityType: "Function", EntityName: "renderApp", StartLine: 1, EndLine: 3, IndexedAt: older},
	}}
	handler := &CodeHandler{Content: store, Profile: ProfileLocalAuthoritative, Now: func() time.Time { return now }}

	body := serveSymbolSearch941(t, handler, `{"symbol":"renderApp","repo_id":"repo-a"}`)
	if data := body["data"].(map[string]any); data["source_backend"] != symbolSourceBackendNameFallback {
		t.Fatalf("source_backend=%v, want the name fallback", data["source_backend"])
	}
	fresh := body["truth"].(map[string]any)["freshness"].(map[string]any)
	if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-12-30T11:00:00Z" {
		t.Fatalf("fallback freshness=%v, want fresh at newest entity", fresh)
	}

	// offset=1 skips the newest row; observed_at must name the returned row.
	body = serveSymbolSearch941(t, handler, `{"symbol":"renderApp","repo_id":"repo-a","offset":1}`)
	fresh = body["truth"].(map[string]any)["freshness"].(map[string]any)
	if fresh["observed_at"] != "2026-12-30T09:00:00Z" {
		t.Fatalf("offset page freshness=%v, want observed_at from returned row only", fresh)
	}

	// A page past the end returns nothing and stamps nothing.
	body = serveSymbolSearch941(t, handler, `{"symbol":"renderApp","repo_id":"repo-a","offset":5}`)
	if data := body["data"].(map[string]any); data["count"].(float64) != 0 {
		t.Fatalf("empty page count=%v, want 0", data["count"])
	}
	fresh = body["truth"].(map[string]any)["freshness"].(map[string]any)
	if _, ok := fresh["observed_at"]; ok {
		t.Fatalf("empty page stamped observed_at from skipped rows: %v", fresh)
	}
}
