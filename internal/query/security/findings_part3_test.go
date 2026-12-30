// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/querycontract/fields"
)

func TestListCloudSecurityFindingsPaginationBoundaries(t *testing.T) {
	t.Parallel()

	makeRow := func(uid string) map[string]any {
		return map[string]any{
			"uid":            uid,
			"provider":       "aws",
			"source_service": "guardduty",
			"account_id":     "111122223333",
			"region":         "us-east-1",
			"finding_id":     uid,
			"dedup_key":      uid,
			"finding_type":   "Recon:EC2/Portscan",
			"severity_label": "HIGH",
			"severity_rank":  int64(4),
			"record_state":   "ACTIVE",
		}
	}

	cases := []struct {
		name              string
		query             string
		rows              []map[string]any
		total             int64
		wantCountCalls    int
		wantRet           int
		wantTotal         int
		wantPages         int
		wantPage          int
		wantMore          bool
		wantNext          int
		wantNotObservedOm bool
	}{
		{
			name:              "empty",
			query:             "?limit=2&offset=0",
			rows:              nil,
			total:             0,
			wantCountCalls:    0,
			wantRet:           0,
			wantTotal:         0,
			wantPages:         0,
			wantPage:          1,
			wantMore:          false,
			wantNotObservedOm: true,
		},
		{
			name:           "exact multiple total == limit",
			query:          "?limit=2&offset=0",
			rows:           []map[string]any{makeRow("f1"), makeRow("f2")},
			total:          2,
			wantCountCalls: 0,
			wantRet:        2,
			wantTotal:      2,
			wantPages:      1,
			wantPage:       1,
			wantMore:       false,
		},
		{
			name:           "total == limit + 1 first page",
			query:          "?limit=2&offset=0",
			rows:           []map[string]any{makeRow("f1"), makeRow("f2"), makeRow("f3")},
			total:          3,
			wantCountCalls: 1,
			wantRet:        2,
			wantTotal:      3,
			wantPages:      2,
			wantPage:       1,
			wantMore:       true,
			wantNext:       2,
		},
		{
			name:           "total == limit + 1 last page",
			query:          "?limit=2&offset=2",
			rows:           []map[string]any{makeRow("f3")},
			total:          3,
			wantCountCalls: 0,
			wantRet:        1,
			wantTotal:      3,
			wantPages:      2,
			wantPage:       2,
			wantMore:       false,
		},
		{
			name:              "past-end offset preserves exact total and suppresses NOT_OBSERVED omission",
			query:             "?limit=2&offset=50",
			rows:              nil,
			total:             3,
			wantCountCalls:    1,
			wantRet:           0,
			wantTotal:         3,
			wantPages:         2,
			wantPage:          26,
			wantMore:          false,
			wantNotObservedOm: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			countCalls := 0
			graph := &scriptedSecurityGraph{
				run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
					switch {
					case strings.Contains(cypher, "UNWIND $finding_uids"):
						return nil, nil
					case strings.Contains(strings.ToLower(cypher), " as total"):
						countCalls++
						return []map[string]any{{"total": tc.total}}, nil
					default:
						return tc.rows, nil
					}
				},
			}
			h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
			mux := http.NewServeMux()
			h.Mount(mux)

			req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings"+tc.query, nil)
			req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			if countCalls != tc.wantCountCalls {
				t.Fatalf("count(f) queries = %d, want %d", countCalls, tc.wantCountCalls)
			}
			var env struct {
				Data  SecurityFindingsResponse     `json:"data"`
				Truth *querycontract.TruthEnvelope `json:"truth"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			p := env.Data.Pagination
			if p.Mode != pagination.ModeOffset || p.Returned != tc.wantRet || p.TotalCount != tc.wantTotal ||
				p.TotalCountAccuracy != pagination.AccuracyExact || p.TotalPages != tc.wantPages ||
				p.CurrentPage != tc.wantPage || p.HasMore != tc.wantMore {
				t.Fatalf("pagination = %+v, want ret=%d total=%d pages=%d page=%d more=%v",
					p, tc.wantRet, tc.wantTotal, tc.wantPages, tc.wantPage, tc.wantMore)
			}
			if tc.wantMore {
				if got, _ := p.NextArgs["offset"].(float64); int(got) != tc.wantNext {
					t.Fatalf("next_args.offset = %#v, want %d", p.NextArgs, tc.wantNext)
				}
			} else if len(p.NextArgs) != 0 {
				t.Fatalf("expected omitted next_args when has_more=false, got %#v", p.NextArgs)
			}
			hasNotObserved := false
			if env.Truth != nil {
				for _, om := range env.Truth.Omissions {
					if strings.Contains(om.Detail, "NOT_OBSERVED") {
						hasNotObserved = true
					}
				}
			}
			if hasNotObserved != tc.wantNotObservedOm {
				t.Fatalf("NOT_OBSERVED omission = %v, want %v (omissions=%+v)", hasNotObserved, tc.wantNotObservedOm, env.Truth.Omissions)
			}
		})
	}
}

func TestFitFindingsResponseBudgetRecomputesTotalPagesAndOmitsNonAdvancingNextArgs(t *testing.T) {
	t.Parallel()

	t.Run("lower_bound budget trim recomputes total_pages for preserved knownTotal", func(t *testing.T) {
		t.Parallel()
		bigTitle := strings.Repeat("x", 30*1024)
		findings := make([]CloudSecurityFindingItem, 10)
		for i := range findings {
			findings[i] = CloudSecurityFindingItem{
				UID:           fmt.Sprintf("cloud_security_finding:%d", i),
				Title:         bigTitle,
				RecordState:   "ACTIVE",
				SeverityLabel: "HIGH",
			}
		}
		resp := SecurityFindingsResponse{
			Findings:   findings,
			Count:      len(findings),
			Limit:      10,
			Offset:     0,
			Truncated:  true,
			Pagination: pagination.OffsetLowerBound(10, 10, 0, true, suggestedRollupToolSecurityFindings),
		}
		truth := querycontract.BuildTruthEnvelope(querycontract.ProfileLocalAuthoritative, CapabilitySecurityFindingsList, querycontract.TruthBasisAuthoritativeGraph, "test")
		trimmed, _ := fitFindingsResponseBudgetWithFields(resp, truth, fields.Set{})

		if !trimmed.Truncated || trimmed.Count >= 10 || trimmed.Count == 0 {
			t.Fatalf("expected budget trim to 1..9 rows, got count=%d truncated=%v", trimmed.Count, trimmed.Truncated)
		}
		p := trimmed.Pagination
		if p.TotalCount != 11 || p.TotalCountAccuracy != pagination.AccuracyLowerBound ||
			p.TotalPages != 2 || !p.HasMore || p.NextArgs["offset"] != trimmed.Count {
			t.Fatalf("post-trim lower_bound pagination = %+v, want total=11 acc=lower_bound pages=2 has_more=true next_offset=%d", p, trimmed.Count)
		}
	})

	t.Run("budget trim to zero items omits non-advancing next_args", func(t *testing.T) {
		t.Parallel()
		resp := SecurityFindingsResponse{
			Findings: []CloudSecurityFindingItem{{
				UID:           "cloud_security_finding:huge",
				Title:         strings.Repeat("a", MaxResponseBytes-2048),
				RecordState:   "ACTIVE",
				SeverityLabel: "HIGH",
			}},
			Count:      1,
			Limit:      50,
			Offset:     0,
			Truncated:  true,
			Pagination: pagination.OffsetLowerBound(1, 50, 0, true, suggestedRollupToolSecurityFindings),
		}
		truth := querycontract.BuildTruthEnvelope(querycontract.ProfileLocalAuthoritative, CapabilitySecurityFindingsList, querycontract.TruthBasisAuthoritativeGraph, "test")
		trimmed, _ := fitFindingsResponseBudgetWithFields(resp, truth, fields.Set{})

		if trimmed.Count != 0 || !trimmed.Truncated {
			t.Fatalf("expected trimmed to 0 rows, got count=%d truncated=%v", trimmed.Count, trimmed.Truncated)
		}
		p := trimmed.Pagination
		if p.TotalCount != 2 || p.TotalCountAccuracy != pagination.AccuracyLowerBound ||
			p.TotalPages != 1 || !p.HasMore || len(p.NextArgs) != 0 {
			t.Fatalf("trimmed-to-zero pagination = %+v, want total=2 acc=lower_bound pages=1 has_more=true next_args=nil", p)
		}
	})
}

func TestListCloudSecurityFindingsResourceFilterPagination(t *testing.T) {
	t.Parallel()

	makeResourceRow := func(idx int) map[string]any {
		return map[string]any{
			"uid":                     fmt.Sprintf("cloud_security_finding:res-%02d", idx),
			"provider":                "aws",
			"source_service":          "guardduty",
			"account_id":              "111122223333",
			"region":                  "us-east-1",
			"finding_id":              fmt.Sprintf("gd-%02d", idx),
			"dedup_key":               fmt.Sprintf("dk-%02d", idx),
			"finding_type":            "Recon:EC2/Portscan",
			"severity_label":          "HIGH",
			"severity_rank":           int64(4),
			"record_state":            "ACTIVE",
			"affected_resources_json": `[{"resource_uid":"aws:111122223333:us-east-1:aws_ec2_instance:i-target","resource_id":"i-target"}]`,
		}
	}

	t.Run("not hit fetch cap reports exact total", func(t *testing.T) {
		t.Parallel()
		edgeRows := []map[string]any{makeResourceRow(1), makeResourceRow(2), makeResourceRow(3)}
		graph := &scriptedSecurityGraph{
			run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "UNWIND $finding_uids"):
					return nil, nil
				case strings.Contains(cypher, "[:AFFECTS]->(rf:CloudResource)"):
					return edgeRows, nil
				default:
					return nil, nil
				}
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings?resource=i-target&limit=2&offset=0", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data SecurityFindingsResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		p := env.Data.Pagination
		if p.Returned != 2 || p.TotalCount != 3 || p.TotalCountAccuracy != pagination.AccuracyExact ||
			p.TotalPages != 2 || p.CurrentPage != 1 || !p.HasMore || int(p.NextArgs["offset"].(float64)) != 2 {
			t.Fatalf("unexpected resource exact pagination: %+v", p)
		}
	})

	t.Run("hit fetch cap preserves matchedTotal floor in lower_bound", func(t *testing.T) {
		t.Parallel()
		// For limit=2, offset=0: fetchLimit = (0+2+1)*4 = 12. Return 12 rows so hitFetchCap == true.
		edgeRows := make([]map[string]any, 12)
		for i := range edgeRows {
			edgeRows[i] = makeResourceRow(i)
		}
		graph := &scriptedSecurityGraph{
			run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "UNWIND $finding_uids"):
					return nil, nil
				case strings.Contains(cypher, "[:AFFECTS]->(rf:CloudResource)"):
					return edgeRows, nil
				default:
					return nil, nil
				}
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings?resource=i-target&limit=2&offset=0", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data SecurityFindingsResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		p := env.Data.Pagination
		if p.Returned != 2 || p.TotalCount != 12 || p.TotalCountAccuracy != pagination.AccuracyLowerBound ||
			p.TotalPages != 6 || p.CurrentPage != 1 || !p.HasMore || int(p.NextArgs["offset"].(float64)) != 2 {
			t.Fatalf("unexpected resource hitFetchCap pagination: %+v", p)
		}
	})

	t.Run("hit fetch cap with offset past matched rows omits next_args and preserves matchedTotal floor", func(t *testing.T) {
		t.Parallel()
		// For limit=2, offset=10: fetchLimit = (10+2+1)*4 = 52.
		// jsonRows returns 52 rows (only 3 match structured filter) -> hitFetchCap=true, matchedTotal=3, offset=10 >= 3 -> returned=0, hasMore=true.
		jsonRows := make([]map[string]any, 52)
		for i := range jsonRows {
			if i < 3 {
				jsonRows[i] = makeResourceRow(i)
			} else {
				jsonRows[i] = map[string]any{
					"uid":                     fmt.Sprintf("cloud_security_finding:nonmatch-%02d", i),
					"provider":                "aws",
					"source_service":          "guardduty",
					"account_id":              "111122223333",
					"region":                  "us-east-1",
					"finding_id":              fmt.Sprintf("nm-%02d", i),
					"dedup_key":               fmt.Sprintf("nmdk-%02d", i),
					"finding_type":            "Recon:EC2/Portscan",
					"severity_label":          "LOW",
					"severity_rank":           int64(2),
					"record_state":            "ACTIVE",
					"affected_resources_json": `[{"resource_type":"i-target-type-only","resource_id":"other"}]`,
				}
			}
		}
		graph := &scriptedSecurityGraph{
			run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "UNWIND $finding_uids"):
					return nil, nil
				case strings.Contains(cypher, "[:AFFECTS]->(rf:CloudResource)"):
					return nil, nil
				default:
					return jsonRows, nil
				}
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings?resource=i-target&limit=2&offset=10", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data SecurityFindingsResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		p := env.Data.Pagination
		if p.Returned != 0 || p.TotalCount != 3 || p.TotalCountAccuracy != pagination.AccuracyLowerBound ||
			p.TotalPages != 2 || p.CurrentPage != 6 || !p.HasMore || len(p.NextArgs) != 0 {
			t.Fatalf("unexpected resource hitFetchCap past-end pagination: %+v", p)
		}
	})
}
