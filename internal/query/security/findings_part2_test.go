// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/querycontract/fields"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestListCloudSecurityFindingsGraphErrorAndBudgetCapAndSpan(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	prev := queryHandlerTracer
	queryHandlerTracer = tp.Tracer("test")
	t.Cleanup(func() {
		queryHandlerTracer = prev
		_ = tp.Shutdown(context.Background())
	})

	// Timeout error maps cleanly
	errH := &Handler{
		Neo4j:   &fakeGraphQuery{err: errors.New("neo4j timeout: context deadline exceeded")},
		Profile: querycontract.ProfileLocalAuthoritative,
	}
	errMux := http.NewServeMux()
	errH.Mount(errMux)
	reqErr := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil)
	recErr := httptest.NewRecorder()
	errMux.ServeHTTP(recErr, reqErr)
	if recErr.Code != http.StatusGatewayTimeout && recErr.Code != http.StatusServiceUnavailable && recErr.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected error status = %d; body=%s", recErr.Code, recErr.Body.String())
	}

	// Oversized 200-row response trims safely below 256 KiB and emits SpanQuerySecurityFindings
	longTitle := strings.Repeat("Detailed security finding narrative ", 80)
	longLinked := make([]any, 25)
	for j := range longLinked {
		longLinked[j] = map[string]any{
			"uid":           fmt.Sprintf("aws:111122223333:us-east-1:aws_ec2_instance:i-%02d-%s", j, strings.Repeat("x", 80)),
			"arn":           fmt.Sprintf("arn:aws:ec2:us-east-1:111122223333:instance/i-%02d-%s", j, strings.Repeat("y", 80)),
			"resource_id":   fmt.Sprintf("i-%02d", j),
			"resource_type": "aws_ec2_instance",
		}
	}
	rows := make([]map[string]any, MaxFindingsLimit)
	for i := range rows {
		rows[i] = map[string]any{
			"uid":              fmt.Sprintf("cloud_security_finding:%d", i),
			"provider":         "aws",
			"source_service":   "guardduty",
			"account_id":       "111122223333",
			"region":           "us-east-1",
			"finding_id":       fmt.Sprintf("gd-%d", i),
			"dedup_key":        fmt.Sprintf("dk-%d", i),
			"finding_type":     "Recon:EC2/Portscan",
			"severity_label":   "MEDIUM",
			"severity_rank":    int64(3),
			"record_state":     "ACTIVE",
			"finding_arn":      "arn:aws:guardduty:us-east-1:111122223333:detector/d1/finding/" + strings.Repeat("z", 120),
			"title":            longTitle,
			"linked_resources": longLinked,
		}
	}
	h := &Handler{Neo4j: &fakeGraphQuery{rows: rows}, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings?limit=200", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() >= MaxResponseBytes {
		t.Fatalf("response size = %d bytes, want < %d", rec.Body.Len(), MaxResponseBytes)
	}
	var env struct {
		Data  SecurityFindingsResponse     `json:"data"`
		Truth *querycontract.TruthEnvelope `json:"truth"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal trimmed response: %v", err)
	}
	if !env.Data.Truncated || env.Truth == nil || !env.Truth.Truncated || len(env.Truth.Omissions) == 0 {
		t.Fatalf("expected truncated budget flag + omission, got data.truncated=%v truth=%+v", env.Data.Truncated, env.Truth)
	}

	ended := exp.GetSpans()
	foundSpan := false
	for _, s := range ended {
		if s.Name == telemetry.SpanQuerySecurityFindings {
			foundSpan = true
			break
		}
	}
	if !foundSpan {
		t.Fatalf("ended spans = %v, want %q", ended, telemetry.SpanQuerySecurityFindings)
	}
}

type scriptedSecurityGraph struct {
	calls []recordedGraphCall
	run   func(cypher string, params map[string]any) ([]map[string]any, error)
}

func (g *scriptedSecurityGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	cp := make(map[string]any, len(params))
	for k, v := range params {
		cp[k] = v
	}
	g.calls = append(g.calls, recordedGraphCall{cypher: cypher, params: cp})
	return g.run(cypher, params)
}

func (g *scriptedSecurityGraph) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := g.Run(ctx, cypher, params)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func TestListCloudSecurityFindingsCoalescedVisibilityHydrationAndBudgetMargin(t *testing.T) {
	t.Parallel()

	gdScope := "aws:111122223333:us-east-1:guardduty"
	shScope := "aws:111122223333:us-east-1:securityhub"
	coalescedRow := map[string]any{
		"uid":             "cloud_security_finding:coalesced-1",
		"provider":        "aws",
		"source_service":  "guardduty",
		"source_services": []any{"guardduty", "securityhub"},
		"scope_id":        gdScope,
		"scope_ids":       []any{gdScope, shScope},
		"account_id":      "111122223333",
		"region":          "us-east-1",
		"finding_id":      "gd-1",
		"dedup_key":       "dk-1",
		"finding_type":    "Recon:EC2/Portscan",
		"severity_label":  "CRITICAL",
		"severity_rank":   int64(5),
		"record_state":    "ACTIVE",
	}

	graph := &scriptedSecurityGraph{
		run: func(cypher string, params map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "UNWIND $finding_uids AS target_finding_uid") {
				return []map[string]any{{
					"finding_uid":   "cloud_security_finding:coalesced-1",
					"uid":           "aws:111122223333:us-east-1:aws_ec2_instance:i-hyd",
					"arn":           "arn:aws:ec2:us-east-1:111122223333:instance/i-hyd",
					"resource_id":   "i-hyd",
					"resource_type": "aws_ec2_instance",
				}}, nil
			}
			// Simulate Cypher engine matching coalesced scope_ids + source_services.
			if strings.Contains(cypher, "any(sid IN coalesce(f.scope_ids, []) WHERE sid IN $allowed_scope_ids)") &&
				strings.Contains(cypher, "$source_service IN coalesce(f.source_services, [])") {
				return []map[string]any{coalescedRow}, nil
			}
			return nil, nil
		},
	}

	h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)

	// Scoped caller granted ONLY Security Hub scope still sees GuardDuty+SecurityHub coalesced finding!
	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings?source_service=securityhub", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
		Mode:            auth.AuthModeScoped,
		AllowedScopeIDs: []string{shScope},
	}))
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
	if len(env.Data.Findings) != 1 || env.Data.Findings[0].UID != "cloud_security_finding:coalesced-1" {
		t.Fatalf("coalesced finding not visible to secondary scope grant: %+v", env.Data.Findings)
	}
	if len(env.Data.Findings[0].AffectedResources) != 1 || env.Data.Findings[0].AffectedResources[0].ResourceID != "i-hyd" {
		t.Fatalf("separate UNWIND AFFECTS hydration failed: %+v", env.Data.Findings[0].AffectedResources)
	}

	// Verify budget trimming respects the 2048-byte margin (MaxResponseBytes - 2048).
	resp := SecurityFindingsResponse{
		Findings: []CloudSecurityFindingItem{{
			UID:           "cloud_security_finding:big",
			Title:         strings.Repeat("a", MaxResponseBytes-2048),
			RecordState:   "ACTIVE",
			SeverityLabel: "HIGH",
		}},
		Count: 1,
		Limit: DefaultFindingsLimit,
	}
	truth := querycontract.BuildTruthEnvelope(querycontract.ProfileLocalAuthoritative, CapabilitySecurityFindingsList, querycontract.TruthBasisAuthoritativeGraph, "test")
	trimmed, updatedTruth := fitFindingsResponseBudgetWithFields(resp, truth, fields.Set{})
	if !updatedTruth.Truncated || !trimmed.Truncated || len(trimmed.Findings) != 0 {
		t.Fatalf("expected budget cap to trim item exceeding MaxResponseBytes-2048 margin; trimmed=%+v truth=%+v", trimmed, updatedTruth)
	}
}

func TestListCloudSecurityFindingsTruthOmissionTotalReportsTrueTotal(t *testing.T) {
	t.Parallel()

	pageRows := []map[string]any{
		{
			"uid":            "cloud_security_finding:f1",
			"provider":       "aws",
			"source_service": "guardduty",
			"account_id":     "111122223333",
			"region":         "us-east-1",
			"finding_id":     "gd-1",
			"dedup_key":      "dk-1",
			"finding_type":   "Recon:EC2/Portscan",
			"severity_label": "CRITICAL",
			"severity_rank":  int64(5),
			"record_state":   "ACTIVE",
		},
		{
			"uid":            "cloud_security_finding:f2",
			"provider":       "aws",
			"source_service": "securityhub",
			"account_id":     "111122223333",
			"region":         "us-east-1",
			"finding_id":     "sh-2",
			"dedup_key":      "dk-2",
			"finding_type":   "Software and Configuration Checks",
			"severity_label": "HIGH",
			"severity_rank":  int64(4),
			"record_state":   "ACTIVE",
		},
	}

	graph := &scriptedSecurityGraph{
		run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "UNWIND $finding_uids AS target_finding_uid"):
				return nil, nil
			case strings.Contains(strings.ToLower(cypher), " as total"):
				return []map[string]any{{"total": int64(28047)}}, nil
			default:
				return pageRows, nil
			}
		},
	}

	h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings?limit=1&offset=0", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	var env struct {
		Data  SecurityFindingsResponse     `json:"data"`
		Truth *querycontract.TruthEnvelope `json:"truth"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !env.Data.Truncated || env.Data.Count != 1 {
		t.Fatalf("expected truncated page of 1 finding, got %+v", env.Data)
	}
	if env.Truth == nil || !env.Truth.Truncated {
		t.Fatalf("expected truth.Truncated=true, got %+v", env.Truth)
	}
	var found bool
	for _, om := range env.Truth.Omissions {
		if om.Section == "findings" {
			found = true
			if om.Total != 28047 {
				t.Fatalf("truth.omissions[findings].total = %d, want 28047 (true matching total, never page length %d)", om.Total, env.Data.Count)
			}
		}
	}
	if !found {
		t.Fatalf("expected findings omission in truth.omissions, got %+v", env.Truth.Omissions)
	}
	p := env.Data.Pagination
	if p.Mode != pagination.ModeOffset || p.Returned != 1 || p.Limit != 1 ||
		p.TotalCount != 28047 || p.TotalCountAccuracy != pagination.AccuracyExact ||
		p.TotalPages != 28047 || p.CurrentPage != 1 || !p.HasMore ||
		p.SuggestedRollupTool != "count_security_findings" {
		t.Fatalf("unexpected canonical pagination metadata: %+v", p)
	}
	if gotOffset, _ := p.NextArgs["offset"].(float64); gotOffset != 1 {
		t.Fatalf("pagination.next_args.offset = %#v, want 1", p.NextArgs)
	}
}
