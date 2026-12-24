// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/jackc/pgx/v5"
)

func TestBuildListFindingsFromWinnersQueryOnlyEOL(t *testing.T) {
	t.Parallel()

	readAt := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)

	plainSQL, plainArgs := BuildListFindingsFromWinnersQuery(FindingFilter{
		WorkloadID: "workload:w1",
		Limit:      200,
	}, readAt)
	if strings.Contains(plainSQL, "eol_risk") || strings.Contains(plainSQL, "eol:%") {
		t.Fatalf("BuildListFindingsFromWinnersQuery emitted EOL predicate when OnlyEOL=false:\n%s", plainSQL)
	}

	grantedColumns := map[string]bool{
		"advisory_id": true, "canonical_key": true, "cve_id": true,
		"detection_profile": true, "ecosystem": true, "finding_id": true,
		"image_ref": true, "impact_status": true, "match_reason": true,
		"observed_version": true, "owner_scope_id": true, "package_id": true,
		"payload": true, "priority_bucket": true, "priority_score": true,
		"repository_id": true, "severity_bucket": true, "source_confidence": true,
		"subject_digest": true, "suppression_expires_at": true,
		"suppression_state": true, "winner_fact_id": true, "winner_scope_id": true,
	}
	colRefRe := regexp.MustCompile(`\b(?:w|f)\.([a-z_]+)\b`)

	for _, tc := range []struct {
		name   string
		filter FindingFilter
	}{
		{
			name:   "workload default finding_id sort with cursor",
			filter: FindingFilter{WorkloadID: "workload:w1", AfterFindingID: "finding:10", Limit: 200, OnlyEOL: true},
		},
		{
			name:   "priority_score_desc with cursor and include_suppressed",
			filter: FindingFilter{WorkloadID: "workload:w1", Sort: "priority_score_desc", AfterFindingID: "finding:10", IncludeSuppressed: true, Limit: 50, OnlyEOL: true},
		},
		{
			name:   "suppression_state with repo filter",
			filter: FindingFilter{RepositoryID: "repository:r1", SuppressionState: "accepted_risk", IncludeSuppressed: true, Limit: 25, OnlyEOL: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sqlText, args := BuildListFindingsFromWinnersQuery(tc.filter, readAt)
			assertEveryBoundArgReferenced(t, sqlText, len(args))
			assertOrderByHasNoCaseWhen(t, sqlText)
			if tc.name == "workload default finding_id sort with cursor" && len(args) != len(plainArgs)+1 {
				t.Fatalf("OnlyEOL cursor args len = %d, want %d (cursor +1, OnlyEOL +0)", len(args), len(plainArgs)+1)
			}
			for _, want := range []string{
				"w.advisory_id LIKE 'eol:%'",
				"w.payload->'provenance'->'eol_risk'->>'status'",
				"w.payload->'eol_risk'->>'status'",
			} {
				if !strings.Contains(sqlText, want) {
					t.Fatalf("BuildListFindingsFromWinnersQuery(OnlyEOL=true) missing %q:\n%s", want, sqlText)
				}
			}
			for _, match := range colRefRe.FindAllStringSubmatch(sqlText, -1) {
				if col := match[1]; col != "effective_suppression_state" && !grantedColumns[col] {
					t.Fatalf("BuildListFindingsFromWinnersQuery(OnlyEOL=true) references ungranted column %q", col)
				}
			}
		})
	}
}

func TestListEOLStaticDerivationsKeep32ArgsAndEveryRoutePredicate(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		base    string
		eol     string
		wantSub []string
	}{
		"legacy": {
			base: ListFindingsQuery,
			eol:  ListEOLFindingsQuery,
			wantSub: []string{
				"COALESCE(fact.payload->>'advisory_id', '') LIKE 'eol:%'",
				"fact.payload->'provenance'->'eol_risk'->>'status'",
				"fact.payload->'eol_risk'->>'status'",
			},
		},
		"supports": {
			base: ListFindingsFromSupportsQuery,
			eol:  ListEOLFindingsFromSupportsQuery,
			wantSub: []string{
				"fact.advisory_id LIKE 'eol:%'",
				"fact.payload->'provenance'->'eol_risk'->>'status'",
				"fact.payload->'eol_risk'->>'status'",
				"SELECT * FROM supply_chain_impact_finding_supports WHERE owner_scope_id = ANY($23::text[])",
			},
		},
		"image": {
			base: ListFindingsFromSupportsImageQuery,
			eol:  ListEOLFindingsFromSupportsImageQuery,
			wantSub: []string{
				"image_supports AS MATERIALIZED",
				"fact.advisory_id LIKE 'eol:%'",
				"fact.payload->'provenance'->'eol_risk'->>'status'",
			},
		},
		"supplement": {
			base: ListFindingsFromWinnersSupplementQuery,
			eol:  ListEOLFindingsFromWinnersSupplementQuery,
			wantSub: []string{
				"w.advisory_id LIKE 'eol:%'",
				"w.payload->'provenance'->'eol_risk'->>'status'",
				"AS has_eol",
				"AND source.has_eol",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(tc.base, "eol:%") || strings.Contains(tc.base, "eol_risk") {
				t.Fatalf("non-EOL base query %s must remain unmodified", name)
			}
			assertEveryBoundArgReferenced(t, tc.eol, 32)
			if strings.Contains(tc.eol, "$33") {
				t.Fatalf("%s EOL query must keep 32-parameter signature without $33", name)
			}
			for _, sub := range tc.wantSub {
				if !strings.Contains(tc.eol, sub) {
					t.Fatalf("%s EOL query missing %q:\n%s", name, sub, tc.eol)
				}
			}
		})
	}
}

func TestListSupplyChainImpactFindingsOnlyEOLRoutesThroughAllPaths(t *testing.T) {
	t.Parallel()

	if (FindingFilter{OnlyEOL: true}).HasScope() {
		t.Fatal("HasScope() must remain false when OnlyEOL is set without a scope selector")
	}

	for _, tc := range []struct {
		name      string
		winners   bool
		filter    FindingFilter
		wantQuery string
		wantCache bool
	}{
		{
			name:      "legacy non-EOL keeps ListFindingsQuery",
			winners:   false,
			filter:    FindingFilter{WorkloadID: "wl:1", Limit: 10},
			wantQuery: ListFindingsQuery,
		},
		{
			name:      "legacy OnlyEOL uses ListEOLFindingsQuery",
			winners:   false,
			filter:    FindingFilter{WorkloadID: "wl:1", Limit: 10, OnlyEOL: true},
			wantQuery: ListEOLFindingsQuery,
		},
		{
			name:      "supports grant OnlyEOL uses ListEOLFindingsFromSupportsQuery",
			winners:   true,
			filter:    FindingFilter{WorkloadID: "wl:1", AllowedScopeIDs: []string{"scope:a"}, Limit: 10, OnlyEOL: true},
			wantQuery: ListEOLFindingsFromSupportsQuery,
		},
		{
			name:      "supports image OnlyEOL uses ListEOLFindingsFromSupportsImageQuery",
			winners:   true,
			filter:    FindingFilter{ImageRef: "ghcr.io/a:1", Limit: 10, OnlyEOL: true},
			wantQuery: ListEOLFindingsFromSupportsImageQuery,
		},
		{
			name:      "winners supplement OnlyEOL uses ListEOLFindingsFromWinnersSupplementQuery",
			winners:   true,
			filter:    FindingFilter{WorkloadID: "wl:1", DetectionProfile: ProfilePrecise, Limit: 10, OnlyEOL: true},
			wantQuery: ListEOLFindingsFromWinnersSupplementQuery,
		},
		{
			name:      "winners route OnlyEOL uses dynamic winners query",
			winners:   true,
			filter:    FindingFilter{WorkloadID: "wl:1", Limit: 10, OnlyEOL: true},
			wantCache: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var recordedQuery string
			var recordedArgs []any
			probe := routeQueryer()
			innerOnRows := probe.onRows
			probe.onRows = func(query string) (db.Rows, error) {
				if !strings.Contains(query, "supply_chain_impact_finding_supports_backfill") &&
					query != SelectWinnersWatermarkQuery &&
					!strings.Contains(query, "set_config('jit'") {
					recordedQuery = query
				}
				return innerOnRows(query)
			}
			if tc.wantCache {
				rec := &recordingWinnersQueryer{}
				store := NewPostgresFindingStoreWithReadStore(rec, tc.winners)
				_, _ = store.ListSupplyChainImpactFindings(context.Background(), tc.filter)
				recordedQuery = rec.lastQuery
				recordedArgs = rec.lastArgs
				if len(recordedArgs) < 2 || recordedArgs[0] != pgx.QueryExecModeCacheDescribe {
					t.Fatalf("winners OnlyEOL args = %#v, want pgx.QueryExecModeCacheDescribe prefix", recordedArgs)
				}
				if !strings.Contains(recordedQuery, "w.advisory_id LIKE 'eol:%'") {
					t.Fatalf("winners OnlyEOL SQL missing EOL predicate:\n%s", recordedQuery)
				}
				return
			}
			store := NewPostgresFindingStoreWithReadStore(probe, tc.winners)
			if _, err := store.ListSupplyChainImpactFindings(context.Background(), tc.filter); err != nil {
				t.Fatalf("ListSupplyChainImpactFindings() err = %v", err)
			}
			if recordedQuery != tc.wantQuery {
				t.Fatalf("selected wrong SQL query for %s", tc.name)
			}
		})
	}
}
