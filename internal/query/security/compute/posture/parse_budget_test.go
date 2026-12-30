// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package posture

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/cloudposture"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func testEscapedPostureEnvelopeBytes(t *testing.T, data any, truth *querycontract.TruthEnvelope) int {
	t.Helper()
	compact, err := json.Marshal(querycontract.ResponseEnvelope{Data: data, Truth: truth})
	if err != nil {
		t.Fatalf("marshal compact envelope: %v", err)
	}
	escaped, err := json.Marshal(string(compact))
	if err != nil {
		t.Fatalf("marshal escaped envelope string: %v", err)
	}
	return len(escaped)
}

func TestFitListBudgetAccountsForMCPEscapedWireBytes(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	items := make([]ResourceItem, 255)
	for i := range items {
		items[i] = ResourceItem{
			Provider: "aws", SourceService: "inspector2", AccountID: "123456789012",
			AccountAlias: "demo-prod", Environment: "PROD", Region: "us-east-1",
			ResourceType: "AWS_ECR_CONTAINER_IMAGE", ResourceID: fmt.Sprintf("img-%05d", i),
			ResourceARN:    fmt.Sprintf("arn:aws:ecr:us-east-1:123456789012:repository/svc-%03d", i),
			ImageDigest:    fmt.Sprintf("sha256:%064x", i),
			ImageTags:      []string{"v1.0.0", "latest", "release-2026-12"},
			RepositoryName: fmt.Sprintf("svc-%03d", i),
			Platform:       "UBUNTU_22_04", EOLStatus: "SUPPORTED",
			ExposureTier: "public_via_lb", ExposureSource: "ecs_task",
			OpenInternetPorts: []int32{443, 8443},
			ScanStatus:        "ACTIVE", ScanStatusReason: "active_monitoring",
			CriticalCount: 2, HighCount: 5, MediumCount: 8, LowCount: 3, TotalFindingsCount: 18,
			LastScannedAt: &now, ObservedAt: now,
		}
	}
	resp := ListResponse{
		Items:      items,
		Count:      len(items),
		Limit:      len(items),
		Offset:     0,
		Pagination: pagination.OffsetExact(len(items), len(items), 0, len(items), false, SuggestedRollupTool),
	}
	truth := querycontract.BuildTruthEnvelope(querycontract.ProfileProduction, CapabilityComputePostureList, querycontract.TruthBasisSemanticFacts, "test")

	compact, err := json.Marshal(querycontract.ResponseEnvelope{Data: resp, Truth: truth})
	if err != nil {
		t.Fatalf("marshal compact: %v", err)
	}
	rawEscaped := testEscapedPostureEnvelopeBytes(t, resp, truth)
	if len(compact) >= MaxResponseBytes-2048 || rawEscaped <= MaxResponseBytes {
		t.Fatalf("fixture must sit in raw-vs-escaped cliff: compact=%d escaped=%d", len(compact), rawEscaped)
	}

	got, gotTruth := fitListBudget(resp, truth)
	if escaped := testEscapedPostureEnvelopeBytes(t, got, gotTruth); escaped >= MaxResponseBytes-2048 {
		t.Fatalf("fitted escaped bytes = %d, want < %d", escaped, MaxResponseBytes-2048)
	}
	if !got.Truncated || gotTruth == nil || !gotTruth.Truncated || len(got.Items) >= len(items) {
		t.Fatalf("expected trimmed response: truncated=%v truth=%+v count=%d", got.Truncated, gotTruth, len(got.Items))
	}
}

func TestFitSummaryBudgetAccountsForMCPEscapedWireBytes(t *testing.T) {
	t.Parallel()

	// Populate group keys with quotes and backslashes so JSON string escaping
	// pushes the MCP-embedded payload past MaxSummaryResponseBytes while the
	// unescaped compact JSON stays below MaxSummaryResponseBytes - reserve.
	escapedPart := strings.Repeat(`\"`, 110)
	groups := make([]cloudposture.PostureRollupGroup, 70)
	for i := range groups {
		groups[i] = cloudposture.PostureRollupGroup{
			Key:                    fmt.Sprintf("plat-%03d-%s", i, escapedPart),
			ResourceCount:          int64(200 - i),
			EOLResourceCount:       int64(i % 5),
			WithPublicExploitCount: int64(i % 3),
			WithFixAvailableCount:  int64(50),
			CriticalCount:          int64(10),
			HighCount:              int64(20),
			MediumCount:            int64(30),
			LowCount:               int64(15),
			TotalFindingsCount:     int64(75),
		}
	}
	resp := SummaryResponse{
		GroupBy:    "platform",
		Groups:     groups,
		Limit:      len(groups),
		Offset:     0,
		Pagination: pagination.OffsetExact(len(groups), len(groups), 0, len(groups), false, ""),
	}
	truth := querycontract.BuildTruthEnvelope(querycontract.ProfileProduction, CapabilityComputePostureSummary, querycontract.TruthBasisSemanticFacts, "test")

	compact, err := json.Marshal(querycontract.ResponseEnvelope{Data: resp, Truth: truth})
	if err != nil {
		t.Fatalf("marshal compact: %v", err)
	}
	rawEscaped := testEscapedPostureEnvelopeBytes(t, resp, truth)
	budget := MaxSummaryResponseBytes - mcpResourceFramingReserve
	if len(compact) >= budget || rawEscaped <= MaxSummaryResponseBytes {
		t.Fatalf("fixture must sit in raw-vs-escaped cliff: compact=%d escaped=%d budget=%d max=%d",
			len(compact), rawEscaped, budget, MaxSummaryResponseBytes)
	}

	got, gotTruth := fitSummaryBudget(resp, truth)
	if escaped := testEscapedPostureEnvelopeBytes(t, got, gotTruth); escaped >= budget {
		t.Fatalf("fitted escaped bytes = %d, want < %d", escaped, budget)
	}
	if !got.Truncated || gotTruth == nil || !gotTruth.Truncated || len(got.Groups) >= len(groups) {
		t.Fatalf("expected trimmed summary response: truncated=%v truth=%+v count=%d", got.Truncated, gotTruth, len(got.Groups))
	}
}
