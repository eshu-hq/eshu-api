// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entity

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func TestResolveEntityCloudResourceBlankNameOrderingAndNegativeLimitGuard(t *testing.T) {
	t.Parallel()

	var seenCyphers []string
	var seenLimits []any
	handler := &Handler{
		GraphBackend: querycontract.GraphBackendNeo4j,
		Neo4j: graph.FakeGraphReader{RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			seenCyphers = append(seenCyphers, cypher)
			seenLimits = append(seenLimits, params["limit"])
			if strings.Contains(cypher, "n.resource_id STARTS WITH $name") {
				return []map[string]any{
					{"id": "cloud:z-blank", "name": "", "resource_id": "orders-zeta"},
					{"id": "cloud:m-arn", "name": "", "resource_id": "", "arn": "orders-mid"},
				}, nil
			}
			if strings.Contains(cypher, "n.name STARTS WITH $name") {
				return []map[string]any{
					{"id": "cloud:a-named", "name": "orders-alpha", "resource_id": "orders-alpha"},
				}, nil
			}
			return nil, nil
		}},
		Profile: querycontract.ProfileLocalAuthoritative,
	}

	entities, err := handler.ResolveCloudResourceEntities(allScopesContext(context.Background()), "orders", "", 10)
	if err != nil {
		t.Fatalf("ResolveCloudResourceEntities() error = %v", err)
	}
	wantOrder := []string{"cloud:a-named", "cloud:m-arn", "cloud:z-blank"}
	if len(entities) != len(wantOrder) {
		t.Fatalf("len(entities) = %d, want %d (%#v)", len(entities), len(wantOrder), entities)
	}
	for i, wantID := range wantOrder {
		if got := entities[i]["id"]; got != wantID {
			t.Fatalf("entities[%d].id = %#v, want %q", i, got, wantID)
		}
	}
	for _, cypher := range seenCyphers {
		if strings.Contains(cypher, "labels(n) AS labels") {
			t.Fatalf("cloudResourceReturnProjection should not project unused labels(n):\n%s", cypher)
		}
		if strings.Contains(cypher, "ORDER BY coalesce(n.name, n.resource_id") {
			t.Fatalf("ORDER BY coalesce(n.name, ...) defeats index ordering:\n%s", cypher)
		}
		if strings.Contains(cypher, "ORDER BY CASE") {
			t.Fatalf("ORDER BY CASE defeats RANGE index ordering and forces full prefix scan/sort:\n%s", cypher)
		}
		if !strings.Contains(cypher, "ORDER BY n.") || !strings.Contains(cypher, " ASC\nLIMIT $limit") {
			t.Fatalf("seek query must use index-backed ORDER BY n.<prop> ASC LIMIT $limit:\n%s", cypher)
		}
	}

	seenLimits = nil
	if _, err := handler.ResolveCloudResourceEntities(allScopesContext(context.Background()), "orders", "", -5); err != nil {
		t.Fatalf("ResolveCloudResourceEntities(limit=-5) error = %v", err)
	}
	for _, lim := range seenLimits {
		if v, ok := lim.(int); ok && v < 0 {
			t.Fatalf("negative limit %d leaked to Cypher params", v)
		}
	}
}

func TestResolveEntityCloudResourceShortNameSkipsPrefixAndFulltext(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name            string
		query           string
		withFulltext    bool
		directCall      bool
		exactHitID      string
		wantBroadSearch bool
	}{
		{name: "one_char_runs_exact_only", query: "a", exactHitID: "cloud:exact-a"},
		{name: "two_chars_with_ready_fulltext_runs_exact_only", query: "ab", withFulltext: true, exactHitID: "cloud:exact-ab"},
		{name: "padded_two_chars_direct_runs_exact_only", query: " ab ", withFulltext: true, directCall: true},
		{name: "two_multibyte_runes_runs_exact_only", query: "😀😀", withFulltext: true},
		{name: "three_chars_boundary_allows_prefix_and_fulltext", query: "abc", withFulltext: true, wantBroadSearch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var seen []string
			handler := &Handler{
				GraphBackend: querycontract.GraphBackendNeo4j,
				Neo4j: graph.FakeGraphReader{RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
					seen = append(seen, cypher)
					if tc.exactHitID != "" && strings.Contains(cypher, "n.name = $name") {
						return []map[string]any{{"id": tc.exactHitID, "name": tc.query}}, nil
					}
					return nil, nil
				}},
				Profile: querycontract.ProfileLocalAuthoritative,
			}
			if tc.withFulltext {
				handler.InfraSearchKey = newReadyCloudResourceFulltextReader(t, true)
			}

			var gotIDs []string
			if tc.directCall {
				entities, err := handler.ResolveCloudResourceEntities(allScopesContext(context.Background()), tc.query, "", 5)
				if err != nil {
					t.Fatalf("ResolveCloudResourceEntities() error = %v", err)
				}
				for _, e := range entities {
					gotIDs = append(gotIDs, e["id"].(string))
				}
			} else {
				rec := doCloudResourceResolve(handler, `{"name":"`+tc.query+`","type":"cloud_resource","limit":5}`, allScopesContext(context.Background()))
				if got, want := rec.Code, http.StatusOK; got != want {
					t.Fatalf("status = %d, want %d body=%s", got, want, rec.Body.String())
				}
				body := testutil.DecodeResponseBody(t, rec)
				for _, raw := range body["entities"].([]any) {
					gotIDs = append(gotIDs, raw.(map[string]any)["id"].(string))
				}
			}

			if tc.exactHitID != "" {
				if len(gotIDs) != 1 || gotIDs[0] != tc.exactHitID {
					t.Fatalf("entities = %v, want [%s]", gotIDs, tc.exactHitID)
				}
			}

			var sawPrefix, sawUIDPrefix, sawFulltext bool
			var exactCount, prefixCount int
			for _, q := range seen {
				if strings.Contains(q, "STARTS WITH") {
					sawPrefix = true
				}
				if strings.Contains(q, "n.uid STARTS WITH $name") {
					sawUIDPrefix = true
				}
				if strings.Contains(q, "db.index.fulltext.queryNodes") {
					sawFulltext = true
				}
				for _, prop := range []string{"uid", "arn", "resource_id", "name"} {
					if strings.Contains(q, "n."+prop+" = $name") {
						exactCount++
					}
					if strings.Contains(q, "n."+prop+" STARTS WITH $name") {
						prefixCount++
					}
				}
			}
			if exactCount != 4 {
				t.Fatalf("exact seek count = %d, want 4", exactCount)
			}
			wantPrefixCount := 0
			if tc.wantBroadSearch {
				wantPrefixCount = 4
			}
			if prefixCount != wantPrefixCount {
				t.Fatalf("prefix seek count = %d, want %d (queries=%v)", prefixCount, wantPrefixCount, seen)
			}
			if sawPrefix != tc.wantBroadSearch {
				t.Fatalf("sawPrefix = %v, want %v (queries=%v)", sawPrefix, tc.wantBroadSearch, seen)
			}
			if sawUIDPrefix != tc.wantBroadSearch {
				t.Fatalf("sawUIDPrefix = %v, want %v (queries=%v)", sawUIDPrefix, tc.wantBroadSearch, seen)
			}
			if sawFulltext != tc.wantBroadSearch {
				t.Fatalf("sawFulltext = %v, want %v (queries=%v)", sawFulltext, tc.wantBroadSearch, seen)
			}
		})
	}
}

func TestResolveEntityCloudResourceEverySeekUsesIndexBackedOrder(t *testing.T) {
	t.Parallel()

	var seen []string
	handler := &Handler{
		GraphBackend: querycontract.GraphBackendNeo4j,
		Neo4j: graph.FakeGraphReader{RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			seen = append(seen, cypher)
			return nil, nil
		}},
		Profile: querycontract.ProfileLocalAuthoritative,
	}

	scopedCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		AllowedRepositoryIDs: []string{"repo-team-a"},
	})
	for _, ctx := range []context.Context{allScopesContext(context.Background()), scopedCtx} {
		seen = nil
		rec := doCloudResourceResolve(handler, `{"name":"aws-orders","type":"cloud_resource","limit":10}`, ctx)
		if got, want := rec.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d body=%s", got, want, rec.Body.String())
		}
		if len(seen) != 8 {
			t.Fatalf("seek query count = %d, want 8 (4 exact + 4 prefix)", len(seen))
		}
		wantOrder := []struct {
			predicate string
			orderBy   string
		}{
			{"n.uid = $name", "ORDER BY n.uid ASC\nLIMIT $limit"},
			{"n.arn = $name", "ORDER BY n.arn ASC\nLIMIT $limit"},
			{"n.resource_id = $name", "ORDER BY n.resource_id ASC\nLIMIT $limit"},
			{"n.name = $name", "ORDER BY n.name ASC\nLIMIT $limit"},
			{"n.name STARTS WITH $name", "ORDER BY n.name ASC\nLIMIT $limit"},
			{"n.resource_id STARTS WITH $name", "ORDER BY n.resource_id ASC\nLIMIT $limit"},
			{"n.arn STARTS WITH $name", "ORDER BY n.arn ASC\nLIMIT $limit"},
			{"n.uid STARTS WITH $name", "ORDER BY n.uid ASC\nLIMIT $limit"},
		}
		for i, want := range wantOrder {
			q := seen[i]
			if strings.Contains(q, "ORDER BY CASE") {
				t.Fatalf("query[%d] contains ORDER BY CASE:\n%s", i, q)
			}
			if !strings.Contains(q, want.predicate) {
				t.Fatalf("query[%d] missing predicate %q:\n%s", i, want.predicate, q)
			}
			if !strings.Contains(q, want.orderBy) {
				t.Fatalf("query[%d] missing index-ordered %q:\n%s", i, want.orderBy, q)
			}
		}
	}
}

func TestResolveEntityCloudResourceUIDPrefixHonorsScopeAndFloor(t *testing.T) {
	t.Parallel()

	newHandler := func() *Handler {
		return &Handler{
			GraphBackend: querycontract.GraphBackendNeo4j,
			Neo4j: graph.FakeGraphReader{RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if !strings.Contains(cypher, "n.uid STARTS WITH $name") {
					return nil, nil
				}
				if !strings.Contains(cypher, "ORDER BY n.uid ASC\nLIMIT $limit") {
					t.Fatalf("UID prefix query missing ORDER BY n.uid ASC LIMIT $limit:\n%s", cypher)
				}
				const seededUID = "aws:123456789012:us-east-1:aws_rds_instance:orders"
				wantPrefix, _ := params["name"].(string)
				if !strings.HasPrefix(seededUID, wantPrefix) {
					return nil, nil
				}
				if grants, ok := params["scope_grants"].([]string); ok {
					allowed := false
					for _, g := range grants {
						if g == "repo-orders" {
							allowed = true
						}
					}
					if !allowed {
						return nil, nil
					}
				}
				return []map[string]any{{
					"id":            "aws:123456789012:us-east-1:aws_rds_instance:orders",
					"name":          "orders-db",
					"resource_id":   "orders-db",
					"resource_type": "aws_rds_instance",
					"provider":      "aws",
					"repo_id":       "repo-orders",
				}}, nil
			}},
			Profile: querycontract.ProfileLocalAuthoritative,
		}
	}

	t.Run("all_scopes_resolves_uid_prefix", func(t *testing.T) {
		t.Parallel()
		rec := doCloudResourceResolve(newHandler(), `{"name":"aws:1234","type":"cloud_resource","limit":5}`, allScopesContext(context.Background()))
		if got, want := rec.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d body=%s", got, want, rec.Body.String())
		}
		body := testutil.DecodeResponseBody(t, rec)
		entities := body["entities"].([]any)
		if len(entities) != 1 || entities[0].(map[string]any)["id"] != "aws:123456789012:us-east-1:aws_rds_instance:orders" {
			t.Fatalf("entities = %#v, want UID prefix match", entities)
		}
	})

	t.Run("scoped_authorized_resolves_and_unauthorized_excludes", func(t *testing.T) {
		t.Parallel()
		authorizedCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
			Mode:                 auth.AuthModeScoped,
			AllowedRepositoryIDs: []string{"repo-orders"},
		})
		rec := doCloudResourceResolve(newHandler(), `{"name":"aws:1234","type":"cloud_resource","limit":5}`, authorizedCtx)
		if got, want := rec.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d", got, want)
		}
		if entities := testutil.DecodeResponseBody(t, rec)["entities"].([]any); len(entities) != 1 {
			t.Fatalf("authorized entities = %#v, want 1", entities)
		}

		unauthorizedCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
			Mode:                 auth.AuthModeScoped,
			AllowedRepositoryIDs: []string{"repo-other"},
		})
		rec = doCloudResourceResolve(newHandler(), `{"name":"aws:1234","type":"cloud_resource","limit":5}`, unauthorizedCtx)
		if got, want := rec.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d", got, want)
		}
		if entities := testutil.DecodeResponseBody(t, rec)["entities"].([]any); len(entities) != 0 {
			t.Fatalf("unauthorized entities = %#v, want 0", entities)
		}
	})

	t.Run("two_rune_prefix_skips_uid_prefix_seek", func(t *testing.T) {
		t.Parallel()
		rec := doCloudResourceResolve(newHandler(), `{"name":"aw","type":"cloud_resource","limit":5}`, allScopesContext(context.Background()))
		if got, want := rec.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d", got, want)
		}
		if entities := testutil.DecodeResponseBody(t, rec)["entities"].([]any); len(entities) != 0 {
			t.Fatalf("two-rune query entities = %#v, want 0 (prefix skipped below 3 runes)", entities)
		}
	})
}

func TestBuildCloudResourceSeekQueryRejectsUnsupportedPropertyOrOperator(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		property string
		operator string
	}{
		{name: "unsupported_property", property: "region", operator: "="},
		{name: "unsupported_operator", property: "name", operator: "CONTAINS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Fatalf("BuildCloudResourceSeekQuery(%q, %q) did not panic", tc.property, tc.operator)
				}
			}()
			BuildCloudResourceSeekQuery(tc.property, tc.operator, "")
		})
	}
}
