// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

func TestBuildListResourcesQueryBindsEveryFilterAsParameter(t *testing.T) {
	t.Parallel()
	hostile := "x'; DROP TABLE kubernetes_live_objects_current; --"
	query, args, err := BuildListResourcesQuery(ResourceFilter{
		Match: ResourceMatch{
			ClusterID: hostile, Namespace: hostile, Kind: hostile, Query: hostile,
			LabelKey: "app", LabelValue: hostile, HasLabel: true, ImageRef: hostile,
			ServiceAccount: hostile, NodeName: hostile, WorkloadID: hostile, Environment: hostile,
			RepoID: hostile, RepoObjectKeys: []ObjectKey{{ClusterID: "c1", ObjectID: "o1"}},
		},
		Grant: ResourceGrant{AllowedScopeIDs: []string{"scope-a"}, AllowedRepositoryIDs: []string{hostile}},
		After: &ResourceKeyset{ClusterID: "c", Namespace: "n", Kind: "k", Name: "a", ObjectID: "o"},
		Limit: 51,
	})
	if err != nil {
		t.Fatalf("BuildListResourcesQuery: %v", err)
	}
	if strings.Contains(query, "DROP TABLE") {
		t.Fatalf("caller value reached SQL text: %s", query)
	}
	for _, want := range []string{
		"cluster_id = $1", "namespace = $2", "kind = $3", "name ILIKE $4",
		"labels @> $5::jsonb", "image_refs @> ARRAY[$6]::text[]",
		"service_account = $7 AND service_account <> ''", "node_name = $8 AND node_name <> ''",
		"workload_id = $9 AND workload_id <> ''", "environment = $10 AND environment <> ''",
		"(scope_id = ANY($11) OR scope_id = ANY($12))",
		"(cluster_id, namespace, kind, name, object_id) > ($13, $14, $15, $16, $17)",
		"WHERE owning_repo_id = $18",
		"UNNEST($19::text[], $20::text[]) AS k(cluster_id, object_id)",
		"ORDER BY obj.cluster_id, obj.namespace, obj.kind, obj.name, obj.object_id\nLIMIT $21",
		"own.owning_repo_id = ANY($22)",
	} {
		if !strings.Contains(query, want) {
			t.Errorf("query missing %q:\n%s", want, query)
		}
	}
	if got, want := len(args), 22; got != want {
		t.Fatalf("args = %d, want %d", got, want)
	}
	if got := args[3]; got != `%x'; DROP TABLE kubernetes\_live\_objects\_current; --%` {
		t.Fatalf("q pattern = %q, want escaped substring", got)
	}
}

func TestBuildListResourcesQueryOmitsUnsetFilters(t *testing.T) {
	t.Parallel()
	query, args, err := BuildListResourcesQuery(ResourceFilter{Grant: ResourceGrant{AllScopes: true}, Limit: 3})
	if err != nil {
		t.Fatalf("BuildListResourcesQuery: %v", err)
	}
	fence := query[:strings.Index(query, "\n)\n")]
	if strings.Contains(fence, "WHERE") || len(args) != 1 {
		t.Fatalf("unfiltered all-scopes query = %q args=%v, want no WHERE in the page fence and only LIMIT", query, args)
	}
	if strings.Contains(query, "obj.owning_repo_id") || strings.Contains(query, "kubernetes_live_objects_current.owning_repo_id") {
		t.Fatalf("list reads the legacy owning_repo_id column:\n%s", query)
	}
}

func TestBuildResourceSummaryQueryAllowlistsGroupBy(t *testing.T) {
	t.Parallel()
	for g, col := range map[ResourceGroupBy]string{
		GroupByCluster: "cluster_id", GroupByNamespace: "namespace", GroupByKind: "kind",
		GroupByEnvironment: "environment", GroupByNodeInstanceType: "node_instance_type",
	} {
		query, _, err := BuildResourceSummaryQuery(ResourceSummaryFilter{GroupBy: g, Grant: ResourceGrant{AllScopes: true}, Limit: 5})
		if err != nil {
			t.Fatalf("%s: %v", g, err)
		}
		if !strings.Contains(query, "SELECT "+col+" AS bucket") || !strings.Contains(query, "GROUP BY "+col) {
			t.Errorf("%s query does not group by %s:\n%s", g, col, query)
		}
		if strings.Contains(query, "<> ''\n  GROUP") {
			t.Errorf("%s query drops the unbound bucket", g)
		}
	}
	_, _, err := BuildResourceSummaryQuery(ResourceSummaryFilter{GroupBy: "name; DROP", Limit: 5})
	if !errors.Is(err, errInvalidResourceFilter) {
		t.Fatalf("unknown group_by err = %v, want errInvalidResourceFilter", err)
	}
	withOffset, args, err := BuildResourceSummaryQuery(ResourceSummaryFilter{
		GroupBy: GroupByKind, Grant: ResourceGrant{AllScopes: true}, Limit: 5, Offset: 10,
	})
	if err != nil || !strings.HasSuffix(withOffset, "LIMIT $1\nOFFSET $2") || len(args) != 2 || args[1] != 10 {
		t.Fatalf("summary with offset = %q args=%v err=%v", withOffset, args, err)
	}
	if _, _, err := BuildResourceSummaryQuery(ResourceSummaryFilter{GroupBy: GroupByKind, Limit: 5, Offset: -1}); !errors.Is(err, errInvalidResourceFilter) {
		t.Fatalf("negative offset err = %v, want errInvalidResourceFilter", err)
	}
}

func TestBuildLookupLiveObjectsQueryRequiresIdentity(t *testing.T) {
	t.Parallel()
	if _, _, err := BuildLookupLiveObjectsQuery(LiveObjectLookup{Limit: 2}); !errors.Is(err, errInvalidResourceFilter) {
		t.Fatalf("identity-free lookup err = %v", err)
	}
	query, args, err := BuildLookupLiveObjectsQuery(LiveObjectLookup{ObjectID: "o", ClusterID: "c", Grant: ResourceGrant{AllScopes: true}, Limit: 2})
	if err != nil || !strings.Contains(query, "object_id = $1") || !strings.Contains(query, "cluster_id = $2") || len(args) != 3 {
		t.Fatalf("lookup = %q %v %v", query, args, err)
	}
}

func TestParseLabelSelectorIsStrict(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "app", "=x", "a=b=c", " app=x"} {
		if _, _, err := parseLabelSelector(bad); err == nil {
			t.Errorf("parseLabelSelector(%q) accepted", bad)
		}
	}
	k, v, err := parseLabelSelector("app.kubernetes.io/name=")
	if err != nil || k != "app.kubernetes.io/name" || v != "" {
		t.Fatalf("empty value selector = %q %q %v", k, v, err)
	}
}

func TestResourceMatchValidateBoundsQ(t *testing.T) {
	t.Parallel()
	if err := (ResourceMatch{Query: "ab"}).validate(); !errors.Is(err, errInvalidResourceFilter) {
		t.Fatalf("two-rune q err = %v", err)
	}
	if err := (ResourceMatch{Query: strings.Repeat("a", resourceFilterMaxBytes+1)}).validate(); err == nil {
		t.Fatal("oversized q accepted")
	}
	if err := (ResourceMatch{Query: "api"}).validate(); err != nil {
		t.Fatalf("three-rune q: %v", err)
	}
}

func TestResourceCursorRoundTripAndBinding(t *testing.T) {
	t.Parallel()
	m := ResourceMatch{ClusterID: "c1", Kind: "Deployment"}
	key := ResourceKeyset{ClusterID: "c1", Namespace: "ns", Kind: "Deployment", Name: "api", ObjectID: "o1"}
	token, err := encodeResourceCursor(m, key)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := decodeResourceCursor(token, m)
	if err != nil || *got != key {
		t.Fatalf("decode = %+v %v", got, err)
	}
	if _, err := decodeResourceCursor(token, ResourceMatch{ClusterID: "c2", Kind: "Deployment"}); !errors.Is(err, errBadResourceCursor) {
		t.Fatalf("cursor reused across filters: %v", err)
	}
	for _, bad := range []string{"", "!!!", strings.Repeat("a", resourceCursorMaxLength+1), "e30"} {
		if _, err := decodeResourceCursor(bad, m); !errors.Is(err, errBadResourceCursor) {
			t.Errorf("decode(%q) err = %v", bad, err)
		}
	}
	// Unknown field fails closed.
	if _, err := decodeResourceCursor("eyJ2IjoxLCJ4IjoxfQ", m); !errors.Is(err, errBadResourceCursor) {
		t.Fatalf("unknown field accepted: %v", err)
	}
}

type recordingQueryer struct{ args []any }

func (q *recordingQueryer) QueryContext(_ context.Context, _ string, args ...any) (db.Rows, error) {
	q.args = args
	return nil, errors.New("stop after recording")
}

func TestPostgresLiveObjectStorePlansWithBoundValues(t *testing.T) {
	t.Parallel()
	q := &recordingQueryer{}
	store := NewPostgresLiveObjectStoreWithReadStore(q)
	_, _ = store.ListLiveObjects(context.Background(), ResourceFilter{Grant: ResourceGrant{AllScopes: true}, Limit: 2})
	if len(q.args) == 0 || q.args[0] != pgx.QueryExecModeCacheDescribe {
		t.Fatalf("list args[0] = %v, want QueryExecModeCacheDescribe", q.args)
	}
	_, _ = store.SummarizeLiveObjects(context.Background(), ResourceSummaryFilter{GroupBy: GroupByKind, Grant: ResourceGrant{AllScopes: true}, Limit: 2})
	if q.args[0] != pgx.QueryExecModeCacheDescribe {
		t.Fatalf("summary args[0] = %v", q.args[0])
	}
	q.args = nil
	if rows, err := store.ListLiveObjects(context.Background(), ResourceFilter{Limit: 2}); err != nil || rows != nil || q.args != nil {
		t.Fatalf("empty grant queried: rows=%v err=%v args=%v", rows, err, q.args)
	}
}

// TestPostgresLiveObjectStoreRefusesUngrantedRepoWithoutQuerying pins the
// store half of the repo_id authorization: a direct store caller that skips
// the handler's binding short-circuit still never reaches the ownership
// table for a repository outside the grant, and gets an empty result, not an
// error or a null page. A granted repo_id still queries.
func TestPostgresLiveObjectStoreRefusesUngrantedRepoWithoutQuerying(t *testing.T) {
	t.Parallel()
	q := &recordingQueryer{}
	store := NewPostgresLiveObjectStoreWithReadStore(q)
	scoped := ResourceGrant{AllowedScopeIDs: []string{"scope-a"}, AllowedRepositoryIDs: []string{"repo-granted"}}
	rows, err := store.ListLiveObjects(context.Background(), ResourceFilter{Match: ResourceMatch{RepoID: "repo-other"}, Grant: scoped, Limit: 2})
	if err != nil || rows == nil || len(rows) != 0 || q.args != nil {
		t.Fatalf("ungranted list: rows=%#v err=%v queried=%v", rows, err, q.args != nil)
	}
	summary, err := store.SummarizeLiveObjects(context.Background(), ResourceSummaryFilter{
		Match: ResourceMatch{RepoID: "repo-other"}, Grant: scoped, GroupBy: GroupByKind, Limit: 2,
	})
	if err != nil || summary.Buckets == nil || len(summary.Buckets) != 0 || summary.TotalObjects != 0 || q.args != nil {
		t.Fatalf("ungranted summary: %+v err=%v queried=%v", summary, err, q.args != nil)
	}
	_, _ = store.ListLiveObjects(context.Background(), ResourceFilter{Match: ResourceMatch{RepoID: "repo-granted"}, Grant: scoped, Limit: 2})
	if q.args == nil {
		t.Fatal("a granted repo_id must reach the database")
	}
}
