// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestFindChangeSurfaceEmptyPageSetsHasMoreFalse proves
// POST /api/v0/impact/change-surface sets pagination.has_more=false whenever
// count==0 and next_offset==null, even if the raw upstream traversal saturated
// before post-read filtering dropped every row (eshu#13597).
func TestFindChangeSurfaceEmptyPageSetsHasMoreFalse(t *testing.T) {
	t.Parallel()

	graph := &legacyChangeSurfaceGraph{
		handler: func(cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "MATCH (n:Workload {id:") {
				return []map[string]any{{"id": "workload:orders", "name": "orders", "labels": []any{"Workload"}}}, nil
			}
			if strings.Contains(cypher, "relationships(path)") {
				// Return limit+1 raw rows so rawTruncated is true, but every
				// row fails post-read environment filtering, leaving impacted=[].
				rows := make([]map[string]any, 3)
				for i := range rows {
					rows[i] = map[string]any{
						"id":          "repo:" + string(rune('a'+i)),
						"name":        "r" + string(rune('a'+i)),
						"labels":      []any{"Repository"},
						"environment": "staging",
						"depth":       int64(1),
						"rels":        []any{map[string]any{"type": "DEFINES", "properties": map[string]any{}}},
					}
				}
				return rows, nil
			}
			return nil, nil
		},
	}

	handler := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/impact/change-surface",
		bytes.NewBufferString(`{"kind":"service","target":"orders","environment":"prod","limit":2}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	handler.findChangeSurface(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeLegacyChangeSurfaceData(t, rec)
	if got := data["count"]; got != float64(0) {
		t.Fatalf("count = %#v, want 0", got)
	}
	if data["next_offset"] != nil {
		t.Fatalf("next_offset = %#v, want nil", data["next_offset"])
	}
	pg, ok := data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination missing: %#v", data["pagination"])
	}
	if pg["has_more"] != false {
		t.Fatalf("pagination.has_more = %#v, want false on empty page with next_offset=null", pg["has_more"])
	}
	if pg["total_pages"] != float64(0) {
		t.Fatalf("pagination.total_pages = %#v, want 0", pg["total_pages"])
	}
	if pg["total_count_accuracy"] != string(pagination.AccuracyLowerBound) {
		t.Fatalf("pagination.total_count_accuracy = %#v, want %q on saturated empty page", pg["total_count_accuracy"], pagination.AccuracyLowerBound)
	}
}
