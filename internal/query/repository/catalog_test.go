// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/repository"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// catalogGraphRows routes the catalog handler's bounded graph queries to fake
// result sets. Each query is anchored on a distinct fragment so the fake can
// return per-query scalar rows, mirroring the backend-portable assembly the
// handler performs.
type catalogGraphRows struct {
	repositories []map[string]any
	base         []map[string]any
	repo         []map[string]any
	instance     []map[string]any
	evidence     []map[string]any
	siblings     []map[string]any
}

func (rows catalogGraphRows) reader(t *testing.T, wantLimit int) graph.FakeRepoGraphReader {
	t.Helper()
	return graph.FakeRepoGraphReader{
		RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "MATCH (r:Repository)"):
				return rows.repositories, nil
			case strings.Contains(cypher, "EVIDENCES_REPOSITORY_RELATIONSHIP"):
				return rows.evidence, nil
			case strings.Contains(cypher, "SAME_NAME"):
				return rows.siblings, nil
			case strings.Contains(cypher, "MATCH (inst:WorkloadInstance)"):
				return rows.instance, nil
			case strings.Contains(cypher, "(w:Workload)<-[:DEFINES]-(repo:Repository)"):
				return rows.repo, nil
			case strings.Contains(cypher, "MATCH (w:Workload)"),
				strings.Contains(cypher, "MATCH (repo:Repository)-[:DEFINES]->(w:Workload)"):
				if wantLimit > 0 {
					if got, want := params["limit"], wantLimit; got != want {
						t.Fatalf("workload limit param = %#v, want %#v", got, want)
					}
				}
				return rows.base, nil
			default:
				return nil, nil
			}
		},
	}
}

func TestListCatalogReturnsRepositoriesWorkloadsAndServices(t *testing.T) {
	t.Parallel()

	rows := catalogGraphRows{
		repositories: []map[string]any{
			{"id": "repository:r_api", "name": "svc-catalog", "local_path": "/repos/svc-catalog"},
		},
		base: []map[string]any{
			{"id": "workload:repository:r_api:svc-catalog", "name": "svc-catalog", "kind": "service"},
			{"id": "workload:repository:r_api:nightly-sync", "name": "nightly-sync", "kind": "cronjob"},
		},
		repo: []map[string]any{
			{"id": "workload:repository:r_api:svc-catalog", "repo_id": "repository:r_api", "repo_name": "svc-catalog"},
			{"id": "workload:repository:r_api:nightly-sync", "repo_id": "repository:r_api", "repo_name": "svc-catalog"},
		},
		instance: []map[string]any{
			{"id": "workload:repository:r_api:svc-catalog", "instance_count": int64(2), "environments": []any{"prod", "qa"}},
			{"id": "workload:repository:r_api:nightly-sync", "instance_count": int64(1), "environments": []any{"prod"}},
		},
	}

	handler := &Handler{
		Neo4j:   rows.reader(t, 3),
		Profile: querycontract.ProfileLocalAuthoritative,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=2", nil)
	rec := httptest.NewRecorder()

	handler.listCatalog(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	if got, want := body["count"], float64(3); got != want {
		t.Fatalf("count = %#v, want %#v", got, want)
	}
	if got, want := body["truncated"], false; got != want {
		t.Fatalf("truncated = %#v, want %#v", got, want)
	}

	assertCatalogCollectionLength(t, body, "repositories", 1)
	assertCatalogCollectionLength(t, body, "workloads", 2)
	assertCatalogCollectionLength(t, body, "services", 1)

	services := body["services"].([]any)
	service := services[0].(map[string]any)
	assertEnvironmentSet(t, "svc-catalog", catalogEnvironments(service), []string{"prod", "qa"})
	if got, want := service["repo_name"], "svc-catalog"; got != want {
		t.Fatalf("service repo_name = %#v, want %#v", got, want)
	}
}

func TestListCatalogMergesInstanceAndDeploymentEvidenceEnvironments(t *testing.T) {
	t.Parallel()

	rows := catalogGraphRows{
		base: []map[string]any{
			{"id": "workload:repository:r_api:svc-catalog", "name": "svc-catalog", "kind": "service"},
			{"id": "workload:repository:r_pricing:svc-pricing", "name": "svc-pricing", "kind": "service"},
			{"id": "workload:repository:r_empty:svc-empty", "name": "svc-empty", "kind": "service"},
		},
		repo: []map[string]any{
			{"id": "workload:repository:r_api:svc-catalog", "repo_id": "repository:r_api", "repo_name": "svc-catalog"},
			{"id": "workload:repository:r_pricing:svc-pricing", "repo_id": "repository:r_pricing", "repo_name": "svc-pricing"},
			{"id": "workload:repository:r_empty:svc-empty", "repo_id": "repository:r_empty", "repo_name": "svc-empty"},
		},
		instance: []map[string]any{
			// Instance-backed service: environments only from WorkloadInstance.
			{"id": "workload:repository:r_api:svc-catalog", "instance_count": int64(2), "environments": []any{"prod", "qa"}},
		},
		evidence: []map[string]any{
			// Instance-less service: environments only from TARGETS_ENVIRONMENT
			// deployment evidence, emitted as scalar per-edge rows.
			{"id": "workload:repository:r_pricing:svc-pricing", "environment": "example-qa"},
			{"id": "workload:repository:r_pricing:svc-pricing", "environment": "example-prod"},
			{"id": "workload:repository:r_pricing:svc-pricing", "environment": "example-qa"},
		},
	}

	handler := &Handler{
		Neo4j:   rows.reader(t, 0),
		Profile: querycontract.ProfileLocalAuthoritative,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=10", nil)
	rec := httptest.NewRecorder()

	handler.listCatalog(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	byName := map[string][]string{}
	for _, raw := range body["services"].([]any) {
		service := raw.(map[string]any)
		byName[service["name"].(string)] = catalogEnvironments(service)
	}

	assertEnvironmentSet(t, "svc-catalog", byName["svc-catalog"], []string{"prod", "qa"})
	assertEnvironmentSet(t, "svc-pricing", byName["svc-pricing"], []string{"example-prod", "example-qa"})
	if envs, ok := byName["svc-empty"]; !ok {
		t.Fatalf("svc-empty service missing from response")
	} else if len(envs) != 0 {
		t.Fatalf("svc-empty environments = %#v, want empty", envs)
	}
}

func TestListCatalogTruncatesEachCollectionByLimit(t *testing.T) {
	t.Parallel()

	rows := catalogGraphRows{
		repositories: []map[string]any{
			{"id": "repository:r_1", "name": "one"},
			{"id": "repository:r_2", "name": "two"},
		},
		base: []map[string]any{
			{"id": "workload:repository:r_1:one", "name": "one", "kind": "service"},
			{"id": "workload:repository:r_2:two", "name": "two", "kind": "service"},
		},
		repo: []map[string]any{
			{"id": "workload:repository:r_1:one", "repo_id": "repository:r_1", "repo_name": "one"},
			{"id": "workload:repository:r_2:two", "repo_id": "repository:r_2", "repo_name": "two"},
		},
	}

	handler := &Handler{
		Neo4j:   rows.reader(t, 0),
		Profile: querycontract.ProfileLocalAuthoritative,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=1", nil)
	rec := httptest.NewRecorder()

	handler.listCatalog(rec, req)

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	if got, want := body["truncated"], true; got != want {
		t.Fatalf("truncated = %#v, want %#v", got, want)
	}
	if got, want := body["workloads_truncated"], true; got != want {
		t.Fatalf("workloads_truncated = %#v, want %#v", got, want)
	}
	assertCatalogCollectionLength(t, body, "repositories", 1)
	assertCatalogCollectionLength(t, body, "workloads", 1)
	assertCatalogCollectionLength(t, body, "services", 1)
}

func TestListCatalogDistinguishesRepositoryOnlyTruncation(t *testing.T) {
	t.Parallel()

	rows := catalogGraphRows{
		repositories: []map[string]any{
			{"id": "repository:r_1", "name": "one"},
			{"id": "repository:r_2", "name": "two"},
		},
		base: []map[string]any{
			{"id": "workload:repository:r_1:one", "name": "one", "kind": "service"},
		},
		repo: []map[string]any{
			{"id": "workload:repository:r_1:one", "repo_id": "repository:r_1", "repo_name": "one"},
		},
	}
	handler := &Handler{Neo4j: rows.reader(t, 0), Profile: querycontract.ProfileLocalAuthoritative}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=1", nil)
	rec := httptest.NewRecorder()

	handler.listCatalog(rec, req)

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	if got, want := body["truncated"], true; got != want {
		t.Fatalf("truncated = %#v, want %#v", got, want)
	}
	if got, want := body["workloads_truncated"], false; got != want {
		t.Fatalf("workloads_truncated = %#v, want %#v", got, want)
	}
}

func TestListCatalogIncludesIdentityOnlyServicesFromReadModel(t *testing.T) {
	t.Parallel()

	handler := &Handler{
		Content: content.FakePortContentStore{
			WorkloadIdentities: []repository.CatalogWorkloadIdentityEntry{
				{
					Name:     "svc-catalog",
					RepoID:   "repository:r_api",
					RepoName: "svc-catalog",
				},
			},
		},
		Neo4j: graph.FakeRepoGraphReader{
			RunByMatch: map[string][]map[string]any{
				"MATCH (r:Repository)": {},
				"MATCH (w:Workload)":   {},
			},
		},
		Profile: querycontract.ProfileLocalAuthoritative,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=10", nil)
	rec := httptest.NewRecorder()

	handler.listCatalog(rec, req)

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	assertCatalogCollectionLength(t, body, "services", 1)
	services := body["services"].([]any)
	service := services[0].(map[string]any)
	if got, want := service["name"], "svc-catalog"; got != want {
		t.Fatalf("service name = %#v, want %#v", got, want)
	}
	if got, want := service["materialization_status"], "identity_only"; got != want {
		t.Fatalf("materialization_status = %#v, want %#v", got, want)
	}
}

// A colon-bearing identity name mints no repository-scoped id, so the row
// must be skipped rather than served with an empty "id" (#5385): the catalog
// is a read surface, but an empty id matches no node and no client can use
// it.
func TestListCatalogSkipsIdentityWithUnmintableID(t *testing.T) {
	t.Parallel()

	handler := &Handler{
		Content: content.FakePortContentStore{
			WorkloadIdentities: []repository.CatalogWorkloadIdentityEntry{
				{
					Name:     "api:v2",
					RepoID:   "repository:r_api",
					RepoName: "api",
				},
			},
		},
		Neo4j: graph.FakeRepoGraphReader{
			RunByMatch: map[string][]map[string]any{
				"MATCH (r:Repository)": {},
				"MATCH (w:Workload)":   {},
			},
		},
		Profile: querycontract.ProfileLocalAuthoritative,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=10", nil)
	rec := httptest.NewRecorder()

	handler.listCatalog(rec, req)

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	assertCatalogCollectionLength(t, body, "services", 0)
}

// TestCatalogEvidenceEnvironmentCypherIsSingleChain guards the cold-plan fix
// for issue #1731. The deployment-evidence environment query MUST express its
// (workload)<-(repo)<-(artifact)->(env) relationship as a single connected
// path, not two MATCH clauses that both anchor on `repo`. On NornicDB the
// double-MATCH re-anchor cold-plans as a per-repo fanout and takes ~21s at the
// console's limit, while the single-chain shape returns the identical rows in
// single-digit milliseconds. Regressing to the double-MATCH form reintroduces
// the cold catalog timeout, so the shape is pinned here.
func TestCatalogEvidenceEnvironmentCypherIsSingleChain(t *testing.T) {
	t.Parallel()

	if strings.Contains(catalogWorkloadEvidenceEnvironmentCypher, "MATCH (repo") &&
		strings.Count(catalogWorkloadEvidenceEnvironmentCypher, "MATCH ") > 1 {
		t.Fatalf("evidence environment query must be a single connected path, got two MATCH clauses re-anchoring on repo:\n%s", catalogWorkloadEvidenceEnvironmentCypher)
	}
	if !strings.Contains(catalogWorkloadEvidenceEnvironmentCypher, "(w:Workload)<-[:DEFINES]-(repo:Repository)<-[:EVIDENCES_REPOSITORY_RELATIONSHIP]-") {
		t.Fatalf("evidence environment query must traverse workload->repo->artifact->environment as one chain, got:\n%s", catalogWorkloadEvidenceEnvironmentCypher)
	}
}

// TestCatalogWorkloadRepoCypherIsSingleChain guards the cold-plan fix for issue
// #3466. The workload->repository enrichment MUST express its
// (workload)<-[:DEFINES]-(repository) relationship as a single connected path
// anchored on the bounded workload id set, not two MATCH clauses that anchor the
// workload and then re-match (repo:Repository)-[:DEFINES]->(w). On NornicDB the
// double-MATCH re-anchor cold-plans as a full Repository label scan with per-repo
// DEFINES fanout and takes ~36s at the console's catalog limit, while the
// single-chain shape returns the identical rows in single-digit milliseconds.
// Regressing to the double-MATCH form reintroduces the catalog timeout, so the
// shape is pinned here alongside the evidence-environment guard above.
func TestCatalogWorkloadRepoCypherIsSingleChain(t *testing.T) {
	t.Parallel()

	if strings.Count(catalogWorkloadRepoCypher, "MATCH ") > 1 {
		t.Fatalf("workload repository query must be a single connected path, got multiple MATCH clauses re-anchoring on repo:\n%s", catalogWorkloadRepoCypher)
	}
	if !strings.Contains(catalogWorkloadRepoCypher, "(w:Workload)<-[:DEFINES]-(repo:Repository)") {
		t.Fatalf("workload repository query must traverse workload<-repo as one chain, got:\n%s", catalogWorkloadRepoCypher)
	}
	if !strings.Contains(catalogWorkloadRepoCypher, "WHERE w.id IN $ids") {
		t.Fatalf("workload repository query must stay bounded to the workload id set, got:\n%s", catalogWorkloadRepoCypher)
	}
}
