// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contentread

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// #10611: every unscoped file answer carries documents_not_searched_state,
// derived purely from the integer: exact for 0 (including an empty exact
// page), partial for a positive count, unknown for the -1 count-cancelled
// sentinel whose provenance TestSearchCancelledCountReportsUnknownWithoutTouchingOverrun
// pins in the walk. The integer assertions above stay the no-breaking-change
// proof: this test only adds the label beside them.
func TestSearchFilesUnscopedSurfacesDocumentsNotSearchedState(t *testing.T) {
	t.Parallel()

	partial := &querycontract.SearchPartial{
		Reason:             querycontract.SearchPartialCandidateBudgetExceeded,
		RowsScannedInOrder: 7700,
		RowsMatched:        1,
		Cursor:             querycontract.SearchCursor{RepoID: "r9", RelativePath: "z.go"},
		BudgetMS:           800,
		ElapsedMS:          790,
		Hint:               querycontract.SearchPartialHint,
	}
	for _, tc := range []struct {
		name        string
		page        querycontract.FileSearchPage
		wantInteger int64
		wantState   string
	}{
		{
			name:        "exact empty page reads exact",
			page:        querycontract.FileSearchPage{},
			wantInteger: 0,
			wantState:   querycontract.DocumentsNotSearchedExact,
		},
		{
			name: "partial page reads partial",
			page: querycontract.FileSearchPage{
				Files:                []querycontract.FileContent{{RepoID: "r1", RelativePath: "a.go"}},
				Partial:              partial,
				DocumentsNotSearched: 139369,
			},
			wantInteger: 139369,
			wantState:   querycontract.DocumentsNotSearchedPartial,
		},
		{
			name: "cancelled count reads unknown",
			page: querycontract.FileSearchPage{
				Files:                []querycontract.FileContent{{RepoID: "r1", RelativePath: "a.go"}},
				Partial:              partial,
				DocumentsNotSearched: -1,
			},
			wantInteger: -1,
			wantState:   querycontract.DocumentsNotSearchedUnknown,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			store := &unscopedSearchStore{page: tc.page}
			h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}

			rec, env := postFileSearch(t, h, context.Background(), `{"query":"render"}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
			}
			if env.Data.DocumentsNotSearched != tc.wantInteger {
				t.Fatalf("data.documents_not_searched = %d, want %d", env.Data.DocumentsNotSearched, tc.wantInteger)
			}
			if env.Data.DocumentsNotSearchedState != tc.wantState {
				t.Fatalf("data.documents_not_searched_state = %q, want %q", env.Data.DocumentsNotSearchedState, tc.wantState)
			}
			var raw map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("decode raw envelope: %v", err)
			}
			data, _ := raw["data"].(map[string]any)
			state, present := data["documents_not_searched_state"]
			if !present {
				t.Fatal("data.documents_not_searched_state is absent, want it always present on an unscoped file answer")
			}
			if state != tc.wantState {
				t.Fatalf("raw data.documents_not_searched_state = %v, want %q", state, tc.wantState)
			}
		})
	}
}

// #7975: a nonzero count without a partial marker still demotes the truth
// and carries a reason, so no implementation can emit a reasonless partial.
func TestSearchFilesUnscopedUnmarkedSkippedRowsCarryAReason(t *testing.T) {
	t.Parallel()

	store := &unscopedSearchStore{page: querycontract.FileSearchPage{
		Files:                []querycontract.FileContent{{RepoID: "r1", RelativePath: "a.go"}},
		DocumentsNotSearched: 7,
	}}
	h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}

	rec, env := postFileSearch(t, h, context.Background(), `{"query":"render"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if env.Truth.Level != querycontract.TruthLevelPartial || !env.Truth.Truncated ||
		env.Truth.Reason != querycontract.SearchPartialCandidateBudgetExceeded {
		t.Fatalf("truth = %+v, want partial/truncated with candidate_budget_exceeded reason", env.Truth)
	}
}

func postContentEnvelope(t *testing.T, h *ContentHandler, ctx context.Context, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	mux := http.NewServeMux()
	h.Mount(mux)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var raw map[string]any
	if len(rec.Body.Bytes()) > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode envelope: %v; body = %s", err, rec.Body.String())
		}
	}
	return rec, raw
}

func TestSearchFilesGroupByRepoIDContracts(t *testing.T) {
	t.Parallel()

	t.Run("happy path omits results and uses derived truth", func(t *testing.T) {
		t.Parallel()
		store := &unscopedSearchStore{
			groupPage: querycontract.FileSearchGroupPage{
				Groups: []querycontract.RepoContentMatchGroup{
					{RepoID: "repo-2", RepoName: "infra", MatchCount: 15},
					{RepoID: "repo-1", MatchCount: 4},
				},
				More: true,
			},
		}
		h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}
		rec, raw := postContentEnvelope(t, h, context.Background(), "/api/v0/content/files/search", `{"query":"terraform","group_by":"repo_id"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		if store.groupCalls != 1 || store.gotArg.limit != 50 || len(store.gotArg.repoIDs) != 0 {
			t.Fatalf("groupCalls=%d gotArg=%+v", store.groupCalls, store.gotArg)
		}
		data := raw["data"].(map[string]any)
		if _, hasResults := data["results"]; hasResults {
			t.Fatalf("grouped response must omit results, got %s", rec.Body.String())
		}
		if data["group_by"] != "repo_id" || data["count"] != float64(2) || data["limit"] != float64(50) || data["truncated"] != true || data["source_backend"] != "postgres_content_store" {
			t.Fatalf("unexpected data = %+v", data)
		}
		if data["documents_not_searched"] != float64(0) || data["documents_not_searched_state"] != "exact" {
			t.Fatalf("unscoped grouped happy path must carry exact documents_not_searched=0/state=exact, got %+v", data)
		}
		truth := raw["truth"].(map[string]any)
		if truth["basis"] != "content_index" || truth["level"] != "derived" {
			t.Fatalf("truth = %+v, want content_index + derived", truth)
		}
	})

	t.Run("timeout sets partial truth and unknown documents_not_searched", func(t *testing.T) {
		t.Parallel()
		store := &unscopedSearchStore{
			groupPage: querycontract.FileSearchGroupPage{
				Groups: []querycontract.RepoContentMatchGroup{},
				Partial: &querycontract.SearchPartial{
					Reason:    querycontract.SearchPartialCandidateBudgetExceeded,
					BudgetMS:  2000,
					ElapsedMS: 2010,
					Hint:      querycontract.SearchPartialNoProgressHint,
				},
				DocumentsNotSearched: -1,
			},
		}
		h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}
		rec, raw := postContentEnvelope(t, h, context.Background(), "/api/v0/content/files/search", `{"query":"import","group_by":"repo_id"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		data := raw["data"].(map[string]any)
		if data["truncated"] != true || data["partial"] == nil || data["documents_not_searched"] != float64(-1) || data["documents_not_searched_state"] != "unknown" {
			t.Fatalf("unexpected partial grouped data = %+v", data)
		}
		truth := raw["truth"].(map[string]any)
		if truth["level"] != "partial" || truth["truncated"] != true || truth["reason"] != "candidate_budget_exceeded" {
			t.Fatalf("truth = %+v, want partial truncated candidate_budget_exceeded", truth)
		}
	})

	t.Run("scoped explicit repo allows non-trigram pattern", func(t *testing.T) {
		t.Parallel()
		store := &unscopedSearchStore{
			groupPage: querycontract.FileSearchGroupPage{
				Groups: []querycontract.RepoContentMatchGroup{{RepoID: "repo-1", MatchCount: 2}},
			},
		}
		h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}
		rec, raw := postContentEnvelope(t, h, context.Background(), "/api/v0/content/files/search", `{"repo_id":"repo-1","query":"go","group_by":"repo_id"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		if len(store.gotArg.repoIDs) != 1 || store.gotArg.repoIDs[0] != "repo-1" {
			t.Fatalf("repoIDs = %v, want [repo-1]", store.gotArg.repoIDs)
		}
		data := raw["data"].(map[string]any)
		if _, hasCount := data["documents_not_searched"]; hasCount {
			t.Fatalf("scoped grouped exact response must omit documents_not_searched: %+v", data)
		}
	})

	t.Run("empty access grant returns fallback truth without DB read", func(t *testing.T) {
		t.Parallel()
		store := &unscopedSearchStore{}
		h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}
		ctx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
			Mode:        auth.AuthModeScoped,
			TenantID:    "t1",
			WorkspaceID: "w1",
		})
		rec, raw := postContentEnvelope(t, h, ctx, "/api/v0/content/files/search", `{"query":"terraform","group_by":"repo_id"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		if store.groupCalls != 0 {
			t.Fatalf("empty grant called SearchFilesGrouped %d times", store.groupCalls)
		}
		data := raw["data"].(map[string]any)
		if _, hasResults := data["results"]; hasResults {
			t.Fatalf("grouped empty grant must omit results: %+v", data)
		}
		if data["group_by"] != "repo_id" || data["count"] != float64(0) || data["truncated"] != false {
			t.Fatalf("data = %+v", data)
		}
		truth := raw["truth"].(map[string]any)
		if truth["level"] != "fallback" {
			t.Fatalf("truth = %+v, want level=fallback", truth)
		}
	})
}

func TestSearchFilesOrderUnorderedContracts(t *testing.T) {
	t.Parallel()

	t.Run("complete inside budget emits derived truth and unordered reason", func(t *testing.T) {
		t.Parallel()
		store := &unscopedSearchStore{
			unorderedPg: querycontract.FileSearchPage{
				Files:                []querycontract.FileContent{{RepoID: "r2", RelativePath: "b.tf"}},
				More:                 false,
				DocumentsNotSearched: 0,
			},
		}
		h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}
		rec, raw := postContentEnvelope(t, h, context.Background(), "/api/v0/content/files/search", `{"query":"duckdb","order":"unordered"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		if store.unordCalls != 1 {
			t.Fatalf("unordCalls = %d, want 1", store.unordCalls)
		}
		data := raw["data"].(map[string]any)
		if data["order"] != "unordered" || data["truncated"] != false || data["documents_not_searched"] != float64(0) || data["documents_not_searched_state"] != "exact" {
			t.Fatalf("data = %+v", data)
		}
		truth := raw["truth"].(map[string]any)
		if truth["level"] != "derived" || truth["basis"] != "content_index" || truth["reason"] != "resolved from bounded unordered trigram file content search; row order is unspecified and not cursor-resumable" {
			t.Fatalf("truth = %+v", truth)
		}
	})

	t.Run("early stop truncated sets unknown and partial truth", func(t *testing.T) {
		t.Parallel()
		store := &unscopedSearchStore{
			unorderedPg: querycontract.FileSearchPage{
				Files:                []querycontract.FileContent{{RepoID: "r2", RelativePath: "b.tf"}},
				More:                 true,
				DocumentsNotSearched: -1,
			},
		}
		h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}
		rec, raw := postContentEnvelope(t, h, context.Background(), "/api/v0/content/files/search", `{"query":"terraform","order":"unordered","limit":1}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		data := raw["data"].(map[string]any)
		if data["order"] != "unordered" || data["truncated"] != true || data["documents_not_searched"] != float64(-1) || data["documents_not_searched_state"] != "unknown" {
			t.Fatalf("data = %+v", data)
		}
		truth := raw["truth"].(map[string]any)
		if truth["level"] != "partial" || truth["truncated"] != true || truth["reason"] != "resolved from bounded unordered trigram file content search; stopped at limit before exhausting matching documents; row order is unspecified and not cursor-resumable" {
			t.Fatalf("truth = %+v, want partial truncated non-timeout unordered stop reason", truth)
		}
		if truth["reason"] == "candidate_budget_exceeded" {
			t.Fatalf("completed limit+1 unordered page must not emit candidate_budget_exceeded: %+v", truth)
		}
	})

	t.Run("timeout sets non-resumable partial", func(t *testing.T) {
		t.Parallel()
		store := &unscopedSearchStore{
			unorderedPg: querycontract.FileSearchPage{
				Files: []querycontract.FileContent{},
				Partial: &querycontract.SearchPartial{
					Reason: querycontract.SearchPartialCandidateBudgetExceeded,
					Hint:   querycontract.SearchPartialNoProgressHint,
				},
				DocumentsNotSearched: -1,
			},
		}
		h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}
		rec, raw := postContentEnvelope(t, h, context.Background(), "/api/v0/content/files/search", `{"query":"terraform","order":"unordered"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		data := raw["data"].(map[string]any)
		if data["order"] != "unordered" || data["truncated"] != true || data["partial"] == nil {
			t.Fatalf("data = %+v", data)
		}
		truth := raw["truth"].(map[string]any)
		if truth["level"] != "partial" || truth["truncated"] != true || truth["reason"] != "candidate_budget_exceeded" {
			t.Fatalf("truth = %+v", truth)
		}
	})
}

func TestSearchFilesGroupByAndOrderRejectInvalidArguments(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		path     string
		body     string
		wantCode string
	}{
		{"invalid group_by", "/api/v0/content/files/search", `{"query":"render","group_by":"language"}`, "invalid_argument"},
		{"group_by with cursor", "/api/v0/content/files/search", `{"query":"render","group_by":"repo_id","cursor":{"repo_id":"r1","relative_path":"a.go"}}`, "invalid_argument"},
		{"group_by with empty cursor", "/api/v0/content/files/search", `{"query":"render","group_by":"repo_id","cursor":{}}`, "invalid_argument"},
		{"group_by with order unordered", "/api/v0/content/files/search", `{"query":"render","group_by":"repo_id","order":"unordered"}`, "invalid_argument"},
		{"group_by with rank_cursor", "/api/v0/content/files/search", `{"query":"render","group_by":"repo_id","rank_cursor":"start"}`, "rank_cursor_unsupported"},
		{"unscoped group_by without trigram", "/api/v0/content/files/search", `{"query":"ab","group_by":"repo_id"}`, "invalid_argument"},
		{"unscoped group_by wildcard break without trigram", "/api/v0/content/files/search", `{"query":"db_","group_by":"repo_id"}`, "invalid_argument"},
		{"invalid order", "/api/v0/content/files/search", `{"query":"render","order":"random"}`, "invalid_argument"},
		{"unordered with cursor", "/api/v0/content/files/search", `{"query":"render","order":"unordered","cursor":{"repo_id":"r1"}}`, "invalid_argument"},
		{"unordered with empty cursor", "/api/v0/content/files/search", `{"query":"render","order":"unordered","cursor":{}}`, "invalid_argument"},
		{"unordered with offset", "/api/v0/content/files/search", `{"query":"render","order":"unordered","offset":5}`, "invalid_argument"},
		{"scoped unordered with budget_ms", "/api/v0/content/files/search", `{"repo_id":"r1","query":"render","order":"unordered","budget_ms":500}`, ""},
		{"entities reject group_by", "/api/v0/content/entities/search", `{"query":"render","group_by":"repo_id"}`, "invalid_argument"},
		{"entities reject invalid order", "/api/v0/content/entities/search", `{"query":"render","order":"random"}`, "invalid_argument"},
		{"entities unordered with cursor", "/api/v0/content/entities/search", `{"query":"render","order":"unordered","cursor":{"repo_id":"r1","entity_id":"e1"}}`, "invalid_argument"},
		{"entities reject language", "/api/v0/content/entities/search", `{"query":"render","language":"go"}`, "invalid_argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &unscopedSearchStore{}
			h := &ContentHandler{Content: store, Profile: querycontract.ProfileLocalAuthoritative}
			rec, raw := postContentEnvelope(t, h, context.Background(), tc.path, tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
			if tc.wantCode != "" {
				errObj, _ := raw["error"].(map[string]any)
				if errObj == nil || errObj["code"] != tc.wantCode {
					t.Fatalf("error = %v, want code %q; body = %s", raw["error"], tc.wantCode, rec.Body.String())
				}
			}
		})
	}
}
