// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"database/sql/driver"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
)

// TestBuildListResourcesQueryJoinsOwnershipOutsideThePageFence pins the
// unfiltered list shape: the browse scan and its LIMIT stay inside a
// MATERIALIZED page fence on kubernetes_live_objects_current, and the
// ownership table joins after the fence so the join costs at most Limit
// primary-key probes. owning_repo_id is projected only from the ownership
// table; the legacy column and its predicate are gone.
func TestBuildListResourcesQueryJoinsOwnershipOutsideThePageFence(t *testing.T) {
	t.Parallel()
	query, _, err := BuildListResourcesQuery(ResourceFilter{
		Match: ResourceMatch{Namespace: "payments"}, Grant: ResourceGrant{AllScopes: true}, Limit: 201,
	})
	if err != nil {
		t.Fatalf("BuildListResourcesQuery: %v", err)
	}
	if !strings.HasPrefix(query, "WITH bound AS MATERIALIZED (\nSELECT ") {
		t.Fatalf("list is not fenced in a page CTE:\n%s", query)
	}
	limit := strings.Index(query, "LIMIT $")
	join := strings.Index(query, "LEFT JOIN LATERAL (\nSELECT o.owning_repo_id FROM kubernetes_live_object_ownership_current AS o")
	if limit < 0 || join < limit {
		t.Fatalf("ownership join is not outside the LIMIT (limit at %d, join at %d):\n%s", limit, join, query)
	}
	if !strings.HasSuffix(query, "ORDER BY bound.cluster_id, bound.namespace, bound.kind, bound.name, bound.object_id") {
		t.Fatalf("final select does not re-apply browse order:\n%s", query)
	}
	if !strings.Contains(query, "WHERE o.cluster_id = bound.cluster_id AND o.object_id = bound.object_id\nLIMIT 1\n) AS own ON true") {
		t.Fatalf("ownership join is not a one-row primary-key probe per page row:\n%s", query)
	}
	assertNoLegacyOwningRepo(t, query)
}

// assertNoLegacyOwningRepo fails when a statement reads or filters the legacy
// kubernetes_live_objects_current.owning_repo_id column. The only legal
// mentions are the own.owning_repo_id projection and the ownership table's
// own owning_repo_id equality inside the keys CTE.
func assertNoLegacyOwningRepo(t *testing.T, query string) {
	t.Helper()
	for _, bad := range []string{"page.owning_repo_id", "bound.owning_repo_id", "owning_repo_id <> ''", "lb_hostnames, owning_repo_id"} {
		if strings.Contains(query, bad) {
			t.Errorf("statement reads the legacy owning_repo_id column (%q):\n%s", bad, query)
		}
	}
	for i, line := range strings.Split(query, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "SELECT object_id") && strings.Contains(line, "owning_repo_id") {
			t.Errorf("page fence line %d selects owning_repo_id from the objects table: %s", i, line)
		}
	}
}

// TestBuildListResourcesQueryRepoReadsOwnershipKeysFirst pins the repo_id
// list shape: a keys CTE of the ownership rows for repo_id UNION the zipped
// graph-bound pairs, joined to the objects table by primary key inside the
// fence, then the ownership join outside it. The old three-array exactness
// predicate and the objects-table owner arm are gone.
func TestBuildListResourcesQueryRepoReadsOwnershipKeysFirst(t *testing.T) {
	t.Parallel()
	query, _, err := BuildListResourcesQuery(ResourceFilter{
		Match: ResourceMatch{RepoID: "r", RepoObjectKeys: []ObjectKey{{ClusterID: "c1", ObjectID: "o1"}, {ClusterID: "c2", ObjectID: "o2"}}},
		Grant: ResourceGrant{AllScopes: true}, Limit: 201,
		After: &ResourceKeyset{ClusterID: "c", Namespace: "n", Kind: "k", Name: "a", ObjectID: "o"},
	})
	if err != nil {
		t.Fatalf("repo list: %v", err)
	}
	for _, want := range []string{
		"WITH keys AS (\nSELECT cluster_id, object_id FROM kubernetes_live_object_ownership_current\nWHERE owning_repo_id = $",
		"\nUNION\nSELECT k.cluster_id, k.object_id FROM UNNEST($",
		"::text[]) AS k(cluster_id, object_id)",
		"bound AS MATERIALIZED (\nSELECT ",
		"SELECT obj.*\nFROM keys\nCROSS JOIN LATERAL (\nSELECT ",
		"FROM kubernetes_live_objects_current\nWHERE cluster_id = keys.cluster_id\n  AND object_id = keys.object_id\n",
		"\nLIMIT 1\n) AS obj\nORDER BY obj.cluster_id, obj.namespace, obj.kind, obj.name, obj.object_id\nLIMIT $",
		"\nFROM bound\nLEFT JOIN LATERAL (\nSELECT o.owning_repo_id FROM kubernetes_live_object_ownership_current AS o",
		"ORDER BY bound.cluster_id, bound.namespace, bound.kind, bound.name, bound.object_id",
	} {
		if !strings.Contains(query, want) {
			t.Errorf("repo list missing %q:\n%s", want, query)
		}
	}
	for _, bad := range []string{"chr(31)", "cluster_id = ANY(", "object_id = ANY("} {
		if strings.Contains(query, bad) {
			t.Errorf("repo list kept the old exactness predicate %q:\n%s", bad, query)
		}
	}
	assertNoLegacyOwningRepo(t, query)
	noKeys, _, err := BuildListResourcesQuery(ResourceFilter{Match: ResourceMatch{RepoID: "r"}, Grant: ResourceGrant{AllScopes: true}, Limit: 5})
	if err != nil || strings.Contains(noKeys, "UNION") || strings.Contains(noKeys, "UNNEST") {
		t.Fatalf("repo list with no bound keys must read only the ownership rows: %v\n%s", err, noKeys)
	}
}

// TestBuildLookupLiveObjectsQueryZipsKeysThroughUnnest pins the keyed lookup:
// zipped UNNEST pairs, DISTINCT so a repeated key never repeats its row,
// joined by primary key inside the fence, ownership outside it. The object id
// anchor lookup is fenced too.
func TestBuildLookupLiveObjectsQueryZipsKeysThroughUnnest(t *testing.T) {
	t.Parallel()
	query, args, err := BuildLookupLiveObjectsQuery(LiveObjectLookup{
		Keys:  []ObjectKey{{ClusterID: "c", ObjectID: "o"}, {ClusterID: "c", ObjectID: "o"}},
		Grant: ResourceGrant{AllScopes: true}, Limit: 501,
	})
	if err != nil {
		t.Fatalf("keyed lookup: %v", err)
	}
	for _, want := range []string{
		"WITH keys AS (\nSELECT DISTINCT k.cluster_id, k.object_id FROM UNNEST($1::text[], $2::text[]) AS k(cluster_id, object_id)\n)",
		"bound AS MATERIALIZED (\nSELECT ",
		"SELECT obj.*\nFROM keys\nCROSS JOIN LATERAL (\nSELECT ",
		"WHERE cluster_id = keys.cluster_id\n  AND object_id = keys.object_id\nLIMIT 1\n) AS obj\nORDER BY obj.cluster_id",
		"\nLIMIT $3\n)",
		"\nFROM bound\nLEFT JOIN LATERAL (\nSELECT o.owning_repo_id FROM kubernetes_live_object_ownership_current AS o",
	} {
		if !strings.Contains(query, want) {
			t.Errorf("keyed lookup missing %q:\n%s", want, query)
		}
	}
	if strings.Contains(query, "chr(31)") || len(args) != 3 {
		t.Errorf("keyed lookup kept the three-array hack or mis-numbered args (%d):\n%s", len(args), query)
	}
	assertNoLegacyOwningRepo(t, query)

	anchor, _, err := BuildLookupLiveObjectsQuery(LiveObjectLookup{ObjectID: "o", ClusterID: "c", Grant: ResourceGrant{AllScopes: true}, Limit: 2})
	if err != nil || !strings.HasPrefix(anchor, "WITH bound AS MATERIALIZED (\nSELECT ") ||
		!strings.Contains(anchor, "WHERE object_id = $1\n  AND cluster_id = $2") ||
		strings.Contains(anchor, "keys") {
		t.Fatalf("object id lookup shape: %v\n%s", err, anchor)
	}
	assertNoLegacyOwningRepo(t, anchor)
}

// TestBuildResourceSummaryQueryJoinsOwnershipOnlyForRepoID pins that a summary
// without repo_id reads the objects table alone, and a repo_id summary joins
// the same keys CTE the list uses.
func TestBuildResourceSummaryQueryJoinsOwnershipOnlyForRepoID(t *testing.T) {
	t.Parallel()
	plain, _, err := BuildResourceSummaryQuery(ResourceSummaryFilter{
		GroupBy: GroupByKind, Grant: ResourceGrant{AllScopes: true}, Limit: 5,
		Match: ResourceMatch{RepoObjectKeys: []ObjectKey{{ClusterID: "c", ObjectID: "o"}}},
	})
	if err != nil {
		t.Fatalf("plain summary: %v", err)
	}
	if strings.Contains(plain, "ownership") || strings.Contains(plain, "keys") || strings.Contains(plain, "JOIN") || strings.Contains(plain, "LATERAL") {
		t.Fatalf("summary without repo_id carries the ownership join:\n%s", plain)
	}
	repo, _, err := BuildResourceSummaryQuery(ResourceSummaryFilter{
		GroupBy: GroupByKind, Grant: ResourceGrant{AllScopes: true}, Limit: 5,
		Match: ResourceMatch{RepoID: "r", RepoObjectKeys: []ObjectKey{{ClusterID: "c", ObjectID: "o"}}},
	})
	if err != nil {
		t.Fatalf("repo summary: %v", err)
	}
	for _, want := range []string{
		"WITH keys AS (\nSELECT cluster_id, object_id FROM kubernetes_live_object_ownership_current\nWHERE owning_repo_id = $1",
		"\nUNION\nSELECT k.cluster_id, k.object_id FROM UNNEST($2::text[], $3::text[]) AS k(cluster_id, object_id)",
		"FROM keys\n  CROSS JOIN LATERAL (\n  SELECT kind, observed_at\n  FROM kubernetes_live_objects_current\nWHERE cluster_id = keys.cluster_id\n  AND object_id = keys.object_id\n  LIMIT 1\n  ) AS obj\n  GROUP BY obj.kind",
	} {
		if !strings.Contains(repo, want) {
			t.Errorf("repo summary missing %q:\n%s", want, repo)
		}
	}
	assertNoLegacyOwningRepo(t, repo)
}

// TestBuildersRefuseUngrantedRepoID pins the builder half of the defence in
// depth: a repo_id outside the grant never renders the owning-rows arm.
func TestBuildersRefuseUngrantedRepoID(t *testing.T) {
	t.Parallel()
	scoped := ResourceGrant{AllowedScopeIDs: []string{"scope-a"}}
	match := ResourceMatch{RepoID: "repo-other"}
	if _, _, err := BuildListResourcesQuery(ResourceFilter{Match: match, Grant: scoped, Limit: 5}); !errors.Is(err, errRepoNotGranted) {
		t.Errorf("list err = %v, want errRepoNotGranted", err)
	}
	if _, _, err := BuildResourceSummaryQuery(ResourceSummaryFilter{Match: match, Grant: scoped, GroupBy: GroupByKind, Limit: 5}); !errors.Is(err, errRepoNotGranted) {
		t.Errorf("summary err = %v, want errRepoNotGranted", err)
	}
	if _, _, err := BuildListResourcesQuery(ResourceFilter{Match: ResourceMatch{RepoID: "scope-a"}, Grant: scoped, Limit: 5}); err != nil {
		t.Errorf("a repo_id inside the grant union must render: %v", err)
	}
}

var ownerGrantArg = regexp.MustCompile(`own\.owning_repo_id = ANY\(\$(\d+)\)`)

// sqlOwnerRedacts runs the redaction the list SQL renders for grant against
// owner, in Go: it finds the bound $grant_ids array and applies the CASE.
func sqlOwnerRedacts(t *testing.T, g ResourceGrant, owner string) (visible bool) {
	t.Helper()
	query, args, err := BuildListResourcesQuery(ResourceFilter{Grant: g, Limit: 5})
	if err != nil {
		t.Fatalf("BuildListResourcesQuery: %v", err)
	}
	m := ownerGrantArg.FindStringSubmatch(query)
	if g.AllScopes {
		if m != nil || !strings.Contains(query, "COALESCE(own.owning_repo_id, '') AS owning_repo_id") {
			t.Fatalf("all-scopes caller must project the owner unredacted:\n%s", query)
		}
		return owner != ""
	}
	if m == nil || !strings.Contains(query, "CASE WHEN own.owning_repo_id IS NOT NULL AND own.owning_repo_id = ANY($"+m[1]+") THEN own.owning_repo_id ELSE '' END AS owning_repo_id") {
		t.Fatalf("scoped caller owner is not redacted by the grant union:\n%s", query)
	}
	n, _ := strconv.Atoi(m[1])
	value, err := args[n-1].(driver.Valuer).Value()
	if err != nil {
		t.Fatalf("encode grant ids: %v", err)
	}
	var ids []string
	if err := array.Of(&ids).Scan(value); err != nil {
		t.Fatalf("decode grant ids %v: %v", value, err)
	}
	return owner != "" && slices.Contains(ids, owner)
}

// TestOwnerRedactionMatchesAllowsID is the parity proof: for every grant shape
// the SQL redaction shows an owner exactly when ResourceGrant.allowsID admits
// it. The SQL form is exact where allowsID trims, so a padded id is the one
// place SQL may only be stricter, never looser.
func TestOwnerRedactionMatchesAllowsID(t *testing.T) {
	t.Parallel()
	grants := map[string]ResourceGrant{
		"all scopes":     {AllScopes: true},
		"all scopes+ids": {AllScopes: true, AllowedRepositoryIDs: []string{"repo-a"}},
		"empty":          {},
		"scope only":     {AllowedScopeIDs: []string{"scope-a", "scope-b"}},
		"repo only":      {AllowedRepositoryIDs: []string{"repo-a", "repo-b"}},
		"mixed":          {AllowedScopeIDs: []string{"scope-a", " scope-pad "}, AllowedRepositoryIDs: []string{"repo-a", "", "repo-a"}},
	}
	// "" is not an owner: the ownership table's CHECK forbids it and a missing
	// ownership row projects "", so every grant shows "" as "".
	owners := []string{"repo-a", "repo-b", "scope-a", "scope-pad", "repo-x"}
	for name, g := range grants {
		for _, owner := range owners {
			if got, want := sqlOwnerRedacts(t, g, owner), g.allowsID(owner); got != want {
				t.Errorf("%s: owner %q SQL visible=%v, allowsID=%v", name, owner, got, want)
			}
		}
	}
	padded := ResourceGrant{AllowedRepositoryIDs: []string{"repo-a"}}
	if sqlOwnerRedacts(t, padded, " repo-a ") && !padded.allowsID(" repo-a ") {
		t.Error("SQL redaction is looser than allowsID for a padded owner")
	}
}
