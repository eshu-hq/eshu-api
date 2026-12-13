// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// waveCEcoGraphFake models indexed vs stub repos, multi-org slugs, keyset
// pagination, and multi-verb/multi-tool edges for GET /api/v0/ecosystem/dependency-graph.
type waveCEcoGraphFake struct {
	mu    sync.Mutex
	stmts []string
}

func (f *waveCEcoGraphFake) NewReadSession(context.Context) graphread.Session {
	return waveCEcoSession{f: f}
}

func (f *waveCEcoGraphFake) Close(context.Context) error { return nil }

type waveCEcoSession struct{ f *waveCEcoGraphFake }

func (waveCEcoSession) Close(context.Context) error { return nil }

func (s waveCEcoSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	s.f.stmts = append(s.f.stmts, cypher)
	s.f.mu.Unlock()

	type repoRow struct {
		id, name, slug string
		stub           bool
	}
	allRepos := []repoRow{
		{id: "repository:r_wc_01", name: "alpha-api", slug: "acme/alpha-api"},
		{id: "repository:r_wc_02", name: "beta-lib", slug: "acme/beta-lib"},
		{id: "repository:r_wc_03", name: "gamma-xrd", slug: "acme/gamma-xrd"},
		{id: "repository:r_wc_04", name: "other-svc", slug: "other/other-svc"},
		{id: "repository:r_wc_05", name: "unindexed-stub", slug: "acme/unindexed-stub", stub: true},
	}

	excludeStubs := strings.Contains(cypher, "evidence_source")
	orgPrefix, _ := params["org_prefix"].(string)
	filter := func() []repoRow {
		var out []repoRow
		for _, r := range allRepos {
			if excludeStubs && r.stub {
				continue
			}
			if orgPrefix != "" && !strings.HasPrefix(strings.ToLower(r.slug), orgPrefix) {
				continue
			}
			out = append(out, r)
		}
		return out
	}

	switch {
	case strings.Contains(cypher, "RETURN count(r) AS total_count"):
		return []map[string]any{{"total_count": int64(len(filter()))}}, nil

	case strings.Contains(cypher, "RETURN r.id AS id"):
		cursorName, hasCursor := params["cursor_name"].(string)
		cursorID, _ := params["cursor_id"].(string)
		limit, _ := params["limit"].(int)
		var rows []map[string]any
		for _, r := range filter() {
			if hasCursor && (r.name < cursorName || (r.name == cursorName && r.id <= cursorID)) {
				continue
			}
			rows = append(rows, map[string]any{"id": r.id, "name": r.name, "repo_slug": r.slug})
			if limit > 0 && len(rows) >= limit {
				break
			}
		}
		return rows, nil

	case strings.Contains(cypher, "-[rel:SATISFIED_BY]->"):
		if !ecoDepRequestedRepo(params, "repository:r_wc_01") {
			return nil, nil
		}
		return []map[string]any{{
			"source_id": "repository:r_wc_01", "source_name": "alpha-api", "source_slug": "acme/alpha-api",
			"target_id": "repository:r_wc_03", "target_name": "gamma-xrd", "target_slug": "acme/gamma-xrd",
			"verb": "SATISFIED_BY", "source_tool": "",
		}}, nil

	case strings.Contains(cypher, "type(rel) AS verb"):
		candidates := []map[string]any{
			{
				"source_id": "repository:r_wc_01", "source_name": "alpha-api", "source_slug": "acme/alpha-api",
				"target_id": "repository:r_wc_02", "target_name": "beta-lib", "target_slug": "acme/beta-lib",
				"verb": "DEPLOYS_FROM", "source_tool": "argocd",
			},
			{
				"source_id": "repository:r_wc_02", "source_name": "beta-lib", "source_slug": "acme/beta-lib",
				"target_id": "repository:r_wc_03", "target_name": "gamma-xrd", "target_slug": "acme/gamma-xrd",
				"verb": "USES_MODULE", "source_tool": "terraform",
			},
		}
		var rows []map[string]any
		for _, row := range candidates {
			src, _ := row["source_id"].(string)
			if ecoDepRequestedRepo(params, src) {
				rows = append(rows, row)
			}
		}
		return rows, nil

	default:
		return nil, nil
	}
}

// TestV0920WaveC_EcosystemDependencyGraphPaginationAndFilters verifies all
// Wave C query/response contracts (#12697, #12711) pass cleanly through
// eshu-api's ecosystem compute route.
func TestV0920WaveC_EcosystemDependencyGraphPaginationAndFilters(t *testing.T) {
	t.Parallel()

	fakeGraph := &waveCEcoGraphFake{}
	coreMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		Graph:                     repositoriesTestQueryRunner(t, fakeGraph),
		GraphBackend:              coreserve.GraphBackendNeo4j,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	handler := NewServer(skeletonTestKey).
		WithEcosystemCompute(true).
		WithEcosystemLibrary(coreMux).
		WithEcosystemGraphReady(true).
		Handler(DefaultV0Sunset)

	// 1. Keyset pagination (limit=2, org=acme) walks all 3 indexed acme repos without drops/dupes.
	p1 := ecoDepDoGET(handler, ecoDepGraphTestPath+"?scope=all&include_summaries=false&org=acme&limit=2", skeletonTestKey, EnvelopeMIME)
	if p1.Code != http.StatusOK {
		t.Fatalf("page 1 = %d %s, want 200", p1.Code, p1.Body.String())
	}
	var env1 struct {
		Data struct {
			Org          string `json:"org"`
			TotalRepos   int    `json:"total_repos"`
			TotalCount   int    `json:"total_count"`
			HasMore      bool   `json:"has_more"`
			NextCursor   string `json:"next_cursor"`
			Repositories []struct {
				Name string `json:"name"`
			} `json:"repositories"`
		} `json:"data"`
	}
	if err := json.Unmarshal(p1.Body.Bytes(), &env1); err != nil {
		t.Fatalf("unmarshal page 1: %v", err)
	}
	if env1.Data.Org != "acme" || env1.Data.TotalRepos != 2 || env1.Data.TotalCount != 3 || !env1.Data.HasMore || env1.Data.NextCursor == "" {
		t.Fatalf("page 1 header unexpected: %+v", env1.Data)
	}

	p2 := ecoDepDoGET(handler, ecoDepGraphTestPath+"?scope=all&include_summaries=false&org=acme&limit=2&cursor="+url.QueryEscape(env1.Data.NextCursor), skeletonTestKey, EnvelopeMIME)
	if p2.Code != http.StatusOK {
		t.Fatalf("page 2 = %d %s, want 200", p2.Code, p2.Body.String())
	}
	var env2 struct {
		Data struct {
			TotalRepos   int    `json:"total_repos"`
			TotalCount   int    `json:"total_count"`
			HasMore      bool   `json:"has_more"`
			NextCursor   string `json:"next_cursor"`
			Repositories []struct {
				Name string `json:"name"`
			} `json:"repositories"`
		} `json:"data"`
	}
	if err := json.Unmarshal(p2.Body.Bytes(), &env2); err != nil {
		t.Fatalf("unmarshal page 2: %v", err)
	}
	if env2.Data.TotalRepos != 1 || env2.Data.TotalCount != 3 || env2.Data.HasMore || env2.Data.NextCursor != "" || env2.Data.Repositories[0].Name != "gamma-xrd" {
		t.Fatalf("page 2 unexpected: %+v", env2.Data)
	}

	// 2. include_edges=false omits edges while retaining compact dependencies.
	noEdges := ecoDepDoGET(handler, ecoDepGraphTestPath+"?scope=all&include_summaries=false&include_edges=false&org=acme", skeletonTestKey, EnvelopeMIME)
	if noEdges.Code != http.StatusOK {
		t.Fatalf("include_edges=false = %d %s, want 200", noEdges.Code, noEdges.Body.String())
	}
	if strings.Contains(noEdges.Body.String(), `"edges"`) || !strings.Contains(noEdges.Body.String(), `"dependencies":["beta-lib","gamma-xrd"]`) {
		t.Fatalf("include_edges=false body unexpected: %s", noEdges.Body.String())
	}

	// 3. include_stubs=true surfaces the unindexed stub repo (total_count 3 -> 4).
	withStubs := ecoDepDoGET(handler, ecoDepGraphTestPath+"?scope=all&include_summaries=false&org=acme&include_stubs=true", skeletonTestKey, EnvelopeMIME)
	if withStubs.Code != http.StatusOK {
		t.Fatalf("include_stubs=true = %d %s, want 200", withStubs.Code, withStubs.Body.String())
	}
	if !strings.Contains(withStubs.Body.String(), `"unindexed-stub"`) || !strings.Contains(withStubs.Body.String(), `"total_count":4`) {
		t.Fatalf("include_stubs=true missing stub repo: %s", withStubs.Body.String())
	}

	// 4. verbs + exclude_tools narrow edges without dropping repositories.
	filtered := ecoDepDoGET(handler, ecoDepGraphTestPath+"?scope=all&include_summaries=false&org=acme&verbs=USES_MODULE,SATISFIED_BY&exclude_tools=argocd", skeletonTestKey, EnvelopeMIME)
	if filtered.Code != http.StatusOK {
		t.Fatalf("verbs+exclude_tools = %d %s, want 200", filtered.Code, filtered.Body.String())
	}
	body := filtered.Body.String()
	if strings.Contains(body, `"DEPLOYS_FROM"`) || !strings.Contains(body, `"USES_MODULE"`) || !strings.Contains(body, `"SATISFIED_BY"`) {
		t.Fatalf("verbs+exclude_tools body unexpected: %s", body)
	}

	// 5. Invalid Wave C query parameters fail closed with 400.
	for _, bad := range []string{
		"?limit=0",
		"?limit=501",
		"?cursor=!!!invalid!!!",
		"?include_edges=maybe",
		"?include_stubs=maybe",
		"?org=acme/slash",
		"?verbs=NOT_A_VERB",
		"?exclude_tools=not_a_tool",
	} {
		rec := ecoDepDoGET(handler, ecoDepGraphTestPath+bad, skeletonTestKey, EnvelopeMIME)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s = %d %s, want 400", bad, rec.Code, rec.Body.String())
		}
	}
}

// waveCRepoListGraphFake backs GET /api/v0/repositories for org and
// include_stubs forwarding verification (#12710).
type waveCRepoListGraphFake struct{}

func (waveCRepoListGraphFake) NewReadSession(context.Context) graphread.Session {
	return waveCRepoListSession{}
}

func (waveCRepoListGraphFake) Close(context.Context) error { return nil }

type waveCRepoListSession struct{}

func (waveCRepoListSession) Close(context.Context) error { return nil }

func (waveCRepoListSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	all := []map[string]any{
		{"id": "repo-acme", "name": "acme-app", "path": "/srv/acme-app", "local_path": "/srv/acme-app", "remote_url": "https://example.com/acme/acme-app", "repo_slug": "acme/acme-app", "has_remote": true, "evidence_source": "projector/canonical"},
		{"id": "repo-other", "name": "other-app", "path": "/srv/other-app", "local_path": "/srv/other-app", "remote_url": "https://example.com/other/other-app", "repo_slug": "other/other-app", "has_remote": true, "evidence_source": "projector/canonical"},
		{"id": "repo-stub", "name": "stub-app", "path": "", "local_path": "", "remote_url": "", "repo_slug": "acme/stub-app", "has_remote": false, "evidence_source": "relationship/stub"},
	}

	excludeStubs := strings.Contains(cypher, "IN ['projector/canonical', 'retirement/repository']")
	orgPrefix, _ := params["org_prefix"].(string)
	var filtered []map[string]any
	for _, r := range all {
		if excludeStubs && r["evidence_source"] != "projector/canonical" {
			continue
		}
		slug, _ := r["repo_slug"].(string)
		if orgPrefix != "" && !strings.HasPrefix(strings.ToLower(slug), orgPrefix) {
			continue
		}
		filtered = append(filtered, r)
	}

	switch {
	case strings.Contains(cypher, "RETURN count(r) AS total"):
		return []map[string]any{{"total": int64(len(filtered))}}, nil
	case strings.Contains(cypher, "as evidence_source"):
		return filtered, nil
	case strings.Contains(cypher, "DEPENDS_ON"):
		return nil, nil
	case strings.Contains(cypher, "DEFINES"):
		return nil, nil
	default:
		return nil, nil
	}
}

// TestV0920WaveC_RepositoriesListOrgAndIncludeStubs verifies GET /api/v0/repositories
// forwards org and include_stubs (#12710) cleanly through eshu-api.
func TestV0920WaveC_RepositoriesListOrgAndIncludeStubs(t *testing.T) {
	t.Parallel()

	libMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        repositoriesFakeDB(t, repositoriesL1Seed()),
		Graph:                     repositoriesTestQueryRunner(t, waveCRepoListGraphFake{}),
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	_, handler, _ := repositoriesL1Server(t, libMux, true)

	// 1. Default excludes stubs and includes both orgs.
	defRec := serveRepositoriesIdentical(handler, "/api/v0/repositories?projection=compact", EnvelopeMIME)
	if defRec.Code != http.StatusOK {
		t.Fatalf("default list = %d %s, want 200", defRec.Code, defRec.Body.String())
	}
	defBody := defRec.Body.String()
	if !strings.Contains(defBody, `"acme-app"`) || !strings.Contains(defBody, `"other-app"`) || strings.Contains(defBody, `"stub-app"`) {
		t.Fatalf("default list unexpected: %s", defBody)
	}

	// 2. org=acme filters to acme repos only.
	orgRec := serveRepositoriesIdentical(handler, "/api/v0/repositories?projection=compact&org=acme", EnvelopeMIME)
	if orgRec.Code != http.StatusOK {
		t.Fatalf("org=acme list = %d %s, want 200", orgRec.Code, orgRec.Body.String())
	}
	orgBody := orgRec.Body.String()
	if !strings.Contains(orgBody, `"acme-app"`) || strings.Contains(orgBody, `"other-app"`) || strings.Contains(orgBody, `"stub-app"`) {
		t.Fatalf("org=acme list unexpected: %s", orgBody)
	}

	// 3. include_stubs=true returns the stub repository.
	stubRec := serveRepositoriesIdentical(handler, "/api/v0/repositories?projection=compact&org=acme&include_stubs=true", EnvelopeMIME)
	if stubRec.Code != http.StatusOK {
		t.Fatalf("include_stubs=true = %d %s, want 200", stubRec.Code, stubRec.Body.String())
	}
	if !strings.Contains(stubRec.Body.String(), `"stub-app"`) {
		t.Fatalf("include_stubs=true missing stub-app: %s", stubRec.Body.String())
	}

	// 4. Invalid include_stubs fails closed 400.
	badRec := serveRepositoriesIdentical(handler, "/api/v0/repositories?include_stubs=maybe", "")
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid include_stubs = %d %s, want 400", badRec.Code, badRec.Body.String())
	}
}

// waveCRelEdgesGraphFake models multi-edge cursor pagination, SATISFIED_BY,
// READS_REMOTE_STATE, and composer source_tool for POST /api/v0/relationships/edges.
type waveCRelEdgesGraphFake struct{}

func (waveCRelEdgesGraphFake) NewReadSession(context.Context) graphread.Session {
	return waveCRelEdgesSession{}
}

func (waveCRelEdgesGraphFake) Close(context.Context) error { return nil }

type waveCRelEdgesSession struct{}

func (waveCRelEdgesSession) Close(context.Context) error { return nil }

func (waveCRelEdgesSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	switch {
	case strings.Contains(cypher, "[r:SATISFIED_BY]"):
		return []map[string]any{{
			"source_id": "k8s:claim-1", "source_name": "claim-db",
			"target_id": "xrd:rds", "target_name": "xrds.acme.io",
			"evidence": "crossplane", "source_tool": "crossplane",
			"source_label": "K8sResource", "cursor_source_key": "k8s:claim-1", "cursor_target_key": "xrd:rds",
		}}, nil
	case strings.Contains(cypher, "[r:READS_REMOTE_STATE]"):
		return []map[string]any{{
			"source_id": "tfs:net", "source_name": "data.terraform_remote_state.net",
			"target_id": "tfb:vpc", "target_name": "s3://acme-state/vpc",
			"evidence": "tfstate", "source_tool": "terraform",
			"source_label": "TerraformStateResource", "cursor_source_key": "tfs:net", "cursor_target_key": "tfb:vpc",
		}}, nil
	case strings.Contains(cypher, "[r:DEPENDS_ON]"):
		all := []map[string]any{
			{
				"source_id": "repo:a", "source_name": "a", "target_id": "repo:x", "target_name": "x",
				"evidence": "composer.json", "source_tool": "composer",
				"source_label": "Repository", "cursor_source_key": "repo:a", "cursor_target_key": "repo:x",
			},
			{
				"source_id": "repo:b", "source_name": "b", "target_id": "repo:y", "target_name": "y",
				"evidence": "composer.json", "source_tool": "composer",
				"source_label": "Repository", "cursor_source_key": "repo:b", "cursor_target_key": "repo:y",
			},
			{
				"source_id": "repo:c", "source_name": "c", "target_id": "repo:z", "target_name": "z",
				"evidence": "composer.json", "source_tool": "composer",
				"source_label": "Repository", "cursor_source_key": "repo:c", "cursor_target_key": "repo:z",
			},
		}
		cursorSrc, hasCursor := params["cursor_source"].(string)
		cursorTgt, _ := params["cursor_target"].(string)
		limit, _ := params["limit"].(int)
		var out []map[string]any
		for _, row := range all {
			src, _ := row["cursor_source_key"].(string)
			tgt, _ := row["cursor_target_key"].(string)
			if hasCursor && (src < cursorSrc || (src == cursorSrc && tgt <= cursorTgt)) {
				continue
			}
			out = append(out, row)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
		return out, nil
	default:
		return nil, nil
	}
}

// TestV0920WaveC_RelationshipEdgesPaginationAndComposer verifies POST
// /api/v0/relationships/edges forwards cursor pagination, composer source_tool,
// SATISFIED_BY, and READS_REMOTE_STATE (#12707, #12709) cleanly through eshu-api.
func TestV0920WaveC_RelationshipEdgesPaginationAndComposer(t *testing.T) {
	t.Parallel()

	mux := newRelMux(t, waveCRelEdgesGraphFake{})
	handler := newRelServer("", true, true, mux).Handler(DefaultV0Sunset)

	// 1. SATISFIED_BY and READS_REMOTE_STATE are live catalog verbs.
	for _, tc := range []struct{ verb, want string }{
		{"SATISFIED_BY", `"k8s:claim-1"`},
		{"READS_REMOTE_STATE", `"tfs:net"`},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, relReq(relEdgesPath, `{"verb":"`+tc.verb+`"}`, "Bearer "+skeletonTestKey, EnvelopeMIME))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("POST edges %s = %d %s, want 200 with %s", tc.verb, rec.Code, rec.Body.String(), tc.want)
		}
	}

	// 2. composer source_tool + cursor keyset pagination across pages.
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, relReq(relEdgesPath, `{"verb":"DEPENDS_ON","source_tool":"composer","limit":2}`, "Bearer "+skeletonTestKey, EnvelopeMIME))
	if rec1.Code != http.StatusOK {
		t.Fatalf("page 1 composer = %d %s, want 200", rec1.Code, rec1.Body.String())
	}
	var p1 struct {
		Data struct {
			HasMore    bool   `json:"has_more"`
			Truncated  bool   `json:"truncated"`
			NextCursor string `json:"next_cursor"`
			Edges      []struct {
				SourceID string `json:"source_id"`
			} `json:"edges"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &p1); err != nil {
		t.Fatalf("unmarshal edges page 1: %v", err)
	}
	if !p1.Data.HasMore || !p1.Data.Truncated || p1.Data.NextCursor == "" || len(p1.Data.Edges) != 2 {
		t.Fatalf("edges page 1 unexpected: %+v", p1.Data)
	}

	rec2 := httptest.NewRecorder()
	body2 := `{"verb":"DEPENDS_ON","source_tool":"composer","limit":2,"cursor":"` + p1.Data.NextCursor + `"}`
	handler.ServeHTTP(rec2, relReq(relEdgesPath, body2, "Bearer "+skeletonTestKey, EnvelopeMIME))
	if rec2.Code != http.StatusOK {
		t.Fatalf("page 2 composer = %d %s, want 200", rec2.Code, rec2.Body.String())
	}
	var p2 struct {
		Data struct {
			HasMore    bool   `json:"has_more"`
			Truncated  bool   `json:"truncated"`
			NextCursor string `json:"next_cursor"`
			Edges      []struct {
				SourceID string `json:"source_id"`
			} `json:"edges"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &p2); err != nil {
		t.Fatalf("unmarshal edges page 2: %v", err)
	}
	if p2.Data.HasMore || p2.Data.Truncated || p2.Data.NextCursor != "" || len(p2.Data.Edges) != 1 || p2.Data.Edges[0].SourceID != "repo:c" {
		t.Fatalf("edges page 2 unexpected: %+v", p2.Data)
	}

	// 3. Malformed and filter-mismatched cursors fail closed 400.
	for _, badBody := range []string{
		`{"verb":"DEPENDS_ON","cursor":"not-a-valid-cursor"}`,
		`{"verb":"CALLS","cursor":"` + p1.Data.NextCursor + `"}`,
	} {
		recBad := httptest.NewRecorder()
		handler.ServeHTTP(recBad, relReq(relEdgesPath, badBody, "Bearer "+skeletonTestKey, EnvelopeMIME))
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("POST edges %s = %d %s, want 400", badBody, recBad.Code, recBad.Body.String())
		}
	}
}
