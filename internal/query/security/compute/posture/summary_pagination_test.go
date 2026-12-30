// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package posture

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/cloudposture"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

type pagedRollupPostureStore struct {
	stubPostureStore
	allGroups []cloudposture.PostureRollupGroup
}

func (s *pagedRollupPostureStore) Rollup(_ context.Context, filter cloudposture.PostureFilter, groupBy string, limit int) ([]cloudposture.PostureRollupGroup, error) {
	s.calls++
	s.lastFilter = filter
	s.lastGroup = groupBy
	if filter.Offset >= len(s.allGroups) {
		return nil, nil
	}
	end := filter.Offset + limit
	if end > len(s.allGroups) {
		end = len(s.allGroups)
	}
	return append([]cloudposture.PostureRollupGroup(nil), s.allGroups[filter.Offset:end]...), nil
}

func (s *pagedRollupPostureStore) CountRollupGroups(_ context.Context, _ cloudposture.PostureFilter, _ string) (int, error) {
	return len(s.allGroups), nil
}

// TestSummarizeComputePostureHonorsLimit20AndPaginationInvariants proves
// GET /api/v0/security/compute-posture/summary?group_by=platform&limit=20
// returns all 20 groups (not sliced to 9), keeps total_count consistent
// across pages, and preserves total_pages > current_page whenever has_more
// is true (eshu#13597).
func TestSummarizeComputePostureHonorsLimit20AndPaginationInvariants(t *testing.T) {
	t.Parallel()

	all := make([]cloudposture.PostureRollupGroup, 25)
	for i := range all {
		all[i] = cloudposture.PostureRollupGroup{
			Key:                    fmt.Sprintf("AMAZON_LINUX_2023_PLATFORM_%02d", i),
			ResourceCount:          int64(500 - i*10),
			EOLResourceCount:       int64(i),
			WithPublicExploitCount: int64(i % 4),
			WithFixAvailableCount:  int64(100 - i),
			CriticalCount:          int64(50 - i),
			HighCount:              int64(80 - i),
			MediumCount:            int64(120 - i),
			LowCount:               int64(30),
			TotalFindingsCount:     int64(280 - 3*i),
		}
	}
	store := &pagedRollupPostureStore{
		stubPostureStore: stubPostureStore{totals: cloudposture.PostureTotals{TotalResources: 5000}},
		allGroups:        all,
	}
	h := &Handler{Posture: store, Profile: querycontract.ProfileProduction}
	mux := http.NewServeMux()
	h.Mount(mux)

	// Page 1: limit=20, offset=0 -> must return 20 groups, total_count=25 exact, total_pages=2, has_more=true, next_offset=20.
	req1 := httptest.NewRequest(http.MethodGet, "/api/v0/security/compute-posture/summary?group_by=platform&limit=20", nil)
	req1.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("page1 status = %d, body = %s", rec1.Code, rec1.Body.String())
	}
	var env1 struct {
		Data SummaryResponse `json:"data"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &env1); err != nil {
		t.Fatalf("unmarshal page1: %v", err)
	}
	if got := len(env1.Data.Groups); got != 20 {
		t.Fatalf("page1 groups = %d, want 20", got)
	}
	if env1.Data.Pagination.TotalCount != 25 || env1.Data.Pagination.TotalCountAccuracy != pagination.AccuracyExact {
		t.Fatalf("page1 total_count = %d (%s), want 25 exact", env1.Data.Pagination.TotalCount, env1.Data.Pagination.TotalCountAccuracy)
	}
	if env1.Data.Pagination.TotalPages != 2 || !env1.Data.Pagination.HasMore {
		t.Fatalf("page1 pagination = %+v, want total_pages=2 has_more=true", env1.Data.Pagination)
	}
	if env1.Data.NextOffset == nil || *env1.Data.NextOffset != 20 {
		t.Fatalf("page1 next_offset = %v, want 20", env1.Data.NextOffset)
	}

	// Page 2: limit=20, offset=20 -> must return remaining 5 groups, total_count=25 exact (not jumped), has_more=false.
	req2 := httptest.NewRequest(http.MethodGet, "/api/v0/security/compute-posture/summary?group_by=platform&limit=20&offset=20", nil)
	req2.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("page2 status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	var env2 struct {
		Data SummaryResponse `json:"data"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &env2); err != nil {
		t.Fatalf("unmarshal page2: %v", err)
	}
	if got := len(env2.Data.Groups); got != 5 {
		t.Fatalf("page2 groups = %d, want 5", got)
	}
	if env2.Data.Pagination.TotalCount != 25 || env2.Data.Pagination.HasMore || env2.Data.NextOffset != nil {
		t.Fatalf("page2 pagination = %+v next_offset=%v, want total=25 has_more=false next_offset=nil", env2.Data.Pagination, env2.Data.NextOffset)
	}

	// Even when byte-budget trimming shrinks a page, has_more=true must imply total_pages > current_page.
	huge := make([]cloudposture.PostureRollupGroup, 200)
	for i := range huge {
		huge[i] = cloudposture.PostureRollupGroup{
			Key:           fmt.Sprintf("platform-%03d-%s", i, strings.Repeat("x", 300)),
			ResourceCount: int64(200 - i),
		}
	}
	resp := SummaryResponse{
		GroupBy:    "platform",
		Groups:     huge[:20],
		Limit:      20,
		Offset:     0,
		Truncated:  false,
		Pagination: pagination.OffsetLowerBound(20, 20, 0, false, ""),
	}
	// Make it exceed MaxSummaryResponseBytes so fitSummaryBudget trims it.
	resp.Groups = huge
	resp.Limit = 200
	resp.Pagination = pagination.OffsetLowerBound(200, 200, 0, false, "")
	truth := querycontract.BuildTruthEnvelope(querycontract.ProfileProduction, CapabilityComputePostureSummary, querycontract.TruthBasisSemanticFacts, "test")
	trimmed, _ := fitSummaryBudget(resp, truth)
	if !trimmed.Pagination.HasMore {
		t.Fatalf("expected trimmed response has_more=true, got %+v", trimmed.Pagination)
	}
	if trimmed.Pagination.TotalPages <= trimmed.Pagination.CurrentPage {
		t.Fatalf("has_more=true but total_pages=%d <= current_page=%d (%+v)", trimmed.Pagination.TotalPages, trimmed.Pagination.CurrentPage, trimmed.Pagination)
	}
}
