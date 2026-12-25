// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package registry

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPackageRegistryCursorPaginationAndMetadata(t *testing.T) {
	t.Parallel()

	t.Run("packages cursor pagination and metadata", func(t *testing.T) {
		t.Parallel()

		reader := &recordingPackageRegistryGraphReader{
			runRowsQueue: [][]map[string]any{
				{
					{"package_id": "pkg:npm:alpha", "ecosystem": "npm", "normalized_name": "alpha"},
					{"package_id": "pkg:npm:beta", "ecosystem": "npm", "normalized_name": "beta"},
				},
				{},
				{
					{"package_id": "pkg:npm:beta", "ecosystem": "npm", "normalized_name": "beta"},
				},
				{},
			},
		}
		handler := &Handler{Neo4j: reader}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req1 := httptest.NewRequest(http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm&limit=1", nil)
		w1 := httptest.NewRecorder()
		mux.ServeHTTP(w1, req1)
		if w1.Code != http.StatusOK {
			t.Fatalf("page 1 status = %d, body = %s", w1.Code, w1.Body.String())
		}
		var page1 struct {
			Packages   []PackageResult `json:"packages"`
			Truncated  bool            `json:"truncated"`
			NextCursor string          `json:"next_cursor"`
			Pagination struct {
				Mode        string         `json:"mode"`
				Returned    int            `json:"returned"`
				Limit       int            `json:"limit"`
				TotalCount  int            `json:"total_count"`
				Accuracy    string         `json:"total_count_accuracy"`
				CurrentPage int            `json:"current_page"`
				HasMore     bool           `json:"has_more"`
				NextArgs    map[string]any `json:"next_args"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(w1.Body.Bytes(), &page1); err != nil {
			t.Fatalf("unmarshal page 1: %v", err)
		}
		if !page1.Truncated || page1.NextCursor == "" {
			t.Fatalf("page 1 truncated=%v next_cursor=%q, want true and non-empty", page1.Truncated, page1.NextCursor)
		}
		if page1.Pagination.Mode != "cursor" || !page1.Pagination.HasMore || page1.Pagination.CurrentPage != 1 || page1.Pagination.Accuracy != "lower_bound" {
			t.Fatalf("page 1 pagination = %+v", page1.Pagination)
		}
		if got, _ := page1.Pagination.NextArgs["cursor"].(string); got != page1.NextCursor {
			t.Fatalf("page 1 pagination.next_args[cursor] = %q, want %q", got, page1.NextCursor)
		}

		// Mismatched ecosystem filter with cursor must 400.
		badReq := httptest.NewRequest(http.MethodGet, "/api/v0/package-registry/packages?ecosystem=pypi&limit=1&cursor="+page1.NextCursor, nil)
		badW := httptest.NewRecorder()
		mux.ServeHTTP(badW, badReq)
		if badW.Code != http.StatusBadRequest {
			t.Fatalf("mismatched cursor status = %d, want 400; body = %s", badW.Code, badW.Body.String())
		}

		// Page 2 with matching cursor.
		req2 := httptest.NewRequest(http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm&limit=1&cursor="+page1.NextCursor, nil)
		w2 := httptest.NewRecorder()
		mux.ServeHTTP(w2, req2)
		if w2.Code != http.StatusOK {
			t.Fatalf("page 2 status = %d, body = %s", w2.Code, w2.Body.String())
		}
		var page2 struct {
			Packages   []PackageResult `json:"packages"`
			Truncated  bool            `json:"truncated"`
			NextCursor string          `json:"next_cursor"`
			Pagination struct {
				Mode        string `json:"mode"`
				CurrentPage int    `json:"current_page"`
				HasMore     bool   `json:"has_more"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(w2.Body.Bytes(), &page2); err != nil {
			t.Fatalf("unmarshal page 2: %v", err)
		}
		if page2.Truncated || page2.NextCursor != "" || page2.Pagination.HasMore || page2.Pagination.CurrentPage != 0 {
			t.Fatalf("page 2 = %+v", page2)
		}
	})

	t.Run("versions cursor pagination and metadata", func(t *testing.T) {
		t.Parallel()

		reader := &recordingPackageRegistryGraphReader{
			runRowsQueue: [][]map[string]any{
				{
					{"version_id": "v1", "package_id": "pkg:1", "version": "1.0.0"},
					{"version_id": "v2", "package_id": "pkg:1", "version": "2.0.0"},
				},
				{
					{"version_id": "v2", "package_id": "pkg:1", "version": "2.0.0"},
				},
			},
		}
		handler := &Handler{Neo4j: reader}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req1 := httptest.NewRequest(http.MethodGet, "/api/v0/package-registry/versions?package_id=pkg:1&limit=1", nil)
		w1 := httptest.NewRecorder()
		mux.ServeHTTP(w1, req1)
		if w1.Code != http.StatusOK {
			t.Fatalf("versions page 1 status = %d, body = %s", w1.Code, w1.Body.String())
		}
		var page1 struct {
			NextCursor string `json:"next_cursor"`
			Pagination struct {
				Mode     string         `json:"mode"`
				HasMore  bool           `json:"has_more"`
				NextArgs map[string]any `json:"next_args"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(w1.Body.Bytes(), &page1); err != nil {
			t.Fatalf("unmarshal versions page 1: %v", err)
		}
		if page1.NextCursor == "" || !page1.Pagination.HasMore {
			t.Fatalf("versions page 1 = %+v", page1)
		}

		req2 := httptest.NewRequest(http.MethodGet, "/api/v0/package-registry/versions?package_id=pkg:1&limit=1&cursor="+page1.NextCursor, nil)
		w2 := httptest.NewRecorder()
		mux.ServeHTTP(w2, req2)
		if w2.Code != http.StatusOK {
			t.Fatalf("versions page 2 status = %d, body = %s", w2.Code, w2.Body.String())
		}
	})
}
