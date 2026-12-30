// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

type pagedReplatformingRollupStore struct {
	rows []ManagementFindingRow
}

func (s pagedReplatformingRollupStore) ListUnmanagedCloudResources(_ context.Context, filter ManagementFilter) ([]ManagementFindingRow, error) {
	if filter.Offset >= len(s.rows) {
		return nil, nil
	}
	end := filter.Offset + filter.Limit
	if filter.Limit <= 0 || end > len(s.rows) {
		end = len(s.rows)
	}
	return append([]ManagementFindingRow(nil), s.rows[filter.Offset:end]...), nil
}

func (s pagedReplatformingRollupStore) CountUnmanagedCloudResources(_ context.Context, _ ManagementFilter) (int, error) {
	return len(s.rows), nil
}

// TestReplatformingRollupsAggregatesAllMatchingFindings proves
// POST /api/v0/replatforming/rollups rolls up all matching findings across
// pages rather than only the requested limit slice (eshu#13597).
func TestReplatformingRollupsAggregatesAllMatchingFindings(t *testing.T) {
	t.Parallel()

	const total = 603
	rows := make([]ManagementFindingRow, total)
	for i := range rows {
		rows[i] = ManagementFindingRow{
			ID:               fmt.Sprintf("finding-%04d", i),
			Provider:         "aws",
			AccountID:        "123456789012",
			Region:           "us-east-1",
			ResourceType:     "aws_s3_bucket",
			ResourceID:       fmt.Sprintf("bucket-%04d", i),
			ARN:              fmt.Sprintf("arn:aws:s3:::bucket-%04d", i),
			FindingKind:      FindingKindUnmanagedCloudResource,
			ManagementStatus: ManagementStatusCloudOnly,
			ScopeID:          "aws:123456789012:us-east-1:s3",
		}
	}

	handler := &Handler{
		Profile:    querycontract.ProfileProduction,
		Management: pagedReplatformingRollupStore{rows: rows},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/replatforming/rollups",
		bytes.NewBufferString(`{"account_id":"123456789012","limit":10}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	var env struct {
		Data struct {
			Dimensions struct {
				Account []struct {
					Key   string `json:"key"`
					Total int    `json:"total"`
				} `json:"account"`
			} `json:"dimensions"`
			RollupFindingsCount int  `json:"rollup_findings_count"`
			TotalFindingsCount  int  `json:"total_findings_count"`
			Limit               int  `json:"limit"`
			Truncated           bool `json:"truncated"`
			Pagination          struct {
				Limit      int  `json:"limit"`
				TotalCount int  `json:"total_count"`
				HasMore    bool `json:"has_more"`
			} `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.Data.TotalFindingsCount != total {
		t.Fatalf("total_findings_count = %d, want %d", env.Data.TotalFindingsCount, total)
	}
	if env.Data.RollupFindingsCount != total {
		t.Fatalf("rollup_findings_count = %d, want %d", env.Data.RollupFindingsCount, total)
	}
	if len(env.Data.Dimensions.Account) != 1 || env.Data.Dimensions.Account[0].Total != total {
		t.Fatalf("dimensions.account = %+v, want single account bucket with total=%d", env.Data.Dimensions.Account, total)
	}
	if env.Data.Pagination.TotalCount != total || env.Data.Pagination.HasMore || env.Data.Truncated {
		t.Fatalf("unexpected pagination/truncated: pagination=%+v truncated=%v", env.Data.Pagination, env.Data.Truncated)
	}
	if env.Data.Limit != env.Data.Pagination.Limit || env.Data.Limit != total {
		t.Fatalf("top-level limit=%d pagination.limit=%d, want both %d", env.Data.Limit, env.Data.Pagination.Limit, total)
	}
}

// TestReplatformingRollupsAboveCeilingWithholdsLoopingNextOffset proves that
// when total findings exceed replatformingRollupsMaxScan, the handler reports
// truncated=true without emitting a looping next_offset/next_args.
func TestReplatformingRollupsAboveCeilingWithholdsLoopingNextOffset(t *testing.T) {
	t.Parallel()

	const total = replatformingRollupsMaxScan + 25
	rows := make([]ManagementFindingRow, total)
	for i := range rows {
		rows[i] = ManagementFindingRow{
			ID:               fmt.Sprintf("finding-%05d", i),
			Provider:         "aws",
			AccountID:        "123456789012",
			Region:           "us-east-1",
			ResourceType:     "aws_s3_bucket",
			ResourceID:       fmt.Sprintf("bucket-%05d", i),
			ARN:              fmt.Sprintf("arn:aws:s3:::bucket-%05d", i),
			FindingKind:      FindingKindUnmanagedCloudResource,
			ManagementStatus: ManagementStatusCloudOnly,
			ScopeID:          "aws:123456789012:us-east-1:s3",
		}
	}
	handler := &Handler{
		Profile:    querycontract.ProfileProduction,
		Management: pagedReplatformingRollupStore{rows: rows},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/replatforming/rollups",
		bytes.NewBufferString(`{"account_id":"123456789012","limit":10,"offset":50}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			Offset              int  `json:"offset"`
			NextOffset          *int `json:"next_offset"`
			Truncated           bool `json:"truncated"`
			RollupFindingsCount int  `json:"rollup_findings_count"`
			TotalFindingsCount  int  `json:"total_findings_count"`
			Pagination          struct {
				NextArgs map[string]any `json:"next_args"`
			} `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !env.Data.Truncated || env.Data.RollupFindingsCount != replatformingRollupsMaxScan || env.Data.TotalFindingsCount != total {
		t.Fatalf("unexpected ceiling response: %+v", env.Data)
	}
	if env.Data.Offset != 0 || env.Data.NextOffset != nil || env.Data.Pagination.NextArgs != nil {
		t.Fatalf("expected offset=0 and nil next_offset/next_args above ceiling, got %+v", env.Data)
	}
}

type staleZeroCountRollupStore struct {
	pagedReplatformingRollupStore
}

func (staleZeroCountRollupStore) CountUnmanagedCloudResources(context.Context, ManagementFilter) (int, error) {
	return 0, nil
}

// TestReplatformingRollupsZeroCountConcurrentRowsRespectsScanCeiling proves
// that even if CountUnmanagedCloudResources returns 0 and rows appear
// concurrently before ListUnmanagedCloudResources runs, the scan loop remains
// bounded by replatformingRollupsMaxScan rather than running unbounded.
func TestReplatformingRollupsZeroCountConcurrentRowsRespectsScanCeiling(t *testing.T) {
	t.Parallel()

	const total = replatformingRollupsMaxScan + 25
	rows := make([]ManagementFindingRow, total)
	for i := range rows {
		rows[i] = ManagementFindingRow{
			ID:               fmt.Sprintf("finding-%05d", i),
			Provider:         "aws",
			AccountID:        "123456789012",
			Region:           "us-east-1",
			ResourceType:     "aws_s3_bucket",
			ResourceID:       fmt.Sprintf("bucket-%05d", i),
			ARN:              fmt.Sprintf("arn:aws:s3:::bucket-%05d", i),
			FindingKind:      FindingKindUnmanagedCloudResource,
			ManagementStatus: ManagementStatusCloudOnly,
			ScopeID:          "aws:123456789012:us-east-1:s3",
		}
	}
	handler := &Handler{
		Profile:    querycontract.ProfileProduction,
		Management: staleZeroCountRollupStore{pagedReplatformingRollupStore: pagedReplatformingRollupStore{rows: rows}},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/replatforming/rollups",
		bytes.NewBufferString(`{"account_id":"123456789012","limit":10}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			Limit               int  `json:"limit"`
			Offset              int  `json:"offset"`
			NextOffset          *int `json:"next_offset"`
			Truncated           bool `json:"truncated"`
			RollupFindingsCount int  `json:"rollup_findings_count"`
			TotalFindingsCount  int  `json:"total_findings_count"`
			Pagination          struct {
				Limit              int            `json:"limit"`
				TotalCountAccuracy string         `json:"total_count_accuracy"`
				NextArgs           map[string]any `json:"next_args"`
			} `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.Data.RollupFindingsCount != replatformingRollupsMaxScan {
		t.Fatalf("rollup_findings_count = %d, want ceiling %d", env.Data.RollupFindingsCount, replatformingRollupsMaxScan)
	}
	if env.Data.TotalFindingsCount != replatformingRollupsMaxScan+1 {
		t.Fatalf("total_findings_count = %d, want %d", env.Data.TotalFindingsCount, replatformingRollupsMaxScan+1)
	}
	if !env.Data.Truncated {
		t.Fatal("expected truncated=true when concurrent rows hit scan ceiling")
	}
	if env.Data.Limit != env.Data.Pagination.Limit || env.Data.Limit != replatformingRollupsMaxScan {
		t.Fatalf("limit=%d pagination.limit=%d, want both %d", env.Data.Limit, env.Data.Pagination.Limit, replatformingRollupsMaxScan)
	}
	if env.Data.Offset != 0 || env.Data.NextOffset != nil || env.Data.Pagination.NextArgs != nil {
		t.Fatalf("expected offset=0 and nil next_offset/next_args, got %+v", env.Data)
	}
	if env.Data.Pagination.TotalCountAccuracy != "lower_bound" {
		t.Fatalf("pagination.total_count_accuracy = %q, want lower_bound", env.Data.Pagination.TotalCountAccuracy)
	}
}
