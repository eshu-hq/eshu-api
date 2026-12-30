// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contentread

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestReadFileFreshnessObservedAt941 proves #941 Part 1b/2: GetFileContent
// stamps truth.freshness.observed_at from the file row's indexed_at and the
// repo-content staleness policy downgrades an old snapshot to stale.
func TestReadFileFreshnessObservedAt941(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		indexedAt time.Time
		wantState string
		wantObs   string
	}{
		{"recent", now.Add(-time.Hour), "fresh", "2026-12-30T11:00:00Z"},
		{"two months old", time.Date(2026, 10, 30, 20, 13, 20, 0, time.UTC), "stale", "2026-10-30T20:13:20Z"},
		{"zero indexed", time.Time{}, "fresh", ""},
	}
	for _, tc := range cases {
		store := &boundedReadTestStore{file: &querycontract.FileContent{
			RepoID: "repo-1", RelativePath: "src/app.go", Content: "package app\n",
			ContentHash: "h", LineCount: 1, IndexedAt: tc.indexedAt,
		}}
		store.Repositories = []querycontract.RepositoryCatalogEntry{{ID: "repo-1", Name: "repo-1"}}
		handler := &ContentHandler{Content: store, Now: func() time.Time { return now }}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/content/files/read",
			bytes.NewBufferString(`{"repo_id":"repo-1","relative_path":"src/app.go"}`))
		req.Header.Set("Accept", "application/eshu.envelope+json")
		w := httptest.NewRecorder()
		handler.readFile(w, req)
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
		if data := body["data"].(map[string]any); data["indexed_at"] != nil {
			t.Fatalf("%s: indexed_at leaked to data row: %v", tc.name, data["indexed_at"])
		}
	}
}

// TestReadFileLinesFreshnessObservedAt941 proves the line-range read stamps
// freshness from the same file row GetFileLines already loaded.
func TestReadFileLinesFreshnessObservedAt941(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	store := &boundedReadTestStore{file: &querycontract.FileContent{
		RepoID: "repo-1", RelativePath: "src/app.go", Content: "package app\n\nfunc Handle() {}\n",
		ContentHash: "h", LineCount: 3, IndexedAt: time.Date(2026, 10, 30, 20, 13, 20, 0, time.UTC),
	}}
	store.Repositories = []querycontract.RepositoryCatalogEntry{{ID: "repo-1", Name: "repo-1"}}
	handler := &ContentHandler{Content: store, Now: func() time.Time { return now }}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/content/files/lines",
		bytes.NewBufferString(`{"repo_id":"repo-1","relative_path":"src/app.go","start_line":1,"end_line":1}`))
	req.Header.Set("Accept", "application/eshu.envelope+json")
	w := httptest.NewRecorder()
	handler.readFileLines(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	fresh := body["truth"].(map[string]any)["freshness"].(map[string]any)
	if fresh["state"] != "stale" || fresh["observed_at"] != "2026-10-30T20:13:20Z" {
		t.Fatalf("freshness=%v, want stale at file indexed_at", fresh)
	}
	if _, ok := fresh["cause"]; ok {
		t.Fatalf("invented cause %v", fresh)
	}
}
