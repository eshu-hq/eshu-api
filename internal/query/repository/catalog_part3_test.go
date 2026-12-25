// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/repository"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func TestListCatalogOffsetPaginationAndEnvironmentCap(t *testing.T) {
	t.Parallel()

	manyEnvs := make([]any, 0, catalogWorkloadMaxEnvironments+10)
	for i := 0; i < catalogWorkloadMaxEnvironments+10; i++ {
		manyEnvs = append(manyEnvs, "env-"+string(rune('a'+(i/26)))+string(rune('a'+(i%26))))
	}

	var seenRepoOffset, seenWorkloadLimit any
	reader := graph.FakeRepoGraphReader{
		RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "MATCH (r:Repository)"):
				seenRepoOffset = params["offset"]
				return []map[string]any{
					{"id": "repository:r1", "name": "r1"},
					{"id": "repository:r2", "name": "r2"},
					{"id": "repository:r3", "name": "r3"},
				}, nil
			case strings.Contains(cypher, "MATCH (inst:WorkloadInstance)"):
				return []map[string]any{
					{"id": "workload:repository:r1:svc5", "instance_count": int64(2), "environments": manyEnvs},
				}, nil
			case strings.Contains(cypher, "(w:Workload)<-[:DEFINES]-(repo:Repository)"):
				return []map[string]any{
					{"id": "workload:repository:r1:svc1", "repo_id": "repository:r1", "repo_name": "r1"},
					{"id": "workload:repository:r1:svc2", "repo_id": "repository:r1", "repo_name": "r1"},
					{"id": "workload:repository:r1:svc3", "repo_id": "repository:r1", "repo_name": "r1"},
					{"id": "workload:repository:r1:svc4", "repo_id": "repository:r1", "repo_name": "r1"},
					{"id": "workload:repository:r1:svc5", "repo_id": "repository:r1", "repo_name": "r1"},
				}, nil
			case strings.Contains(cypher, "EVIDENCES_REPOSITORY_RELATIONSHIP"),
				strings.Contains(cypher, "SAME_NAME"):
				return nil, nil
			case strings.Contains(cypher, "MATCH (w:Workload)"):
				seenWorkloadLimit = params["limit"]
				return []map[string]any{
					{"id": "workload:repository:r1:svc1", "name": "svc1", "kind": "service"},
					{"id": "workload:repository:r1:svc2", "name": "svc2", "kind": "service"},
					{"id": "workload:repository:r1:svc3", "name": "svc3", "kind": "service"},
					{"id": "workload:repository:r1:svc4", "name": "svc4", "kind": "service"},
					{"id": "workload:repository:r1:svc5", "name": "svc5", "kind": "service"},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	handler := &Handler{Neo4j: reader, Profile: querycontract.ProfileLocalAuthoritative}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=2&offset=4", nil)
	rec := httptest.NewRecorder()
	handler.listCatalog(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
	if seenRepoOffset != 4 || seenWorkloadLimit != 7 {
		t.Fatalf("repoOffset=%#v workloadLimit=%#v, want (4, 7)", seenRepoOffset, seenWorkloadLimit)
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if got, want := body["offset"], float64(4); got != want {
		t.Fatalf("offset = %#v, want %#v", got, want)
	}
	if got, want := body["next_offset"], float64(6); got != want {
		t.Fatalf("next_offset = %#v, want %#v", got, want)
	}
	pg, ok := body["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination = %#v, want object", body["pagination"])
	}
	if got, want := pg["mode"], "offset"; got != want {
		t.Fatalf("pagination.mode = %#v, want %#v", got, want)
	}
	if got, want := pg["has_more"], true; got != want {
		t.Fatalf("pagination.has_more = %#v, want %#v", got, want)
	}

	workloads := body["workloads"].([]any)
	w0 := workloads[0].(map[string]any)
	envs := w0["environments"].([]any)
	if got, want := len(envs), catalogWorkloadMaxEnvironments; got != want {
		t.Fatalf("len(environments) = %d, want %d", got, want)
	}
	if got, want := w0["environments_truncated"], true; got != want {
		t.Fatalf("environments_truncated = %#v, want %#v", got, want)
	}
}

func TestListCatalogRejectsOffsetAboveMax(t *testing.T) {
	t.Parallel()

	handler := &Handler{Profile: querycontract.ProfileLocalAuthoritative}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?offset=10001", nil)
	rec := httptest.NewRecorder()
	handler.listCatalog(rec, req)

	if got, want := rec.Code, http.StatusBadRequest; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
}

type pagedIdentityContentStore struct {
	content.FakePortContentStore
}

func (s pagedIdentityContentStore) ListWorkloadIdentities(
	ctx context.Context,
	limit int,
) ([]repository.CatalogWorkloadIdentityEntry, bool, error) {
	access := querycontract.RepositoryAccessFilterFromContext(ctx)
	filtered := make([]repository.CatalogWorkloadIdentityEntry, 0, len(s.WorkloadIdentities))
	for _, entry := range s.WorkloadIdentities {
		if access.Scoped() && !access.AllowsRepositoryID(entry.RepoID) {
			continue
		}
		entry.Name = strings.TrimPrefix(entry.Name, "workload:")
		filtered = append(filtered, entry)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Name != filtered[j].Name {
			return filtered[i].Name < filtered[j].Name
		}
		return filtered[i].RepoID < filtered[j].RepoID
	})
	if limit <= 0 || len(filtered) <= limit {
		return filtered, false, nil
	}
	return filtered[:limit], true, nil
}

func sliceFakeGraphRows(rows []map[string]any, params map[string]any) []map[string]any {
	offset, _ := params["offset"].(int)
	limit, _ := params["limit"].(int)
	if offset < 0 {
		offset = 0
	}
	if offset >= len(rows) {
		return nil
	}
	sliced := rows[offset:]
	if limit > 0 && limit < len(sliced) {
		sliced = sliced[:limit]
	}
	return sliced
}

func TestListCatalogDualStreamPagingPartitionsWithoutSkipsOrDuplicates(t *testing.T) {
	t.Parallel()

	graphBase := []map[string]any{
		{"id": "workload:repository:r1:alpha", "name": "alpha", "kind": "service"},
		{"id": "workload:repository:r3:charlie", "name": "charlie", "kind": "service"},
	}
	graphRepo := []map[string]any{
		{"id": "workload:repository:r1:alpha", "repo_id": "repository:r1", "repo_name": "r1"},
		{"id": "workload:repository:r3:charlie", "repo_id": "repository:r3", "repo_name": "r3"},
	}

	reader := graph.FakeRepoGraphReader{
		RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "MATCH (r:Repository)"):
				return nil, nil
			case strings.Contains(cypher, "(w:Workload)<-[:DEFINES]-(repo:Repository)"):
				return graphRepo, nil
			case strings.Contains(cypher, "MATCH (inst:WorkloadInstance)"),
				strings.Contains(cypher, "EVIDENCES_REPOSITORY_RELATIONSHIP"),
				strings.Contains(cypher, "SAME_NAME"):
				return nil, nil
			case strings.Contains(cypher, "MATCH (w:Workload)"):
				return sliceFakeGraphRows(graphBase, params), nil
			default:
				return nil, nil
			}
		},
	}

	store := pagedIdentityContentStore{
		FakePortContentStore: content.FakePortContentStore{
			WorkloadIdentities: []repository.CatalogWorkloadIdentityEntry{
				{Name: "alpha", RepoID: "repository:r1", RepoName: "r1"},
				{Name: "bravo", RepoID: "repository:r2", RepoName: "r2"},
				{Name: "delta", RepoID: "repository:r4", RepoName: "r4"},
			},
		},
	}

	handler := &Handler{Neo4j: reader, Content: store, Profile: querycontract.ProfileLocalAuthoritative}

	// Page 1: limit=2, offset=0
	rec1 := httptest.NewRecorder()
	handler.listCatalog(rec1, httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=2&offset=0", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("page1 status = %d, want 200; body = %s", rec1.Code, rec1.Body.String())
	}
	var page1 map[string]any
	if err := json.Unmarshal(rec1.Body.Bytes(), &page1); err != nil {
		t.Fatalf("unmarshal page1: %v", err)
	}
	if page1["workloads_truncated"] != true {
		t.Fatalf("page1 workloads_truncated = %#v, want true", page1["workloads_truncated"])
	}
	if page1["next_offset"] != float64(2) {
		t.Fatalf("page1 next_offset = %#v, want 2", page1["next_offset"])
	}

	// Page 2: limit=2, offset=2
	rec2 := httptest.NewRecorder()
	handler.listCatalog(rec2, httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=2&offset=2", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("page2 status = %d, want 200; body = %s", rec2.Code, rec2.Body.String())
	}
	var page2 map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &page2); err != nil {
		t.Fatalf("unmarshal page2: %v", err)
	}
	if page2["workloads_truncated"] != false {
		t.Fatalf("page2 workloads_truncated = %#v, want false", page2["workloads_truncated"])
	}
	if _, hasNext := page2["next_offset"]; hasNext {
		t.Fatalf("page2 unexpectedly carried next_offset = %#v", page2["next_offset"])
	}

	var gotNames []string
	seen := map[string]bool{}
	for _, page := range []map[string]any{page1, page2} {
		for _, raw := range page["workloads"].([]any) {
			row := raw.(map[string]any)
			name := row["name"].(string)
			if seen[name] {
				t.Fatalf("duplicate workload %q across pages", name)
			}
			seen[name] = true
			gotNames = append(gotNames, name)
		}
	}
	wantNames := []string{"alpha", "bravo", "charlie", "delta"}
	if strings.Join(gotNames, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("paged workloads = %v, want %v", gotNames, wantNames)
	}
}

func TestListCatalogScopedTenantAndGhostFilteringPaginateCleanly(t *testing.T) {
	t.Parallel()

	allRepos := []map[string]any{
		{"id": "repository:a1", "name": "a1"},
		{"id": "repository:a2", "name": "a2"},
		{"id": "repository:a3", "name": "a3"},
		{"id": "repository:z1", "name": "z1"},
		{"id": "repository:z2", "name": "z2"},
		{"id": "repository:z3", "name": "z3"},
	}
	allWorkloads := []map[string]any{
		{"id": "workload:a-ghost-1", "name": "a-ghost-1", "kind": "service", "repo_id": ""},
		{"id": "workload:a-ghost-2", "name": "a-ghost-2", "kind": "service", "repo_id": ""},
		{"id": "workload:repository:a1:a-svc-1", "name": "a-svc-1", "kind": "service", "repo_id": "repository:a1"},
		{"id": "workload:repository:a2:a-svc-2", "name": "a-svc-2", "kind": "service", "repo_id": "repository:a2"},
		{"id": "workload:repository:z1:z-svc-1", "name": "z-svc-1", "kind": "service", "repo_id": "repository:z1"},
		{"id": "workload:repository:z2:z-svc-2", "name": "z-svc-2", "kind": "service", "repo_id": "repository:z2"},
		{"id": "workload:repository:z3:z-svc-3", "name": "z-svc-3", "kind": "service", "repo_id": "repository:z3"},
	}
	workloadRepoRows := []map[string]any{
		{"id": "workload:repository:a1:a-svc-1", "repo_id": "repository:a1", "repo_name": "a1"},
		{"id": "workload:repository:a2:a-svc-2", "repo_id": "repository:a2", "repo_name": "a2"},
		{"id": "workload:repository:z1:z-svc-1", "repo_id": "repository:z1", "repo_name": "z1"},
		{"id": "workload:repository:z2:z-svc-2", "repo_id": "repository:z2", "repo_name": "z2"},
		{"id": "workload:repository:z3:z-svc-3", "repo_id": "repository:z3", "repo_name": "z3"},
	}

	filterByAllowed := func(rows []map[string]any, idKey string, params map[string]any) []map[string]any {
		allowed, ok := params["allowed_repository_ids"].([]string)
		if !ok {
			return rows
		}
		allowSet := map[string]bool{}
		for _, id := range allowed {
			allowSet[id] = true
		}
		kept := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			if allowSet[querycontract.StringVal(r, idKey)] {
				kept = append(kept, r)
			}
		}
		return kept
	}

	reader := graph.FakeRepoGraphReader{
		RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "MATCH (r:Repository)"):
				candidates := allRepos
				if strings.Contains(cypher, "$allowed_repository_ids") {
					candidates = filterByAllowed(allRepos, "id", params)
				}
				return sliceFakeGraphRows(candidates, params), nil
			case strings.Contains(cypher, "(w:Workload)<-[:DEFINES]-(repo:Repository)"):
				return workloadRepoRows, nil
			case strings.Contains(cypher, "MATCH (repo:Repository)-[:DEFINES]->(w:Workload)"):
				candidates := allWorkloads
				if strings.Contains(cypher, "$allowed_repository_ids") {
					candidates = filterByAllowed(allWorkloads, "repo_id", params)
				}
				return sliceFakeGraphRows(candidates, params), nil
			case strings.Contains(cypher, "MATCH (inst:WorkloadInstance)"),
				strings.Contains(cypher, "EVIDENCES_REPOSITORY_RELATIONSHIP"),
				strings.Contains(cypher, "SAME_NAME"):
				return nil, nil
			case strings.Contains(cypher, "MATCH (w:Workload)"):
				return sliceFakeGraphRows(allWorkloads, params), nil
			default:
				return nil, nil
			}
		},
	}

	handler := &Handler{Neo4j: reader, Profile: querycontract.ProfileLocalAuthoritative}
	scopedCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		TenantID:             "tenant-z",
		WorkspaceID:          "ws-z",
		SubjectClass:         "team",
		SubjectIDHash:        "sha256:team-z",
		PolicyRevisionHash:   "sha256:policy",
		AllowedRepositoryIDs: []string{"repository:z1", "repository:z2", "repository:z3"},
	})

	// Scoped page 1: limit=2, offset=0 must see [z1, z2] and [z-svc-1, z-svc-2] with next_offset=2.
	req1 := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=2&offset=0", nil).WithContext(scopedCtx)
	rec1 := httptest.NewRecorder()
	handler.listCatalog(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("scoped page1 status = %d, want 200; body = %s", rec1.Code, rec1.Body.String())
	}
	if strings.Contains(rec1.Body.String(), "repository:a") {
		t.Fatalf("scoped page1 leaked ungranted tenant: %s", rec1.Body.String())
	}
	var p1 map[string]any
	if err := json.Unmarshal(rec1.Body.Bytes(), &p1); err != nil {
		t.Fatalf("unmarshal p1: %v", err)
	}
	assertCatalogCollectionLength(t, p1, "repositories", 2)
	assertCatalogCollectionLength(t, p1, "workloads", 2)
	if p1["truncated"] != true || p1["next_offset"] != float64(2) {
		t.Fatalf("scoped page1 truncated=%#v next_offset=%#v, want true / 2", p1["truncated"], p1["next_offset"])
	}

	// Scoped page 2: limit=2, offset=2 must see [z3] and [z-svc-3] with truncated=false.
	req2 := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=2&offset=2", nil).WithContext(scopedCtx)
	rec2 := httptest.NewRecorder()
	handler.listCatalog(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("scoped page2 status = %d, want 200; body = %s", rec2.Code, rec2.Body.String())
	}
	var p2 map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &p2); err != nil {
		t.Fatalf("unmarshal p2: %v", err)
	}
	assertCatalogCollectionLength(t, p2, "repositories", 1)
	assertCatalogCollectionLength(t, p2, "workloads", 1)
	if p2["truncated"] != false {
		t.Fatalf("scoped page2 truncated = %#v, want false", p2["truncated"])
	}
	if _, hasNext := p2["next_offset"]; hasNext {
		t.Fatalf("scoped page2 unexpectedly set next_offset = %#v", p2["next_offset"])
	}

	// Unscoped caller with leading ghost shells: limit=2, offset=0 must skip ghosts and return 2 real workloads.
	recUnscoped := httptest.NewRecorder()
	handler.listCatalog(recUnscoped, httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=2&offset=0", nil))
	if recUnscoped.Code != http.StatusOK {
		t.Fatalf("unscoped status = %d, want 200; body = %s", recUnscoped.Code, recUnscoped.Body.String())
	}
	var u1 map[string]any
	if err := json.Unmarshal(recUnscoped.Body.Bytes(), &u1); err != nil {
		t.Fatalf("unmarshal u1: %v", err)
	}
	assertCatalogCollectionLength(t, u1, "workloads", 2)
	if u1["workloads_truncated"] != true || u1["next_offset"] != float64(2) {
		t.Fatalf("unscoped page1 workloads_truncated=%#v next_offset=%#v, want true / 2", u1["workloads_truncated"], u1["next_offset"])
	}
}
