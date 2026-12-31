// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

type spyCloudSummaryStore struct {
	calls   []CloudResourceSummaryFilter
	summary CloudResourceSummary
}

func (s *spyCloudSummaryStore) ListCloudResourceIdentities(context.Context, CloudResourceListPageFilter) ([]CloudResourceListIdentity, error) {
	return nil, nil
}

func (s *spyCloudSummaryStore) SummarizeCloudResources(_ context.Context, filter CloudResourceSummaryFilter) (CloudResourceSummary, error) {
	s.calls = append(s.calls, filter)
	return s.summary, nil
}

type spyCloudSummaryGraph struct {
	calls int
	rows  []map[string]any
}

func (g *spyCloudSummaryGraph) Run(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	g.calls++
	return g.rows, nil
}

func (g *spyCloudSummaryGraph) RunSingle(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
	g.calls++
	return nil, nil
}

// TestCloudResourceSummaryCanonicalDenominatorAcrossGroupBy guards eshu#13683:
// when the canonical Postgres owner-ledger summary store is configured, every
// group_by dimension (including resource_type, provider, service_kind,
// account_id, region, management_origin, and include_catalog=true) must answer
// from the same active-generation Postgres denominator instead of splitting
// unscoped non-origin group_by values onto Neo4j (which retained 11,209
// superseded/unstamped nodes in staging).
func TestCloudResourceSummaryCanonicalDenominatorAcrossGroupBy(t *testing.T) {
	t.Parallel()

	const (
		canonicalTotal = int64(38742)
		staleGraphRows = int64(49951)
	)
	graph := &spyCloudSummaryGraph{
		rows: []map[string]any{
			{"key": "aws_ec2_instance", "count": staleGraphRows},
		},
	}
	store := &spyCloudSummaryStore{
		summary: CloudResourceSummary{
			Total: canonicalTotal,
			Groups: []CloudResourceSummaryGroup{
				{Key: "aws_ec2_instance", Count: canonicalTotal},
			},
			TotalGroups:    1,
			HasTotalGroups: true,
		},
	}
	handler := &InfraHandler{
		Neo4j:          graph,
		CloudResources: store,
		Profile:        querycontract.ProfileLocalAuthoritative,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	for _, target := range []string{
		"/api/v0/cloud/resources/summary?provider=aws&group_by=resource_type",
		"/api/v0/cloud/resources/summary?provider=aws&group_by=management_origin",
		"/api/v0/cloud/resources/summary?provider=aws&group_by=provider",
		"/api/v0/cloud/resources/summary?provider=aws&group_by=service_kind",
		"/api/v0/cloud/resources/summary?provider=aws&group_by=account_id",
		"/api/v0/cloud/resources/summary?provider=aws&group_by=region",
		"/api/v0/cloud/resources/summary?provider=aws&group_by=resource_type&include_catalog=true",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d (%s), want 200", target, rec.Code, rec.Body.String())
		}
		var body struct {
			Total int64 `json:"total"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("GET %s decode: %v", target, err)
		}
		if body.Total != canonicalTotal {
			t.Fatalf("GET %s total = %d, want canonical %d (stale Neo4j count = %d)", target, body.Total, canonicalTotal, staleGraphRows)
		}
	}
	if graph.calls != 0 {
		t.Fatalf("Neo4j Run called %d times when Postgres CloudResourceSummaryStore is configured, want 0", graph.calls)
	}
	if len(store.calls) != 7 {
		t.Fatalf("Postgres SummarizeCloudResources called %d times, want 7", len(store.calls))
	}

	// Positive fallback: when no Postgres summary store is wired (graph-only
	// fixture), unscoped non-origin summaries still fall back to Neo4j.
	graphOnly := &spyCloudSummaryGraph{
		rows: []map[string]any{{"key": "aws_ec2_instance", "count": int64(12)}},
	}
	graphOnlyMux := http.NewServeMux()
	(&InfraHandler{Neo4j: graphOnly, Profile: querycontract.ProfileLocalAuthoritative}).Mount(graphOnlyMux)
	rec := httptest.NewRecorder()
	graphOnlyMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/cloud/resources/summary?provider=aws&group_by=resource_type", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("graph-only fallback status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if graphOnly.calls != 1 {
		t.Fatalf("graph-only fallback Neo4j calls = %d, want 1", graphOnly.calls)
	}
}

// TestStampedOriginGroupSummaryAvoidsFullTableDistinctOnScans guards eshu#13683:
// group_by=management_origin (and management_origin=observed summaries) must
// NOT run full-table DISTINCT ON CTE scans over cloud_resource_origin_inputs
// (635 MB heap -> 4-19s latency in staging). Instead, they filter live owners
// first via a materialized live_owner_stamps CTE and run short-circuited
// per-owner LIMIT 1 index-only LATERAL probes on
// cloud_resource_origin_inputs_match_idx.
func TestStampedOriginGroupSummaryAvoidsFullTableDistinctOnScans(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		filter CloudResourceSummaryFilter
	}{
		{
			name:   "unscoped_group_by_management_origin_aws",
			filter: CloudResourceSummaryFilter{GroupBy: "management_origin", Provider: "aws", Limit: 50, AllScopes: true},
		},
		{
			name: "scoped_group_by_management_origin_aws",
			filter: CloudResourceSummaryFilter{
				GroupBy:              "management_origin",
				Provider:             "aws",
				Limit:                50,
				AllScopes:            false,
				AllowedRepositoryIDs: []string{"repository:infra"},
				AllowedScopeIDs:      []string{"aws:cloud:123456789012:us-east-1:s3"},
			},
		},
		{
			name:   "unscoped_observed_resource_type",
			filter: CloudResourceSummaryFilter{GroupBy: "resource_type", Provider: "aws", ManagementOrigin: "observed", Limit: 50, AllScopes: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sqlText, _ := buildCloudResourceSummaryOriginStampedQueryWithMatches(tc.filter, cloudResourceFactMatches{})
			if strings.Contains(sqlText, "DISTINCT ON") {
				t.Fatalf("%s: stamped origin group summary must not run full-table DISTINCT ON scans:\n%s", tc.name, sqlText)
			}
			for _, banned := range []string{
				"active_origin_by_uid AS MATERIALIZED",
				"active_origin_by_raw AS MATERIALIZED",
				"active_origin_state AS MATERIALIZED",
				"fact_records",
			} {
				if strings.Contains(sqlText, banned) {
					t.Errorf("%s: SQL contains banned full-scan fragment %q:\n%s", tc.name, banned, sqlText)
				}
			}
			for _, want := range []string{
				"live_owner_stamps AS MATERIALIZED (",
				"live_origin_stamps AS MATERIALIZED (",
				"live_owners AS MATERIALIZED (",
				"LEFT JOIN LATERAL (",
				"inp.leg = 'identity_uid'",
				"inp.leg = 'identity_raw'",
				"inp.leg = 'tfstate_scan'",
				"ORDER BY inp.observed_at DESC, inp.fact_id DESC\n    LIMIT 1",
				"ARRAY['aws', 'aws_cloud']",
			} {
				if !strings.Contains(sqlText, want) {
					t.Errorf("%s: SQL missing %q:\n%s", tc.name, want, sqlText)
				}
			}
			// Provider filter must run inside live_owners before any LATERAL probe.
			latIdx := strings.Index(sqlText, "LEFT JOIN LATERAL")
			provIdx := strings.Index(sqlText, "ARRAY['aws', 'aws_cloud']")
			if provIdx < 0 || latIdx < 0 || provIdx > latIdx {
				t.Errorf("%s: provider filter (idx=%d) must precede LEFT JOIN LATERAL (idx=%d):\n%s", tc.name, provIdx, latIdx, sqlText)
			}
		})
	}

	// Non-origin stamped summaries (e.g. group_by=resource_type) must also use
	// live_owner_stamps Hash Join and avoid the crushed = 'false' estimate.
	for _, allScopes := range []bool{true, false} {
		filter := CloudResourceSummaryFilter{GroupBy: "resource_type", Provider: "aws", Limit: 50, AllScopes: allScopes}
		if !allScopes {
			filter.AllowedRepositoryIDs = []string{"repository:infra"}
			filter.AllowedScopeIDs = []string{"aws:cloud:123456789012:us-east-1:s3"}
		}
		sqlText, _ := buildCloudResourceSummaryOriginStampedQueryWithMatches(filter, cloudResourceFactMatches{})
		if !strings.Contains(sqlText, "live_owner_stamps AS MATERIALIZED (") {
			t.Errorf("non-origin allScopes=%v: missing live_owner_stamps CTE:\n%s", allScopes, sqlText)
		}
		if strings.Contains(sqlText, "source_is_tombstone' = 'false'") {
			t.Errorf("non-origin allScopes=%v: must use IS DISTINCT FROM 'true' to avoid crushed planner estimate:\n%s", allScopes, sqlText)
		}
	}
}
