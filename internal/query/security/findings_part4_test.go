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

func TestListCloudSecurityFindingsCountQueryErrorDegradesToLowerBound(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prev := queryHandlerTracer
	queryHandlerTracer = tp.Tracer("security-findings-count-error-test")
	t.Cleanup(func() {
		queryHandlerTracer = prev
		_ = tp.Shutdown(context.Background())
	})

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

	t.Run("truncated page degrades to lower_bound with warn log and span error", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		graph := &scriptedSecurityGraph{
			run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "UNWIND $finding_uids"):
					return nil, nil
				case strings.Contains(strings.ToLower(cypher), " as total"):
					return nil, errors.New("neo4j count query timed out")
				default:
					return []map[string]any{makeRow("f1"), makeRow("f2"), makeRow("f3")}, nil
				}
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative, Logger: logger}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings?limit=2&offset=0", nil)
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
			t.Fatalf("unmarshal: %v", err)
		}
		p := env.Data.Pagination
		if p.Mode != pagination.ModeOffset || p.Returned != 2 || p.Limit != 2 ||
			p.TotalCount != 3 || p.TotalCountAccuracy != pagination.AccuracyLowerBound ||
			p.TotalPages != 2 || p.CurrentPage != 1 || !p.HasMore ||
			p.SuggestedRollupTool != suggestedRollupToolSecurityFindings {
			t.Fatalf("unexpected degraded pagination: %+v", p)
		}
		if gotNext, _ := p.NextArgs["offset"].(float64); int(gotNext) != 2 {
			t.Fatalf("next_args = %#v, want offset=2", p.NextArgs)
		}
		if !strings.Contains(logBuf.String(), `"level":"WARN"`) || !strings.Contains(logBuf.String(), `"stage":"cloud_security_findings_count"`) {
			t.Fatalf("expected WARN log for cloud_security_findings_count, got:\n%s", logBuf.String())
		}
		foundSpanErr := false
		for _, sp := range recorder.Ended() {
			if sp.Name() != telemetry.SpanQuerySecurityFindings {
				continue
			}
			for _, ev := range sp.Events() {
				if ev.Name == "exception" {
					foundSpanErr = true
				}
			}
		}
		if !foundSpanErr {
			t.Fatalf("expected span RecordError exception event on findings count failure")
		}
	})

	t.Run("past-end offset degrades to zero lower_bound without false NOT_OBSERVED omission", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		graph := &scriptedSecurityGraph{
			run: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				if strings.Contains(strings.ToLower(cypher), " as total") {
					return nil, errors.New("neo4j count unavailable")
				}
				return nil, nil
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative, Logger: logger}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings?limit=2&offset=50", nil)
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
			t.Fatalf("unmarshal: %v", err)
		}
		p := env.Data.Pagination
		if p.Mode != pagination.ModeOffset || p.Returned != 0 || p.Limit != 2 ||
			p.TotalCount != 0 || p.TotalCountAccuracy != pagination.AccuracyLowerBound ||
			p.TotalPages != 0 || p.CurrentPage != 26 || p.HasMore || len(p.NextArgs) != 0 {
			t.Fatalf("unexpected degraded past-end pagination: %+v", p)
		}
		if env.Truth != nil {
			for _, om := range env.Truth.Omissions {
				if strings.Contains(om.Detail, "NOT_OBSERVED") {
					t.Fatalf("unexpected false NOT_OBSERVED omission when past-end count failed: %+v", env.Truth.Omissions)
				}
			}
		}
		if !strings.Contains(logBuf.String(), `"level":"WARN"`) || !strings.Contains(logBuf.String(), `"stage":"cloud_security_findings_count"`) {
			t.Fatalf("expected WARN log for cloud_security_findings_count, got:\n%s", logBuf.String())
		}
	})
}

// TestFindingsFieldsBeforeBudgetAndCompactView12853 covers #12853 C2:
// ?fields= is projected before the 256 KiB trim and view=compact drops
// bulky fields while invalid view values are rejected.
func TestFindingsFieldsBeforeBudgetAndCompactView12853(t *testing.T) {
	t.Parallel()
	refs := "["
	for i := 0; i < 25; i++ {
		if i > 0 {
			refs += ","
		}
		refs += fmt.Sprintf(`{"resource_uid":"r-%d","resource_arn":"arn:aws:ec2:us-east-1:111122223333:instance/i-%s","resource_id":"i-%d"}`, i, strings.Repeat("a", 120), i)
	}
	refs += "]"
	rows := make([]map[string]any, 0, 200)
	for i := 0; i < 200; i++ {
		rows = append(rows, map[string]any{
			"uid": fmt.Sprintf("uid-%03d", i), "finding_id": fmt.Sprintf("f-%03d", i),
			"severity_label": "HIGH", "severity_rank": int64(4), "category": "threat",
			"source_service": "guardduty", "source_services": []any{"guardduty"},
			"account_id": "111122223333", "region": "us-east-1", "finding_type": "T",
			"title": "t", "dedup_key": fmt.Sprintf("dk-%03d", i), "record_state": "ACTIVE",
			"finding_arn": "arn:finding", "console_url": "https://console.example/x",
			"affected_resources_json": refs,
		})
	}
	newMux := func() *http.ServeMux {
		fg := &fakeCVEGraph{handler: func(cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "AFFECTS") {
				return nil, nil
			}
			return rows, nil
		}}
		h := &Handler{Neo4j: fg, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)
		return mux
	}
	get := func(url string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		newMux().ServeHTTP(rec, req)
		return rec
	}
	full := get("/api/v0/security/findings?limit=200")
	narrow := get("/api/v0/security/findings?limit=200&fields=finding_id,severity_label")
	if full.Code != 200 || narrow.Code != 200 {
		t.Fatalf("status full=%d narrow=%d bodies %s / %s", full.Code, narrow.Code, full.Body.String()[:200], narrow.Body.String()[:200])
	}
	fullCount := strings.Count(full.Body.String(), `"finding_id"`)
	narrowCount := strings.Count(narrow.Body.String(), `"finding_id"`)
	if narrowCount <= fullCount || narrowCount != 200 {
		t.Fatalf("fields projection fit narrow=%d full=%d, want narrow=200 > full", narrowCount, fullCount)
	}
	compact := get("/api/v0/security/findings?limit=1&view=compact")
	if compact.Code != 200 {
		t.Fatalf("compact status=%d body=%s", compact.Code, compact.Body.String())
	}
	for _, bulky := range []string{"https://console.example/x", "arn:finding", `"dedup_key":"dk-`, "arn:aws:ec2:us-east-1:111122223333:instance/i-aaa"} {
		if strings.Contains(compact.Body.String(), bulky) {
			t.Fatalf("compact response still carries bulky %q: %s", bulky, compact.Body.String())
		}
	}
	for _, keep := range []string{`"finding_id":"f-000"`, `"severity_label":"HIGH"`, `"source_service":"guardduty"`, `"category":"threat"`} {
		if !strings.Contains(compact.Body.String(), keep) {
			t.Fatalf("compact response missing %q: %s", keep, compact.Body.String())
		}
	}
	if rec := get("/api/v0/security/findings?view=wide"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid view status=%d want 400 body=%s", rec.Code, rec.Body.String())
	}
}
