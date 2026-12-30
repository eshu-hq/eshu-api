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
