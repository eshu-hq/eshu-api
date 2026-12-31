// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contentread

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

type fakeFileLinesStore941 struct {
	content.FakePortContentStore
}

func (f fakeFileLinesStore941) GetFileLines(
	ctx context.Context,
	repoID, relativePath string,
	_, _ int,
) (*querycontract.FileContent, error) {
	return f.GetFileContent(ctx, repoID, relativePath)
}

func TestContentReadFileAndLinesFreshnessPolicy941(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 10, 30, 20, 13, 20, 0, time.UTC)
	store := fakeFileLinesStore941{
		FakePortContentStore: content.FakePortContentStore{
			RepoFiles: []querycontract.FileContent{{
				RepoID:       "repository:r_1",
				RelativePath: "main.go",
				CommitSHA:    "abc123",
				Content:      "package main\nfunc main() {}\n",
				ContentHash:  "h1",
				LineCount:    2,
				Language:     "go",
				IndexedAt:    indexedAt,
			}},
		},
	}

	routes := []struct {
		path string
		body string
	}{
		{"/api/v0/content/files/read", `{"repo_id":"repository:r_1","relative_path":"main.go"}`},
		{"/api/v0/content/files/lines", `{"repo_id":"repository:r_1","relative_path":"main.go","start_line":1,"end_line":2}`},
	}

	for _, tc := range routes {
		freshMux := http.NewServeMux()
		(&ContentHandler{Content: store, Now: func() time.Time { return indexedAt.Add(time.Hour) }}).Mount(freshMux)
		req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		freshMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s fresh status = %d; body = %s", tc.path, rec.Code, rec.Body.String())
		}
		var env map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		fresh := env["truth"].(map[string]any)["freshness"].(map[string]any)
		if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-10-30T20:13:20Z" {
			t.Fatalf("%s fresh = %v, want fresh at indexed_at", tc.path, fresh)
		}

		// Quiet completed Git repository whose file was last indexed 60 days
		// ago must stamp observed_at and remain fresh without fabricating
		// missing_collector_completion solely from index age (#13681).
		quietMux := http.NewServeMux()
		(&ContentHandler{Content: store, Now: func() time.Time { return indexedAt.Add(60 * 24 * time.Hour) }}).Mount(quietMux)
		req2 := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
		req2.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec2 := httptest.NewRecorder()
		quietMux.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusOK {
			t.Fatalf("%s quiet aged status = %d; body = %s", tc.path, rec2.Code, rec2.Body.String())
		}
		var env2 map[string]any
		if err := json.Unmarshal(rec2.Body.Bytes(), &env2); err != nil {
			t.Fatalf("decode: %v", err)
		}
		quiet := env2["truth"].(map[string]any)["freshness"].(map[string]any)
		if quiet["state"] != "fresh" || quiet["observed_at"] != "2026-10-30T20:13:20Z" {
			t.Fatalf("%s quiet aged = %v, want fresh at indexed_at", tc.path, quiet)
		}
		if _, ok := quiet["cause"]; ok {
			t.Fatalf("%s quiet aged invented cause: %v", tc.path, quiet)
		}
		if _, ok := quiet["next_check"]; ok {
			t.Fatalf("%s quiet aged attached next_check to fresh answer: %v", tc.path, quiet)
		}
	}
}
