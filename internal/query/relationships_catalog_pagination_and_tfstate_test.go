// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestRelationshipEdgesCursorCurrentPageProgression(t *testing.T) {
	t.Parallel()

	pageIdx := 0
	handler := &InfraHandler{
		Profile: ProfileLocalAuthoritative,
		Neo4j: fakeGraphReader{
			run: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
				pageIdx++
				if pageIdx <= 2 {
					return []map[string]any{
						{"cursor_source_key": "fn:a", "cursor_target_key": "fn:b", "source_id": "fn:a", "source_name": "a", "target_id": "fn:b", "target_name": "b"},
						{"cursor_source_key": "fn:c", "cursor_target_key": "fn:d", "source_id": "fn:c", "source_name": "c", "target_id": "fn:d", "target_name": "d"},
					}, nil
				}
				return []map[string]any{
					{"cursor_source_key": "fn:e", "cursor_target_key": "fn:f", "source_id": "fn:e", "source_name": "e", "target_id": "fn:f", "target_name": "f"},
				}, nil
			},
		},
	}

	post := func(cursor string) (int, string) {
		body := map[string]any{"verb": "CALLS", "limit": 1}
		if cursor != "" {
			body["cursor"] = cursor
		}
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/edges", bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		handler.getRelationshipEdges(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		var resp struct {
			NextCursor string `json:"next_cursor"`
			Pagination struct {
				CurrentPage int `json:"current_page"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return resp.Pagination.CurrentPage, resp.NextCursor
	}

	p1, c2 := post("")
	if p1 != 1 || c2 == "" {
		t.Fatalf("page 1 = (%d, %q), want (1, non-empty)", p1, c2)
	}
	p2, c3 := post(c2)
	if p2 != 2 || c3 == "" {
		t.Fatalf("page 2 = (%d, %q), want (2, non-empty)", p2, c3)
	}
	p3, _ := post(c3)
	if p3 != 3 {
		t.Fatalf("page 3 = %d, want 3", p3)
	}

	legacyCursor, err := pagination.EncodeRelationshipEdgeCursor(pagination.RelationshipEdgeCursor{
		Verb: "CALLS", SourceLabel: "Function", SourceKey: "fn:a", TargetKey: "fn:b",
	})
	if err != nil {
		t.Fatalf("encode legacy cursor: %v", err)
	}
	pLegacy, _ := post(legacyCursor)
	if pLegacy != 0 {
		t.Fatalf("legacy cursor current_page = %d, want 0", pLegacy)
	}
}

// TestRelationshipEdgesRejectsOversizedCursorPage is the F1 regression at the
// HTTP layer: hostile page counters answer 400 before any graph read.
func TestRelationshipEdgesRejectsOversizedCursorPage(t *testing.T) {
	t.Parallel()

	graphCalls := 0
	handler := &InfraHandler{
		Profile: ProfileLocalAuthoritative,
		Neo4j: fakeGraphReader{run: func(context.Context, string, map[string]any) ([]map[string]any, error) {
			graphCalls++
			return nil, nil
		}},
	}
	rawToken := func(raw string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(raw))
	}
	for _, tc := range []struct{ name, raw string }{
		{"page MaxInt64", `{"v":1,"verb":"CALLS","source_label":"Function","source_key":"a","target_key":"b","page":9223372036854775807}`},
		{"page cap+1", `{"v":1,"verb":"CALLS","source_label":"Function","source_key":"a","target_key":"b","page":1000001}`},
		{"seen cap+1", `{"v":1,"verb":"CALLS","source_label":"Function","source_key":"a","target_key":"b","page":2,"seen":1000000001}`},
	} {
		body, _ := json.Marshal(map[string]any{"verb": "CALLS", "limit": 1, "cursor": rawToken(tc.raw)})
		req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/edges", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.getRelationshipEdges(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400 (body=%s)", tc.name, rec.Code, rec.Body.String())
		}
	}
	if graphCalls != 0 {
		t.Fatalf("rejected cursors ran %d graph reads, want 0", graphCalls)
	}
}

// TestRelationshipEdgesMixedLimitTotalCount is the F3 regression at the HTTP
// layer: limit=1 then limit=200 over a 4-edge corpus reports current_page 2
// and total_count 4, never the (page-1)*limit overstatement.
func TestRelationshipEdgesMixedLimitTotalCount(t *testing.T) {
	t.Parallel()

	edge := func(src, dst string) map[string]any {
		return map[string]any{"cursor_source_key": src, "cursor_target_key": dst, "source_id": src, "source_name": src, "target_id": dst, "target_name": dst}
	}
	calls := 0
	handler := &InfraHandler{
		Profile: ProfileLocalAuthoritative,
		Neo4j: fakeGraphReader{run: func(context.Context, string, map[string]any) ([]map[string]any, error) {
			calls++
			if calls == 1 {
				return []map[string]any{edge("fn:a", "fn:b"), edge("fn:c", "fn:d")}, nil
			}
			return []map[string]any{edge("fn:c", "fn:d"), edge("fn:e", "fn:f"), edge("fn:g", "fn:h")}, nil
		}},
	}
	post := func(limit int, cursor string) (page, total, pages int, next string) {
		body := map[string]any{"verb": "CALLS", "limit": limit}
		if cursor != "" {
			body["cursor"] = cursor
		}
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/edges", bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		handler.getRelationshipEdges(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		var resp struct {
			NextCursor string `json:"next_cursor"`
			Pagination struct {
				CurrentPage int `json:"current_page"`
				TotalCount  int `json:"total_count"`
				TotalPages  int `json:"total_pages"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return resp.Pagination.CurrentPage, resp.Pagination.TotalCount, resp.Pagination.TotalPages, resp.NextCursor
	}

	p1, total1, _, c2 := post(1, "")
	if p1 != 1 || total1 > 4 || c2 == "" {
		t.Fatalf("page 1 = (page %d, total %d), want (1, <=4) with cursor", p1, total1)
	}
	decoded, err := pagination.DecodeRelationshipEdgeCursor(c2, "CALLS", "", []string{"Function"})
	if err != nil || decoded.Page != 2 || decoded.Seen != 1 {
		t.Fatalf("next cursor = %+v err = %v, want Page=2 Seen=1", decoded, err)
	}
	p2, total2, pages2, _ := post(200, c2)
	if p2 != 2 || total2 != 4 || pages2 < p2 {
		t.Fatalf("page 2 = (page %d, total %d, pages %d), want (2, 4, >=2)", p2, total2, pages2)
	}
}

func TestRelationshipEdgesTFStateVerbsUnscopedAndScoped(t *testing.T) {
	t.Parallel()

	cases := []struct {
		verb            string
		wantSourceLabel string
		wantCloudGuard  bool
		wantTargetScope bool
	}{
		{verb: "APPLIED_AS", wantSourceLabel: "TerraformStateResource", wantCloudGuard: true},
		{verb: "READS_CLOUD_RESOURCE", wantSourceLabel: "TerraformStateResource", wantCloudGuard: true},
		{verb: "TRACKS_STATE", wantSourceLabel: "TerraformBackend", wantTargetScope: true},
	}

	for _, tc := range cases {
		t.Run(tc.verb+"/unscoped", func(t *testing.T) {
			t.Parallel()
			var seenCypher string
			handler := &InfraHandler{
				Profile: ProfileLocalAuthoritative,
				Neo4j: fakeGraphReader{
					run: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
						seenCypher = cypher
						return []map[string]any{{
							"cursor_source_key": "src:1", "cursor_target_key": "dst:1",
							"source_id": "src:1", "source_name": "src", "target_id": "dst:1", "target_name": "dst",
						}}, nil
					},
				},
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/edges", bytes.NewBufferString(`{"verb":"`+tc.verb+`","limit":10}`))
			rec := httptest.NewRecorder()
			handler.getRelationshipEdges(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
			}
			wantMatch := "MATCH (s:" + tc.wantSourceLabel + ")-[r:" + tc.verb + "]->(t)"
			if !strings.Contains(seenCypher, wantMatch) {
				t.Fatalf("cypher = %q, want %q", seenCypher, wantMatch)
			}
		})

		t.Run(tc.verb+"/scoped", func(t *testing.T) {
			t.Parallel()
			var seenCypher string
			handler := &InfraHandler{
				Profile: ProfileLocalAuthoritative,
				Neo4j: fakeGraphReader{
					run: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
						seenCypher = cypher
						return []map[string]any{}, nil
					},
				},
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/edges", bytes.NewBufferString(`{"verb":"`+tc.verb+`","limit":10}`))
			ctx := auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
				Mode:                 auth.AuthModeScoped,
				AllowedRepositoryIDs: []string{"repo:tenant-a"},
				AllowedScopeIDs:      []string{"aws:cloud:111111111111:us-east-1:s3"},
			})
			rec := httptest.NewRecorder()
			handler.getRelationshipEdges(rec, req.WithContext(ctx))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(seenCypher, "WHERE ") {
				t.Fatalf("scoped cypher missing WHERE clause:\n%s", seenCypher)
			}
			if tc.wantCloudGuard {
				if !strings.Contains(seenCypher, "'CloudResource' IN labels(t)") {
					t.Fatalf("scoped %s cypher missing CloudResource target guard:\n%s", tc.verb, seenCypher)
				}
				if !strings.Contains(seenCypher, "MATCHES_STATE") {
					t.Fatalf("scoped %s cypher missing MATCHES_STATE source guard:\n%s", tc.verb, seenCypher)
				}
				if querycontract.RelationshipVerbTargetAttributable(tc.verb) {
					t.Fatalf("RelationshipVerbTargetAttributable(%q) = true, want false for edgeScopeAttributable cloud verb", tc.verb)
				}
			}
			if tc.wantTargetScope {
				if !strings.Contains(seenCypher, "t.repo_id IN $allowed_repository_ids") || !strings.Contains(seenCypher, "MATCHES_STATE") {
					t.Fatalf("scoped %s cypher missing target endpoint scope guard:\n%s", tc.verb, seenCypher)
				}
				if !querycontract.RelationshipVerbTargetAttributable(tc.verb) {
					t.Fatalf("RelationshipVerbTargetAttributable(%q) = false, want true", tc.verb)
				}
			}
		})
	}
}
