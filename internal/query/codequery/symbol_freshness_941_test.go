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

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

type symbolFreshnessStore struct {
	content.FakePortContentStore
	entities []EntityContent
}

func (s symbolFreshnessStore) SearchSymbols(context.Context, SymbolSearchRequest) ([]EntityContent, error) {
	return s.entities, nil
}

func TestFindSymbolFreshnessPolicy941(t *testing.T) {
	t.Parallel()
	older := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	newest := time.Date(2026, 10, 30, 20, 13, 20, 0, time.UTC)
	store := symbolFreshnessStore{
		entities: []EntityContent{
			{EntityID: "e1", RepoID: "repo-1", RelativePath: "a.go", EntityType: "Function", EntityName: "Foo", StartLine: 1, EndLine: 5, IndexedAt: older},
			{EntityID: "e2", RepoID: "repo-1", RelativePath: "b.go", EntityType: "Function", EntityName: "Foo", StartLine: 1, EndLine: 5, IndexedAt: newest},
		},
	}

	call := func(now time.Time) map[string]any {
		mux := http.NewServeMux()
		(&CodeHandler{
			Content: store,
			Profile: ProfileLocalAuthoritative,
			Now:     func() time.Time { return now },
		}).Mount(mux)
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/symbols/search", bytes.NewBufferString(`{"symbol":"Foo","repo_id":"repo-1","match_mode":"exact"}`))
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
		}
		var env map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return env["truth"].(map[string]any)["freshness"].(map[string]any)
	}

	fresh := call(newest.Add(2 * time.Hour))
	if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-10-30T20:13:20Z" {
		t.Fatalf("fresh = %v, want fresh at newest entity indexed_at", fresh)
	}

	// Quiet completed Git repository whose newest entity was indexed 60 days
	// ago must stamp observed_at and remain fresh without fabricating
	// missing_collector_completion solely from index age (#13681).
	quiet := call(newest.Add(60 * 24 * time.Hour))
	if quiet["state"] != "fresh" || quiet["observed_at"] != "2026-10-30T20:13:20Z" {
		t.Fatalf("quiet aged = %v, want fresh at newest entity indexed_at", quiet)
	}
	if _, ok := quiet["cause"]; ok {
		t.Fatalf("quiet aged invented cause: %v", quiet)
	}
	if _, ok := quiet["next_check"]; ok {
		t.Fatalf("quiet aged attached next_check to fresh answer: %v", quiet)
	}
}

type symbolNameFallbackStore941 struct {
	content.FakePortContentStore
	entities []EntityContent
}

func (s symbolNameFallbackStore941) SearchEntitiesByName(context.Context, string, string, string, int) ([]EntityContent, error) {
	return s.entities, nil
}

func TestFindSymbolNameFallbackFreshnessPolicy941(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 10, 30, 20, 13, 20, 0, time.UTC)
	store := symbolNameFallbackStore941{
		entities: []EntityContent{
			{EntityID: "e1", RepoID: "repo-1", RelativePath: "a.go", EntityType: "Function", EntityName: "Foo", StartLine: 1, EndLine: 5, IndexedAt: indexedAt},
		},
	}

	call := func(now time.Time) map[string]any {
		mux := http.NewServeMux()
		(&CodeHandler{
			Content: store,
			Profile: ProfileLocalAuthoritative,
			Now:     func() time.Time { return now },
		}).Mount(mux)
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/symbols/search", bytes.NewBufferString(`{"symbol":"Foo","repo_id":"repo-1","match_mode":"exact"}`))
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
		}
		var env map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return env["truth"].(map[string]any)["freshness"].(map[string]any)
	}

	fresh := call(indexedAt.Add(time.Hour))
	if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-10-30T20:13:20Z" {
		t.Fatalf("fallback fresh = %v, want fresh at indexed_at", fresh)
	}

	quiet := call(indexedAt.Add(60 * 24 * time.Hour))
	if quiet["state"] != "fresh" || quiet["observed_at"] != "2026-10-30T20:13:20Z" {
		t.Fatalf("fallback quiet aged = %v, want fresh at indexed_at", quiet)
	}
	if _, ok := quiet["cause"]; ok {
		t.Fatalf("fallback quiet aged invented cause: %v", quiet)
	}
	if _, ok := quiet["next_check"]; ok {
		t.Fatalf("fallback quiet aged attached next_check to fresh answer: %v", quiet)
	}
}
