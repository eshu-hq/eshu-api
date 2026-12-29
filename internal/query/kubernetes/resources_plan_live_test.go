// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
)

// explain runs EXPLAIN (ANALYZE, BUFFERS) on the exact statement and bound
// values the store sends, through the production exec mode (a custom plan per
// read, QueryExecModeCacheDescribe), with no planner setting changed.
func (p *planDB) explain(t *testing.T, query string, args []any) []string {
	t.Helper()
	rows, err := p.store.reader.QueryContext(context.Background(), "EXPLAIN (ANALYZE, BUFFERS) "+query, withExecMode(args)...)
	if err != nil {
		t.Fatalf("EXPLAIN: %v\n%s", err, query)
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan plan line: %v", err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read plan: %v", err)
	}
	return lines
}

var execTime = regexp.MustCompile(`Execution Time: ([0-9.]+) ms`)

// requireNoSeqScan fails when the plan scans either table sequentially, and
// logs the plan so a reviewer reads the shipped shape in the test output.
func requireNoSeqScan(t *testing.T, name string, plan []string) {
	t.Helper()
	text := strings.Join(plan, "\n")
	ms := "?"
	if m := execTime.FindStringSubmatch(text); m != nil {
		ms = m[1]
	}
	t.Logf("%s: execution %s ms\n%s", name, ms, text)
	for _, table := range []string{liveObjectsTable, liveOwnershipTable} {
		if strings.Contains(text, "Seq Scan on "+table) {
			t.Errorf("%s: sequential scan on %s", name, table)
		}
	}
}

// TestLiveObjectReadPlansAvoidSeqScans proves, on a 52k-object / 20k-owner
// fixture planned by the Postgres the fixture server runs (PG 18), that no
// shipped live object read scans either table sequentially: not the browse
// page, not the repo_id list or summary, not the 501-key lookup. Each shape
// runs for an all-scopes caller and a scoped caller (grant redaction in the
// projection must not change the plan).
func TestLiveObjectReadPlansAvoidSeqScans(t *testing.T) {
	dsn := os.Getenv("ESHU_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("ESHU_TEST_PG_DSN not set; the PG 18 plan proof needs a disposable Postgres")
	}
	p := openPlanDB(t, dsn)
	all := ResourceGrant{AllScopes: true}
	scoped := ResourceGrant{
		AllowedScopeIDs:      []string{scopeID(0), scopeID(1)},
		AllowedRepositoryIDs: []string{planHotRepo, planOtherRepo, planSparseRepo},
	}
	grants := map[string]ResourceGrant{"all-scopes": all, "scoped": scoped}
	for gname, grant := range grants {
		t.Run(gname+"/browse", func(t *testing.T) {
			q, args, err := BuildListResourcesQuery(ResourceFilter{Grant: grant, Limit: resourceMaxLimit + 1})
			if err != nil {
				t.Fatal(err)
			}
			requireNoSeqScan(t, "browse", p.explain(t, q, args))
		})
		t.Run(gname+"/browse_filtered", func(t *testing.T) {
			q, args, err := BuildListResourcesQuery(ResourceFilter{
				Grant: grant, Limit: resourceMaxLimit + 1,
				Match: ResourceMatch{ClusterID: "c00", Namespace: "ns-03"},
				After: &ResourceKeyset{ClusterID: "c00", Namespace: "ns-03", Kind: "Deployment", Name: "name-000000", ObjectID: "obj-000000"},
			})
			if err != nil {
				t.Fatal(err)
			}
			requireNoSeqScan(t, "browse_filtered", p.explain(t, q, args))
		})
		for _, repo := range []string{planHotRepo, planSparseRepo} {
			t.Run(gname+"/repo_list/"+repo, func(t *testing.T) {
				q, args, err := BuildListResourcesQuery(ResourceFilter{
					Grant: grant, Limit: resourceMaxLimit + 1,
					Match: ResourceMatch{RepoID: repo, RepoObjectKeys: boundKeys(planBoundKeys, 104, 7)},
				})
				if err != nil {
					t.Fatal(err)
				}
				requireNoSeqScan(t, "repo_list", p.explain(t, q, args))
			})
		}
		t.Run(gname+"/repo_list_keys_only", func(t *testing.T) {
			q, args, err := BuildListResourcesQuery(ResourceFilter{
				Grant: grant, Limit: resourceMaxLimit + 1,
				Match: ResourceMatch{RepoID: planSparseRepo, RepoObjectKeys: boundKeys(planBoundKeys, 104, 7)},
			})
			if err != nil {
				t.Fatal(err)
			}
			requireNoSeqScan(t, "repo_list_keys", p.explain(t, q, args))
		})
		t.Run(gname+"/keyed_lookup_501", func(t *testing.T) {
			q, args, err := BuildLookupLiveObjectsQuery(LiveObjectLookup{Keys: boundKeys(planLookupKeys, 103, 5), Grant: grant, Limit: planLookupKeys})
			if err != nil {
				t.Fatal(err)
			}
			requireNoSeqScan(t, "keyed_lookup", p.explain(t, q, args))
		})
		t.Run(gname+"/anchor_lookup", func(t *testing.T) {
			q, args, err := BuildLookupLiveObjectsQuery(LiveObjectLookup{ObjectID: "obj-000007", Grant: grant, Limit: 2})
			if err != nil {
				t.Fatal(err)
			}
			requireNoSeqScan(t, "anchor_lookup", p.explain(t, q, args))
		})
		for _, repo := range []string{planHotRepo, planSparseRepo} {
			t.Run(gname+"/repo_summary/"+repo, func(t *testing.T) {
				q, args, err := BuildResourceSummaryQuery(ResourceSummaryFilter{
					Grant: grant, GroupBy: GroupByKind, Limit: resourceMaxLimit + 1,
					Match: ResourceMatch{RepoID: repo, RepoObjectKeys: boundKeys(planBoundKeys, 104, 7)},
				})
				if err != nil {
					t.Fatal(err)
				}
				requireNoSeqScan(t, "repo_summary", p.explain(t, q, args))
			})
		}
	}
}

// truthOwners reads the ownership table directly: the ground truth every
// store read is compared against.
func (p *planDB) truthOwners(t *testing.T) map[ObjectKey]string {
	t.Helper()
	rows, err := p.pool.Query(context.Background(), "SELECT cluster_id, object_id, owning_repo_id FROM kubernetes_live_object_ownership_current")
	if err != nil {
		t.Fatalf("read ownership truth: %v", err)
	}
	defer rows.Close()
	out := map[ObjectKey]string{}
	for rows.Next() {
		var k ObjectKey
		var owner string
		if err := rows.Scan(&k.ClusterID, &k.ObjectID, &owner); err != nil {
			t.Fatal(err)
		}
		out[k] = owner
	}
	return out
}

// pageAll pages the store until the list is exhausted and returns every row.
func (p *planDB) pageAll(t *testing.T, match ResourceMatch, grant ResourceGrant) []ResourceRow {
	t.Helper()
	var all []ResourceRow
	var after *ResourceKeyset
	for {
		rows, err := p.store.ListLiveObjects(context.Background(), ResourceFilter{Match: match, Grant: grant, After: after, Limit: resourceMaxLimit + 1})
		if err != nil {
			t.Fatalf("ListLiveObjects: %v", err)
		}
		page := rows
		if len(page) > resourceMaxLimit {
			page = page[:resourceMaxLimit]
		}
		all = append(all, page...)
		if len(rows) <= resourceMaxLimit {
			return all
		}
		ks := page[len(page)-1].keyset()
		after = &ks
	}
}

// TestLiveObjectReadsRedactOwnersByGrant proves against Postgres that every
// read projects owning_repo_id only from the ownership table, redacts it to ""
// outside the caller's grant exactly as ResourceGrant.allowsID decides, never
// reads the legacy column, and still pages the repo_id list completely.
func TestLiveObjectReadsRedactOwnersByGrant(t *testing.T) {
	dsn := os.Getenv("ESHU_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("ESHU_TEST_PG_DSN not set; the redaction proof needs a disposable Postgres")
	}
	p := openPlanDB(t, dsn)
	ctx := context.Background()
	// Poison the legacy column: a read that touched it would surface repo-legacy.
	if _, err := p.pool.Exec(ctx, "UPDATE kubernetes_live_objects_current SET owning_repo_id = 'repo-legacy' WHERE object_id < 'obj-000200'"); err != nil {
		t.Fatalf("poison legacy column: %v", err)
	}
	truth := p.truthOwners(t)
	if len(truth) != planOwned {
		t.Fatalf("fixture owners = %d, want %d", len(truth), planOwned)
	}
	grants := map[string]ResourceGrant{
		"all-scopes": {AllScopes: true},
		"scoped": {
			AllowedScopeIDs:      []string{scopeID(0), scopeID(1)},
			AllowedRepositoryIDs: []string{planHotRepo, planOtherRepo},
		},
	}
	for name, grant := range grants {
		t.Run(name+"/browse_redaction", func(t *testing.T) {
			rows := p.pageAll(t, ResourceMatch{}, grant)
			wantRows := planObjects
			if !grant.AllScopes {
				wantRows = planObjects / planClusters * 2
			}
			if len(rows) != wantRows {
				t.Fatalf("browse rows = %d, want %d", len(rows), wantRows)
			}
			for _, r := range rows {
				owner := truth[ObjectKey{ClusterID: r.ClusterID, ObjectID: r.ObjectID}]
				want := ""
				if owner != "" && grant.allowsID(owner) {
					want = owner
				}
				if r.OwningRepoID != want {
					t.Fatalf("%s/%s owner = %q, want %q (truth %q)", r.ClusterID, r.ObjectID, r.OwningRepoID, want, owner)
				}
			}
		})
		t.Run(name+"/repo_list_pages_completely", func(t *testing.T) {
			rows := p.pageAll(t, ResourceMatch{RepoID: planHotRepo}, grant)
			want := 0
			for k, owner := range truth {
				if owner == planHotRepo && (grant.AllScopes || k.ClusterID == "c00" || k.ClusterID == "c01") {
					want++
				}
			}
			if len(rows) != want || want == 0 {
				t.Fatalf("repo list rows = %d, want %d", len(rows), want)
			}
			seen := map[ObjectKey]bool{}
			for _, r := range rows {
				k := ObjectKey{ClusterID: r.ClusterID, ObjectID: r.ObjectID}
				if seen[k] || r.OwningRepoID != planHotRepo {
					t.Fatalf("row %v duplicated or owned by %q", k, r.OwningRepoID)
				}
				seen[k] = true
			}
			sum, err := p.store.SummarizeLiveObjects(ctx, ResourceSummaryFilter{
				Match: ResourceMatch{RepoID: planHotRepo}, Grant: grant, GroupBy: GroupByCluster, Limit: resourceMaxLimit + 1,
			})
			if err != nil || int(sum.TotalObjects) != want {
				t.Fatalf("repo summary total = %d err=%v, want %d", sum.TotalObjects, err, want)
			}
		})
		t.Run(name+"/graph_bound_keys_keep_their_own_owner", func(t *testing.T) {
			keys := boundKeys(planLookupKeys, 103, 5)
			keys = append(keys, keys[0])
			rows, err := p.store.LookupLiveObjects(ctx, LiveObjectLookup{Keys: keys, Grant: grant, Limit: planLookupKeys})
			if err != nil {
				t.Fatal(err)
			}
			seen := map[ObjectKey]bool{}
			for _, r := range rows {
				k := ObjectKey{ClusterID: r.ClusterID, ObjectID: r.ObjectID}
				if seen[k] {
					t.Fatalf("keyed lookup repeated %v", k)
				}
				seen[k] = true
				owner := truth[k]
				if want := map[bool]string{true: owner, false: ""}[owner != "" && grant.allowsID(owner)]; r.OwningRepoID != want {
					t.Fatalf("%v owner = %q, want %q", k, r.OwningRepoID, want)
				}
			}
			if grant.AllScopes && len(rows) != planLookupKeys {
				t.Fatalf("keyed lookup rows = %d, want %d", len(rows), planLookupKeys)
			}
		})
	}
	t.Run("legacy_column_is_never_read", func(t *testing.T) {
		rows := p.pageAll(t, ResourceMatch{RepoID: "repo-legacy"}, ResourceGrant{AllScopes: true})
		if len(rows) != 0 {
			t.Fatalf("repo_id on the legacy-only value returned %d rows", len(rows))
		}
	})
	t.Run("ungranted_repo_returns_nothing_from_the_store", func(t *testing.T) {
		rows, err := p.store.ListLiveObjects(ctx, ResourceFilter{
			Match: ResourceMatch{RepoID: "repo-12"}, Grant: grants["scoped"], Limit: resourceMaxLimit + 1,
		})
		if err != nil || len(rows) != 0 {
			t.Fatalf("ungranted repo rows = %d err=%v", len(rows), err)
		}
	})
}
