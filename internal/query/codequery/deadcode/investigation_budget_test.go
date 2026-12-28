// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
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

// TestHandleDeadCodeInvestigationBudgetPaginationLosslessAndNoDanglingPointers
// proves F1 + F2:
//   - F1: when budget trimming drops active candidates from an interleaved
//     cleanup_ready + ambiguous stream, it drops strictly from the tail of the
//     unified active stream so following next_offset across pages visits every
//     active candidate with zero skips and zero duplicates.
//   - F2: when Step 2 (dedupe root_policy) and Step 4 (drop analysis catalog
//     lists) both run, every *_shipped_at pointer remaining in root_policy
//     resolves to an existing key in analysis.
func TestHandleDeadCodeInvestigationBudgetPaginationLosslessAndNoDanglingPointers(t *testing.T) {
	t.Parallel()

	const totalActive = 12
	entities := make(map[string]deadcode.EntityContent, totalActive)
	rows := make([]map[string]any, 0, totalActive)
	expectedIDs := make([]string, 0, totalActive)
	longDir := strings.Repeat("nested_", 500) // ~3.5 KiB per candidate path (~7 KiB with source_handle)

	for i := range totalActive {
		var id, name, lang, relPath string
		var meta map[string]any
		if i%2 == 0 {
			id = fmt.Sprintf("go-cleanup-%02d", i)
			name = fmt.Sprintf("unusedHelper%02d", i)
			lang = "go"
			relPath = fmt.Sprintf("internal/%s/helper_%02d.go", longDir, i)
			meta = map[string]any{"visibility": "private"}
		} else {
			id = fmt.Sprintf("js-ambig-%02d", i)
			name = fmt.Sprintf("renderItem%02d", i)
			lang = "javascript"
			relPath = fmt.Sprintf("web/%s/item_%02d.js", longDir, i)
			meta = map[string]any{"exactness_blockers": []string{"dynamic_dispatch_unresolved"}}
		}
		expectedIDs = append(expectedIDs, id)
		entities[id] = deadcode.EntityContent{
			EntityID:     id,
			RepoID:       "repo-mixed",
			RelativePath: relPath,
			EntityType:   "Function",
			EntityName:   name,
			StartLine:    1,
			EndLine:      20,
			Language:     lang,
			SourceCache:  fmt.Sprintf("func %s() {}", name),
			Metadata:     meta,
		}
		rows = append(rows, deadCodeInvestigationRow(id, name, lang, relPath, 1, 20))
	}

	store := &contentCandidateDeadCodeStore{
		fakeDeadCodeContentStore: fakeDeadCodeContentStore{
			FakePortContentStore: content.FakePortContentStore{
				Coverage: deadcode.RepositoryContentCoverage{
					Available:   true,
					FileCount:   200,
					EntityCount: 800,
					Languages: []querycontract.RepositoryLanguageCount{
						{Language: "go", FileCount: 100},
						{Language: "javascript", FileCount: 100},
					},
				},
				Repositories: []querycontract.RepositoryCatalogEntry{{ID: "repo-mixed", Name: "mixed"}},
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

	seen := map[string]int{}
	collected := make([]string, 0, totalActive)
	offset := 0
	var page1Data map[string]any
	for page := range 10 {
		body := fmt.Sprintf(`{"repo_id":"mixed","limit":%d,"offset":%d}`, totalActive, offset)
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/dead-code/investigate", bytes.NewBufferString(body))
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("page %d status = %d, want 200; body = %s", page, w.Code, w.Body.String())
		}
		if w.Body.Len() > 65536 {
			t.Fatalf("page %d response = %d bytes, want <= 65536", page, w.Body.Len())
		}
		var env querycontract.ResponseEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("page %d unmarshal envelope: %v", page, err)
		}
		data, _ := env.Data.(map[string]any)
		if page == 0 {
			page1Data = data
			if !querycontract.BoolVal(data, "budget_truncated") {
				t.Fatalf("page 0 budget_truncated = %v, want true so active trimming is exercised", data["budget_truncated"])
			}
			// Verify F5: no duplicate sections in truth.omissions.
			if env.Truth != nil {
				seenOmissions := map[string]bool{}
				for _, o := range env.Truth.Omissions {
					if seenOmissions[o.Section] {
						t.Fatalf("duplicate truth omission section %q in %#v", o.Section, env.Truth.Omissions)
					}
					seenOmissions[o.Section] = true
				}
			}
		}

		buckets := requireDeadCodeInvestigationMap(t, data, "candidate_buckets")
		for _, bucketKey := range []string{"cleanup_ready", "ambiguous"} {
			for _, item := range requireDeadCodeInvestigationSlice(t, buckets, bucketKey) {
				row, _ := item.(map[string]any)
				id := querycontract.StringVal(row, "entity_id")
				seen[id]++
				collected = append(collected, id)
			}
		}

		nextRaw, hasNext := data["next_offset"]
		if !hasNext || nextRaw == nil {
			break
		}
		nextOff := int(nextRaw.(float64))
		if nextOff <= offset {
			t.Fatalf("page %d next_offset = %d did not advance past offset %d", page, nextOff, offset)
		}
		offset = nextOff
	}

	// Verify F1: exact set of active entities, zero skips, zero duplicates.
	for id, count := range seen {
		if count != 1 {
			t.Errorf("entity %q returned %d times across pages, want 1", id, count)
		}
	}
	slices.Sort(collected)
	slices.Sort(expectedIDs)
	if !slices.Equal(collected, expectedIDs) {
		t.Errorf("collected active entities = %v, want exact %v", collected, expectedIDs)
	}

	// Verify F2: every *_shipped_at pointer in page 1 root_policy resolves in analysis.
	rootPolicy := requireDeadCodeInvestigationMap(t, page1Data, "root_policy")
	analysis := requireDeadCodeInvestigationMap(t, page1Data, "analysis")
	if !querycontract.BoolVal(analysis, "catalog_lists_omitted_for_budget") {
		t.Fatalf("expected Step 4 catalog_lists_omitted_for_budget=true on oversized page 1; analysis keys=%v", analysis)
	}
	for k, v := range rootPolicy {
		if !strings.HasSuffix(k, "_shipped_at") {
			continue
		}
		targetKey := strings.TrimSuffix(k, "_shipped_at")
		if v == "analysis" {
			if _, exists := analysis[targetKey]; !exists {
				t.Errorf("dangling root_policy pointer %q=%q: analysis[%q] does not exist", k, v, targetKey)
			}
		}
	}
}

// TestHandleDeadCodeInvestigationBudgetClearsStaleCoverageNextOffset proves F5:
// when budget trimming reduces activeReturned to 0 so next_offset becomes nil,
// coverage.next_offset must be removed rather than retaining the stale pre-trim
// offset.
func TestHandleDeadCodeInvestigationBudgetClearsStaleCoverageNextOffset(t *testing.T) {
	t.Parallel()

	hugePath := fmt.Sprintf("web/src/%s.js", strings.Repeat("segment_", 9000)) // ~72 KiB single row
	entities := map[string]deadcode.EntityContent{
		"huge-0": {
			EntityID: "huge-0", RepoID: "repo-huge", RelativePath: hugePath,
			EntityType: "Function", EntityName: "hugeFn0", StartLine: 1, EndLine: 5,
			Language: "javascript", SourceCache: "function hugeFn0() {}",
		},
		"huge-1": {
			EntityID: "huge-1", RepoID: "repo-huge", RelativePath: "web/src/small.js",
			EntityType: "Function", EntityName: "smallFn1", StartLine: 1, EndLine: 5,
			Language: "javascript", SourceCache: "function smallFn1() {}",
		},
	}
	rows := []map[string]any{
		deadCodeInvestigationRow("huge-0", "hugeFn0", "javascript", hugePath, 1, 5),
		deadCodeInvestigationRow("huge-1", "smallFn1", "javascript", "web/src/small.js", 1, 5),
	}
	store := &contentCandidateDeadCodeStore{
		fakeDeadCodeContentStore: fakeDeadCodeContentStore{
			FakePortContentStore: content.FakePortContentStore{
				Coverage: deadcode.RepositoryContentCoverage{
					Available: true, FileCount: 2, EntityCount: 2,
					Languages: []querycontract.RepositoryLanguageCount{{Language: "javascript", FileCount: 2}},
				},
				Repositories: []querycontract.RepositoryCatalogEntry{{ID: "repo-huge", Name: "huge"}},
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
		bytes.NewBufferString(`{"repo_id":"huge","limit":1,"offset":0}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
	}
	data := testutil.DecodeEnvelopeData(t, w.Body.Bytes())
	if data["next_offset"] != nil {
		t.Fatalf("data.next_offset = %#v, want nil when activeReturned == 0", data["next_offset"])
	}
	cov := requireDeadCodeInvestigationMap(t, data, "coverage")
	if val, exists := cov["next_offset"]; exists {
		t.Fatalf("coverage.next_offset = %#v, want absent when next_offset is nil", val)
	}
}
