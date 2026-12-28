// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

type stubTraceSelectorContext struct {
	seenSelector string
	workloadCtx  map[string]any
}

func (s *stubTraceSelectorContext) FetchServiceTraceContext(
	_ context.Context,
	_ querycontract.GraphQuery,
	_ querycontract.ContentStore,
	_ *slog.Logger,
	_ *telemetry.Instruments,
	selector string,
	_ TraceEnrichmentConfig,
) (map[string]any, error) {
	s.seenSelector = selector
	if s.workloadCtx == nil {
		return nil, nil
	}
	copyMap := make(map[string]any, len(s.workloadCtx))
	for k, v := range s.workloadCtx {
		copyMap[k] = v
	}
	return copyMap, nil
}

func (s *stubTraceSelectorContext) BuildServiceDeploymentOverview(ctx map[string]any) map[string]any {
	return map[string]any{
		"service_name": querycontract.SafeStr(ctx, "name"),
	}
}

func TestTraceDeploymentChainAcceptsWorkloadIDAndServiceID(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name             string
		body             string
		wantStatus       int
		wantSelector     string
		wantServiceName  string
		wantDrilldownKey string
		wantDrilldownVal string
	}{
		{
			name:       "rejects_when_all_selectors_empty",
			body:       `{"direct_only":true}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:             "explicit_workload_id_resolves_and_carries_into_drilldown",
			body:             `{"workload_id":"workload:repo:a:payments","evidence_detail":"handles"}`,
			wantStatus:       http.StatusOK,
			wantSelector:     "workload:repo:a:payments",
			wantServiceName:  "payments",
			wantDrilldownKey: "workload_id",
			wantDrilldownVal: "workload:repo:a:payments",
		},
		{
			name:             "explicit_service_id_resolves_and_carries_into_drilldown",
			body:             `{"service_id":"workload:repo:b:payments","evidence_detail":"handles"}`,
			wantStatus:       http.StatusOK,
			wantSelector:     "workload:repo:b:payments",
			wantServiceName:  "payments",
			wantDrilldownKey: "service_id",
			wantDrilldownVal: "workload:repo:b:payments",
		},
		{
			name:             "workload_id_precedes_service_id_and_service_name",
			body:             `{"workload_id":"workload:repo:a:payments","service_id":"workload:repo:b:payments","service_name":"payments","evidence_detail":"handles"}`,
			wantStatus:       http.StatusOK,
			wantSelector:     "workload:repo:a:payments",
			wantServiceName:  "payments",
			wantDrilldownKey: "workload_id",
			wantDrilldownVal: "workload:repo:a:payments",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			traceStub := &stubTraceSelectorContext{
				workloadCtx: map[string]any{
					"id":      tc.wantSelector,
					"name":    "payments",
					"kind":    "service",
					"repo_id": "repo:a",
				},
			}
			handler := &Handler{
				Profile:      querycontract.ProfileLocalAuthoritative,
				Neo4j:        graph.FakeGraphReaderWithSingle{},
				TraceContext: traceStub,
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v0/impact/trace-deployment-chain", bytes.NewBufferString(tc.body))
			rec := httptest.NewRecorder()
			handler.TraceDeploymentChain(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus != http.StatusOK {
				return
			}
			if traceStub.seenSelector != tc.wantSelector {
				t.Fatalf("FetchServiceTraceContext selector = %q, want %q", traceStub.seenSelector, tc.wantSelector)
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got := querycontract.StringVal(body, "service_name"); got != tc.wantServiceName {
				t.Fatalf("response service_name = %q, want %q", got, tc.wantServiceName)
			}
			sectionDetail := querycontract.MapValue(body, "section_detail")
			delivery := querycontract.MapValue(sectionDetail, "delivery_paths")
			args := querycontract.MapValue(delivery, "drilldown_arguments")
			if got := querycontract.StringVal(args, tc.wantDrilldownKey); got != tc.wantDrilldownVal {
				t.Fatalf("drilldown_arguments[%q] = %q, want %q (all=%v)", tc.wantDrilldownKey, got, tc.wantDrilldownVal, args)
			}
		})
	}
}
