// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestListToxicCombinationsPayloadUnder256KiBAndEmitsSpan(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	prev := queryHandlerTracer
	queryHandlerTracer = tp.Tracer("test")
	t.Cleanup(func() {
		queryHandlerTracer = prev
		_ = tp.Shutdown(context.Background())
	})

	longText := strings.Repeat("detailed summary text ", 100)
	bigFactors, _ := json.Marshal([]map[string]any{
		{"id": "f1", "label": "cat", "weight": 20, "summary": longText, "evidence_ids": make([]string, 50), "provenance": "p"},
	})
	rows := make([]map[string]any, 100)
	ev := make([]any, 50)
	for i := range ev {
		ev[i] = fmt.Sprintf("ev-%d", i)
	}
	for i := range rows {
		rows[i] = map[string]any{
			"uid":                fmt.Sprintf("tcf:%d", i),
			"rule_id":            "rule-1",
			"title":              "Finding " + fmt.Sprint(i),
			"severity":           "high",
			"risk_score":         int64(80),
			"factor_count":       int64(3),
			"factors_json":       string(bigFactors),
			"evidence_ids":       ev,
			"omitted_collectors": []any{"ssm"},
			"host_uid":           fmt.Sprintf("host:%d", i),
			"host_resource_id":   fmt.Sprintf("i-%d", i),
			"account_id":         "111122223333",
		}
	}

	h := &Handler{Neo4j: &fakeGraphQuery{rows: rows}, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/toxic-combinations?limit=100", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() >= MaxResponseBytes {
		t.Fatalf("response size = %d bytes, want < %d", rec.Body.Len(), MaxResponseBytes)
	}
	ended := exp.GetSpans()
	if len(ended) == 0 || ended[0].Name != telemetry.SpanQueryToxicCombinations {
		t.Fatalf("ended spans = %v, want %q", ended, telemetry.SpanQueryToxicCombinations)
	}
}

func TestListToxicCombinationsCanonicalPagination(t *testing.T) {
	t.Parallel()

	row := func(uid string) map[string]any {
		return map[string]any{
			"uid":                uid,
			"rule_id":            "rule-1",
			"title":              "Finding " + uid,
			"severity":           "high",
			"risk_score":         int64(80),
			"factor_count":       int64(2),
			"factors_json":       `[]`,
			"evidence_ids":       []any{"ev-1"},
			"omitted_collectors": []any{},
			"host_uid":           "host:" + uid,
			"account_id":         "111122223333",
		}
	}

	cases := []struct {
		name           string
		query          string
		rows           []map[string]any
		total          int64
		wantCountCalls int
		wantRet        int
		wantTotal      int
		wantPages      int
		wantPage       int
		wantMore       bool
		wantNext       int
	}{
		{name: "empty", query: "?limit=2&offset=0", rows: nil, total: 0, wantCountCalls: 0, wantRet: 0, wantTotal: 0, wantPages: 0, wantPage: 1, wantMore: false},
		{name: "exact multiple", query: "?limit=2&offset=0", rows: []map[string]any{row("1"), row("2")}, total: 2, wantCountCalls: 0, wantRet: 2, wantTotal: 2, wantPages: 1, wantPage: 1, wantMore: false},
		{name: "truncated first page", query: "?limit=2&offset=0", rows: []map[string]any{row("1"), row("2"), row("3")}, total: 5, wantCountCalls: 1, wantRet: 2, wantTotal: 5, wantPages: 3, wantPage: 1, wantMore: true, wantNext: 2},
		{name: "last page", query: "?limit=2&offset=4", rows: []map[string]any{row("5")}, total: 5, wantCountCalls: 0, wantRet: 1, wantTotal: 5, wantPages: 3, wantPage: 3, wantMore: false},
		{name: "past-end offset", query: "?limit=2&offset=50", rows: nil, total: 5, wantCountCalls: 1, wantRet: 0, wantTotal: 5, wantPages: 3, wantPage: 26, wantMore: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			countCalls := 0
			graph := &scriptedSecurityGraph{
				run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
					if strings.Contains(strings.ToLower(cypher), "count(f)") {
						countCalls++
						return []map[string]any{{"total": tc.total}}, nil
					}
					return tc.rows, nil
				},
			}
			h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
			mux := http.NewServeMux()
			h.Mount(mux)

			req := httptest.NewRequest(http.MethodGet, "/api/v0/security/toxic-combinations"+tc.query, nil)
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
				Data ListResponse `json:"data"`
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
				t.Fatalf("expected omitted next_args, got %#v", p.NextArgs)
			}
		})
	}
}

func TestFitResponseBudgetRecomputesTotalPagesOnLowerBoundTrim(t *testing.T) {
	t.Parallel()

	bigTitle := strings.Repeat("y", 30*1024)
	findings := make([]Finding, 10)
	for i := range findings {
		findings[i] = Finding{
			UID:      fmt.Sprintf("tcf:%d", i),
			RuleID:   "rule-1",
			Title:    bigTitle,
			Severity: "high",
		}
	}
	resp := ListResponse{
		Findings:   findings,
		Count:      len(findings),
		Limit:      10,
		Offset:     0,
		Truncated:  true,
		Pagination: pagination.OffsetLowerBound(10, 10, 0, true, ""),
	}
	truth := querycontract.BuildTruthEnvelope(querycontract.ProfileLocalAuthoritative, CapabilityToxicCombinationsList, querycontract.TruthBasisAuthoritativeGraph, "test")
	trimmed, _ := fitResponseBudget(resp, truth)

	if !trimmed.Truncated || trimmed.Count >= 10 || trimmed.Count == 0 {
		t.Fatalf("expected budget trim to 1..9 rows, got count=%d truncated=%v", trimmed.Count, trimmed.Truncated)
	}
	p := trimmed.Pagination
	if p.TotalCount != 11 || p.TotalCountAccuracy != pagination.AccuracyLowerBound ||
		p.TotalPages != 2 || !p.HasMore || p.NextArgs["offset"] != trimmed.Count {
		t.Fatalf("post-trim lower_bound pagination = %+v, want total=11 acc=lower_bound pages=2 has_more=true next_offset=%d", p, trimmed.Count)
	}
}

func TestListToxicCombinationsCountQueryErrorDegradesToLowerBound(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prev := queryHandlerTracer
	queryHandlerTracer = tp.Tracer("toxic-combinations-count-error-test")
	t.Cleanup(func() {
		queryHandlerTracer = prev
		_ = tp.Shutdown(context.Background())
	})

	row := func(uid string) map[string]any {
		return map[string]any{
			"uid":                uid,
			"rule_id":            "rule-1",
			"title":              "Finding " + uid,
			"severity":           "high",
			"risk_score":         int64(80),
			"factor_count":       int64(2),
			"factors_json":       `[]`,
			"evidence_ids":       []any{"ev-1"},
			"omitted_collectors": []any{},
			"host_uid":           "host:" + uid,
			"account_id":         "111122223333",
		}
	}

	t.Run("truncated page degrades to lower_bound with warn log and span error", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		graph := &scriptedSecurityGraph{
			run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				if strings.Contains(strings.ToLower(cypher), "count(f)") {
					return nil, errors.New("neo4j count query timed out")
				}
				return []map[string]any{row("1"), row("2"), row("3")}, nil
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative, Logger: logger}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/toxic-combinations?limit=2&offset=0", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data ListResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		p := env.Data.Pagination
		if p.Mode != pagination.ModeOffset || p.Returned != 2 || p.Limit != 2 ||
			p.TotalCount != 3 || p.TotalCountAccuracy != pagination.AccuracyLowerBound ||
			p.TotalPages != 2 || p.CurrentPage != 1 || !p.HasMore {
			t.Fatalf("unexpected degraded pagination: %+v", p)
		}
		if gotNext, _ := p.NextArgs["offset"].(float64); int(gotNext) != 2 {
			t.Fatalf("next_args = %#v, want offset=2", p.NextArgs)
		}
		if !strings.Contains(logBuf.String(), `"level":"WARN"`) || !strings.Contains(logBuf.String(), `"stage":"toxic_combinations_count"`) {
			t.Fatalf("expected WARN log for toxic_combinations_count, got:\n%s", logBuf.String())
		}
		foundSpanErr := false
		for _, sp := range recorder.Ended() {
			if sp.Name() != telemetry.SpanQueryToxicCombinations {
				continue
			}
			for _, ev := range sp.Events() {
				if ev.Name == "exception" {
					foundSpanErr = true
				}
			}
		}
		if !foundSpanErr {
			t.Fatalf("expected span RecordError exception event on toxic combinations count failure")
		}
	})

	t.Run("past-end offset degrades to zero lower_bound", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		graph := &scriptedSecurityGraph{
			run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				if strings.Contains(strings.ToLower(cypher), "count(f)") {
					return nil, errors.New("neo4j count unavailable")
				}
				return nil, nil
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative, Logger: logger}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/toxic-combinations?limit=2&offset=50", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data ListResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		p := env.Data.Pagination
		if p.Mode != pagination.ModeOffset || p.Returned != 0 || p.Limit != 2 ||
			p.TotalCount != 0 || p.TotalCountAccuracy != pagination.AccuracyLowerBound ||
			p.TotalPages != 0 || p.CurrentPage != 26 || p.HasMore || len(p.NextArgs) != 0 {
			t.Fatalf("unexpected degraded past-end pagination: %+v", p)
		}
		if !strings.Contains(logBuf.String(), `"level":"WARN"`) || !strings.Contains(logBuf.String(), `"stage":"toxic_combinations_count"`) {
			t.Fatalf("expected WARN log for toxic_combinations_count, got:\n%s", logBuf.String())
		}
	})
}

func TestHandlerMountsCloudTrailActivityRoute(t *testing.T) {
	t.Parallel()

	h := &Handler{Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cloudtrail/activity?anchor_kind=invalid", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for invalid anchor_kind (body=%s)", rec.Code, rec.Body.String())
	}
}
