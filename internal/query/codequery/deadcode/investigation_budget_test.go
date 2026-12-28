// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-api/internal/query/codequery/deadcode"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// TestHandleDeadCodeInvestigationEnforces64KiBByteBudget reproduces #13451:
// investigate_dead_code(limit=10) returned 149,480 B when candidates carried
// large entity metadata and static policy boilerplate was duplicated across
// root_policy and analysis. The response must stay <= 65,536 B with honest
// truncation metadata and consistent bucket counts.
func TestHandleDeadCodeInvestigationEnforces64KiBByteBudget(t *testing.T) {
	t.Parallel()

	entities := make(map[string]deadcode.EntityContent, 20)
	rows := make([]map[string]any, 0, 20)
	bulkyBlob := strings.Repeat("verbose ast parameter and expression metadata entry; ", 140)
	for i := range 10 {
		id := fmt.Sprintf("js-active-%02d", i)
		entities[id] = deadcode.EntityContent{
			EntityID:     id,
			RepoID:       "repo-web",
			RelativePath: fmt.Sprintf("src/components/widget_%02d.js", i),
			EntityType:   "Function",
			EntityName:   fmt.Sprintf("renderWidget%02d", i),
			StartLine:    10,
			EndLine:      90,
			Language:     "javascript",
			SourceCache:  fmt.Sprintf("function renderWidget%02d() {}", i),
			Metadata: map[string]any{
				"framework":          "express",
				"ast_nodes_dump":     bulkyBlob,
				"raw_parameter_tree": bulkyBlob,
				"exactness_blockers": []string{"dynamic_dispatch_unresolved"},
			},
		}
		rows = append(rows, deadCodeInvestigationRow(id, fmt.Sprintf("renderWidget%02d", i), "javascript", fmt.Sprintf("src/components/widget_%02d.js", i), 10, 90))
	}
	for i := range 10 {
		id := fmt.Sprintf("py-suppressed-%02d", i)
		entities[id] = deadcode.EntityContent{
			EntityID:     id,
			RepoID:       "repo-web",
			RelativePath: fmt.Sprintf("api/routes_%02d.py", i),
			EntityType:   "Function",
			EntityName:   fmt.Sprintf("route_%02d", i),
			StartLine:    1,
			EndLine:      25,
			Language:     "python",
			SourceCache:  "@app.route('/x')\ndef route(): pass",
			Metadata: map[string]any{
				"dead_code_root_kinds": []string{"python.flask_route_decorator"},
				"ast_nodes_dump":       bulkyBlob,
				"raw_parameter_tree":   bulkyBlob,
			},
		}
		rows = append(rows, deadCodeInvestigationRow(id, fmt.Sprintf("route_%02d", i), "python", fmt.Sprintf("api/routes_%02d.py", i), 1, 25))
	}

	store := &contentCandidateDeadCodeStore{
		fakeDeadCodeContentStore: fakeDeadCodeContentStore{
			FakePortContentStore: content.FakePortContentStore{
				Coverage: deadcode.RepositoryContentCoverage{
					Available:   true,
					FileCount:   1022,
					EntityCount: 5400,
					Languages:   []querycontract.RepositoryLanguageCount{{Language: "javascript", FileCount: 900}, {Language: "python", FileCount: 122}},
				},
				Repositories: []querycontract.RepositoryCatalogEntry{{ID: "repo-web", Name: "web"}},
			},
			entities: entities,
		},
		rows: rows,
	}
	handler := &codequery.CodeHandler{
		Profile: querycontract.ProfileLocalAuthoritative,
		Neo4j:   graph.FakeGraphReader{},
		Content: store,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/dead-code/investigate",
		bytes.NewBufferString(`{"repo_id":"web","limit":10,"offset":0}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
	}
	if w.Body.Len() > 65536 {
		t.Fatalf("investigate_dead_code(limit=10) response = %d bytes, want <= 65536 bytes", w.Body.Len())
	}
	data := testutil.DecodeEnvelopeData(t, w.Body.Bytes())
	if !querycontract.BoolVal(data, "budget_truncated") {
		t.Fatalf("budget_truncated = %v, want true when oversized payload was compacted", data["budget_truncated"])
	}
	buckets := requireDeadCodeInvestigationMap(t, data, "candidate_buckets")
	counts := requireDeadCodeInvestigationMap(t, data, "bucket_counts")
	for _, key := range []string{"cleanup_ready", "ambiguous", "suppressed"} {
		shipped := len(requireDeadCodeInvestigationSlice(t, buckets, key))
		if got := querycontract.IntVal(counts, key); got != shipped {
			t.Fatalf("bucket_counts.%s = %d, want shipped len %d", key, got, shipped)
		}
	}
}
