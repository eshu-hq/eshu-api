// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"fmt"
	"strings"
	"testing"
)

// The #13513 live QA audit saw group_by=region return separate buckets for
// "US" and "us". Both summary paths and the region filter must fold case so
// persisted mixed-case rows collapse into one lowercase bucket.

const (
	wantPostgresRegionGroupExpr = "COALESCE(NULLIF(LOWER(BTRIM(owner.winning_row->>'region')), ''), 'unknown')"
	wantNeo4jRegionGroupExpr    = "CASE WHEN n.region IS NOT NULL AND trim(n.region) <> '' THEN toLower(trim(n.region)) ELSE 'unknown' END"
)

// TestCloudResourceSummaryGroupExprRegionFoldsCase pins the Postgres bucket
// key: trimmed, lowercased, with blank/NULL regions kept as the "unknown"
// sentinel (NULLIF runs after the fold, so whitespace-only still maps to it).
func TestCloudResourceSummaryGroupExprRegionFoldsCase(t *testing.T) {
	t.Parallel()

	if got := cloudResourceSummaryGroupExpr("region", ""); got != wantPostgresRegionGroupExpr {
		t.Fatalf("region group expr =\n%s\nwant\n%s", got, wantPostgresRegionGroupExpr)
	}
	// Other identifiers are case-sensitive and must not be folded by this fix.
	for _, groupBy := range []string{"account_id", "service_kind", "resource_type"} {
		if got := cloudResourceSummaryGroupExpr(groupBy, ""); strings.Contains(got, "LOWER(") {
			t.Fatalf("%s group expr must stay case-preserving, got %s", groupBy, got)
		}
	}
}

// TestCloudResourceNeo4jSummaryGroupExprRegionFoldsCase pins the Neo4j bucket
// key to the same canonical form as the Postgres path and the provider branch.
func TestCloudResourceNeo4jSummaryGroupExprRegionFoldsCase(t *testing.T) {
	t.Parallel()

	if got := cloudResourceNeo4jSummaryGroupExpr("region"); got != wantNeo4jRegionGroupExpr {
		t.Fatalf("region group expr =\n%s\nwant\n%s", got, wantNeo4jRegionGroupExpr)
	}
	for _, groupBy := range []string{"account_id", "service_kind", "resource_type"} {
		if got := cloudResourceNeo4jSummaryGroupExpr(groupBy); strings.Contains(got, "toLower(") {
			t.Fatalf("%s group expr must stay case-preserving, got %s", groupBy, got)
		}
	}
}

// TestCloudResourceNeo4jSummaryRegionFilterIsCaseInsensitive keeps the
// summary filter consistent with its bucket key: region=us must count rows
// stored as "US" because they land in the "us" bucket.
func TestCloudResourceNeo4jSummaryRegionFilterIsCaseInsensitive(t *testing.T) {
	t.Parallel()

	cypher, params := buildCloudResourceNeo4jSummaryQuery("region", cloudResourceListFilter{Region: "US"})
	if !strings.Contains(cypher, "toLower(trim(n.region)) = toLower(trim($region))") {
		t.Fatalf("region predicate is not case-insensitive:\n%s", cypher)
	}
	if strings.Contains(cypher, "n.region = $region") {
		t.Fatalf("exact-match region predicate must be gone:\n%s", cypher)
	}
	if got := params["region"]; got != "US" {
		t.Fatalf("params[region] = %v, want the caller value bound verbatim", got)
	}
}

// TestCloudResourceListQueryRegionFilterIsCaseInsensitive pins the Postgres
// list predicate: persisted "US" and "us" rows both match region=us, the
// value is bound (never interpolated), and arg numbering stays contiguous.
func TestCloudResourceListQueryRegionFilterIsCaseInsensitive(t *testing.T) {
	t.Parallel()

	for _, region := range []string{"us", "US", " East US "} {
		query, args := buildCloudResourceIdentityListQuery(CloudResourceListPageFilter{
			AllScopes: true, Region: region, Limit: 10,
		})
		var regionArg string
		for i, arg := range args {
			if s, ok := arg.(string); ok && s == region {
				regionArg = fmt.Sprintf("$%d", i+1)
			}
		}
		if regionArg == "" {
			t.Fatalf("region %q not bound in args %v", region, args)
		}
		want := "LOWER(BTRIM(owner.winning_row->>'region')) = LOWER(BTRIM(" + regionArg + "::text))"
		if !strings.Contains(query, want) {
			t.Fatalf("region %q: query missing %q:\n%s", region, want, query)
		}
		if strings.Contains(query, "owner.winning_row->>'region' = ") {
			t.Fatalf("region %q: exact-match predicate must be gone:\n%s", region, query)
		}
	}
}
