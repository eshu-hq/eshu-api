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

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// TestListCatalogBoundsEnrichmentQueriesToWorkloadIDs guards issue #3389. The
// workload enrichment queries (repository, instance environments,
// deployment-evidence environments, and — since #5385 — SAME_NAME siblings)
// must all stay bounded: the first three previously scanned the entire Workload,
// WorkloadInstance, and Environment populations regardless of the catalog
// limit. At ~500k-node scale that whole-graph aggregation timed the catalog
// endpoint out even at limit=5. Each enrichment MUST be bounded to the limited
// workload id set returned by the base query and MUST anchor on the Workload
// label with `WHERE w.id IN $ids`, mirroring the bounded-id lookups used
// elsewhere (readmodel/name_lookup.go, entity/workload_context.go).
func TestListCatalogBoundsEnrichmentQueriesToWorkloadIDs(t *testing.T) {
	t.Parallel()

	type capture struct {
		anchored bool
		ids      []string
	}
	captured := map[string]*capture{}
	recordIDs := func(key, cypher string, params map[string]any) {
		entry := &capture{anchored: strings.Contains(cypher, "WHERE w.id IN $ids")}
		if raw, ok := params["ids"].([]string); ok {
			entry.ids = raw
		}
		captured[key] = entry
	}

	reader := graph.FakeRepoGraphReader{
		RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "EVIDENCES_REPOSITORY_RELATIONSHIP"):
				recordIDs("evidence", cypher, params)
				return nil, nil
			case strings.Contains(cypher, "SAME_NAME"):
				recordIDs("siblings", cypher, params)
				return nil, nil
			case strings.Contains(cypher, "MATCH (inst:WorkloadInstance)"):
				recordIDs("instance", cypher, params)
				return nil, nil
			case strings.Contains(cypher, "(w:Workload)<-[:DEFINES]-(repo:Repository)"):
				recordIDs("repo", cypher, params)
				return nil, nil
			case strings.Contains(cypher, "MATCH (w:Workload)"):
				return []map[string]any{
					{"id": "workload:repository:r_keep:keep-a", "name": "keep-a", "kind": "service"},
					{"id": "workload:repository:r_keep:keep-b", "name": "keep-b", "kind": "service"},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	handler := &Handler{Neo4j: reader, Profile: querycontract.ProfileLocalAuthoritative}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=10", nil)
	rec := httptest.NewRecorder()
	handler.listCatalog(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}

	wantIDs := []string{"workload:repository:r_keep:keep-a", "workload:repository:r_keep:keep-b"}
	for _, key := range []string{"repo", "instance", "evidence", "siblings"} {
		entry, ok := captured[key]
		if !ok {
			t.Fatalf("enrichment query %q was not executed", key)
		}
		if !entry.anchored {
			t.Fatalf("enrichment query %q must anchor on (w:Workload) WHERE w.id IN $ids", key)
		}
		if !equalStringSets(entry.ids, wantIDs) {
			t.Fatalf("enrichment query %q ids = %#v, want bounded set %#v", key, entry.ids, wantIDs)
		}
	}
}

// TestListCatalogSkipsEnrichmentWhenNoWorkloads guards that the bounded
// enrichment queries are not issued at all when the base query returns no
// workloads, so an empty catalog never pays for a graph round trip.
func TestListCatalogSkipsEnrichmentWhenNoWorkloads(t *testing.T) {
	t.Parallel()

	enrichmentRan := false
	reader := graph.FakeRepoGraphReader{
		RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "EVIDENCES_REPOSITORY_RELATIONSHIP"),
				strings.Contains(cypher, "MATCH (inst:WorkloadInstance)"),
				strings.Contains(cypher, "SAME_NAME"),
				strings.Contains(cypher, "(w:Workload)<-[:DEFINES]-(repo:Repository)"):
				enrichmentRan = true
				return nil, nil
			default:
				return nil, nil
			}
		},
	}

	handler := &Handler{Neo4j: reader, Profile: querycontract.ProfileLocalAuthoritative}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=10", nil)
	rec := httptest.NewRecorder()
	handler.listCatalog(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
	if enrichmentRan {
		t.Fatalf("enrichment queries must not run when there are no workloads")
	}
}

func equalStringSets(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	set := map[string]struct{}{}
	for _, v := range got {
		set[v] = struct{}{}
	}
	for _, v := range want {
		if _, ok := set[v]; !ok {
			return false
		}
	}
	return true
}

func catalogEnvironments(service map[string]any) []string {
	envs := []string{}
	rawEnvs, ok := service["environments"].([]any)
	if !ok {
		return envs
	}
	for _, env := range rawEnvs {
		envs = append(envs, env.(string))
	}
	return envs
}

func assertEnvironmentSet(t *testing.T, name string, got, want []string) {
	t.Helper()
	gotSet := map[string]struct{}{}
	for _, env := range got {
		gotSet[env] = struct{}{}
	}
	if len(gotSet) != len(want) {
		t.Fatalf("%s environments = %#v, want set %#v", name, got, want)
	}
	for _, env := range want {
		if _, ok := gotSet[env]; !ok {
			t.Fatalf("%s environments = %#v, missing %q", name, got, env)
		}
	}
}

func assertCatalogCollectionLength(t *testing.T, body map[string]any, key string, want int) {
	t.Helper()
	rows, ok := body[key].([]any)
	if !ok {
		t.Fatalf("%s = %#v, want array", key, body[key])
	}
	if len(rows) != want {
		t.Fatalf("len(%s) = %d, want %d", key, len(rows), want)
	}
}

func TestListCatalogFiltersGhostAndShadowedLegacyWorkloads(t *testing.T) {
	t.Parallel()

	rows := catalogGraphRows{
		base: []map[string]any{
			{"id": "workload:ghost-svc", "name": "ghost-svc", "kind": "service"},
			{"id": "workload:orders", "name": "Orders", "kind": "service"},
			{"id": "workload:repository:r_1:orders", "name": "orders", "kind": "service"},
			{"id": "workload:orphan-svc", "name": "orphan-svc", "kind": "service"},
			{"id": "workload:env-only-svc", "name": "env-only-svc", "kind": "service"},
		},
		repo: []map[string]any{
			{"id": "workload:repository:r_1:orders", "repo_id": "repository:r_1", "repo_name": "orders-repo"},
		},
		instance: []map[string]any{
			{"id": "workload:orders", "instance_count": int64(1), "environments": []any{"prod"}},
			{"id": "workload:repository:r_1:orders", "instance_count": int64(1), "environments": []any{"prod"}},
			{"id": "workload:orphan-svc", "instance_count": int64(2), "environments": []any{"prod"}},
			{"id": "workload:env-only-svc", "instance_count": int64(0), "environments": []any{"qa"}},
		},
	}
	handler := &Handler{Neo4j: rows.reader(t, 0), Profile: querycontract.ProfileLocalAuthoritative}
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
	assertCatalogCollectionLength(t, body, "workloads", 3)
	assertCatalogCollectionLength(t, body, "services", 3)
	if got, want := body["count"], float64(3); got != want {
		t.Fatalf("count = %#v, want %#v", got, want)
	}
	counts := body["counts"].(map[string]any)
	if got, want := counts["workloads"], float64(3); got != want {
		t.Fatalf("counts.workloads = %#v, want %#v", got, want)
	}
	if got, want := counts["services"], float64(3); got != want {
		t.Fatalf("counts.services = %#v, want %#v", got, want)
	}
	byID := map[string]map[string]any{}
	for _, raw := range body["workloads"].([]any) {
		row := raw.(map[string]any)
		byID[row["id"].(string)] = row
	}
	if _, ok := byID["workload:ghost-svc"]; ok {
		t.Fatalf("ghost shell was not filtered: %#v", byID)
	}
	if _, ok := byID["workload:orders"]; ok {
		t.Fatalf("shadowed legacy workload was not filtered: %#v", byID)
	}
	if got, want := byID["workload:repository:r_1:orders"]["ownership_status"], "owned"; got != want {
		t.Fatalf("owned ownership_status = %#v, want %#v", got, want)
	}
	if got, want := byID["workload:orphan-svc"]["ownership_status"], "unlinked"; got != want {
		t.Fatalf("orphan ownership_status = %#v, want %#v", got, want)
	}
	if got, want := byID["workload:env-only-svc"]["ownership_status"], "unlinked"; got != want {
		t.Fatalf("env-only ownership_status = %#v, want %#v", got, want)
	}
	for _, raw := range body["services"].([]any) {
		row := raw.(map[string]any)
		if _, ok := byID[row["id"].(string)]; !ok {
			t.Fatalf("services contains %q absent from workloads", row["id"])
		}
	}
}

func TestListCatalogScopedCallerDropsUnlinkedAndTagsOwned(t *testing.T) {
	t.Parallel()

	rows := catalogGraphRows{
		base: []map[string]any{
			{"id": "workload:repository:r_alpha:orders", "name": "orders", "kind": "service"},
			{"id": "workload:orphan-svc", "name": "orphan-svc", "kind": "service"},
		},
		repo: []map[string]any{
			{"id": "workload:repository:r_alpha:orders", "repo_id": "repository:r_alpha", "repo_name": "alpha"},
		},
		instance: []map[string]any{
			{"id": "workload:repository:r_alpha:orders", "instance_count": int64(1), "environments": []any{"prod"}},
			{"id": "workload:orphan-svc", "instance_count": int64(2), "environments": []any{"prod"}},
		},
	}
	handler := &Handler{Neo4j: rows.reader(t, 0), Profile: querycontract.ProfileLocalAuthoritative}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=10", nil)
	req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		TenantID:             "tenant-alpha",
		WorkspaceID:          "workspace-a",
		SubjectClass:         "team",
		SubjectIDHash:        "sha256:team-alpha",
		PolicyRevisionHash:   "sha256:policy",
		AllowedRepositoryIDs: []string{"repository:r_alpha"},
	}))
	rec := httptest.NewRecorder()
	handler.listCatalog(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	assertCatalogCollectionLength(t, body, "workloads", 1)
	assertCatalogCollectionLength(t, body, "services", 1)
	row := body["workloads"].([]any)[0].(map[string]any)
	if got, want := row["ownership_status"], "owned"; got != want {
		t.Fatalf("scoped ownership_status = %#v, want %#v", got, want)
	}
}

// TestListCatalogNilHandlerServesEmptyCatalog pins the graceful-degradation
// path: a nil handler still answers 200 with empty collections, mirroring
// the nil-handler form of listRepositories.
func TestListCatalogNilHandlerServesEmptyCatalog(t *testing.T) {
	t.Parallel()

	var handler *Handler
	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog", nil)
	rec := httptest.NewRecorder()

	handler.listCatalog(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	assertCatalogCollectionLength(t, body, "repositories", 0)
	assertCatalogCollectionLength(t, body, "workloads", 0)
	assertCatalogCollectionLength(t, body, "services", 0)
}

// TestListCatalogWithoutGraphBackendServesContentRepositories pins the
// content-index fallback: without a graph backend the catalog still answers
// 200 from the content store (empty here), flagged for the content index.
func TestListCatalogWithoutGraphBackendServesContentRepositories(t *testing.T) {
	t.Parallel()

	handler := &Handler{Profile: querycontract.ProfileLocalAuthoritative}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/catalog", nil)
	rec := httptest.NewRecorder()

	handler.listCatalog(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	assertCatalogCollectionLength(t, body, "repositories", 0)
	if got, want := body["truncated"], false; got != want {
		t.Fatalf("truncated = %#v, want %#v", got, want)
	}
}
