// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func statusResponder(code int, retryAfter string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{}`))
	})
}

func TestLocalDispatchOutcomeVocabulary(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		status         int
		retryAfter     bool
		wantOutcome    string
		wantRetryAfter bool
	}{
		{"implicit 0", 0, false, outcomeLocalOK, false},
		{"200 ok", http.StatusOK, false, outcomeLocalOK, false},
		{"204 no content", http.StatusNoContent, false, outcomeLocalOK, false},
		{"400 bad request", http.StatusBadRequest, false, outcomeLocalOK, false},
		{"404 not found", http.StatusNotFound, false, outcomeLocalOK, false},
		{"500 internal error", http.StatusInternalServerError, false, outcomeLocalError, false},
		{"502 bad gateway", http.StatusBadGateway, false, outcomeLocalError, false},
		{"504 gateway timeout", http.StatusGatewayTimeout, false, outcomeLocalError, false},
		{"503 permanent", http.StatusServiceUnavailable, false, outcomeLocal503, false},
		{"503 retryable", http.StatusServiceUnavailable, true, outcomeLocalRetryable, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotOutcome, gotRetry := localDispatchOutcome(tc.status, tc.retryAfter)
			if gotOutcome != tc.wantOutcome || gotRetry != tc.wantRetryAfter {
				t.Fatalf("localDispatchOutcome(%d, %v) = (%q, %v), want (%q, %v)",
					tc.status, tc.retryAfter, gotOutcome, gotRetry, tc.wantOutcome, tc.wantRetryAfter)
			}
		})
	}
}

// TestLocalComputeDispatchRecordsLocalErrorOn5xx exercises real local
// compute lanes through the instrumented HTTP handler and asserts that
// 500/502/504 record local_error, 503 records local_503/local_retryable_503,
// and 2xx/4xx record local_ok in eshu_api_dispatch_total (eshu-hq/eshu-api#710).
func TestLocalComputeDispatchRecordsLocalErrorOn5xx(t *testing.T) {
	t.Parallel()

	lanes := []struct {
		name   string
		method string
		path   string
		family string
		mount  func(*Server, http.Handler)
	}{
		{
			name:   "code_flow",
			method: http.MethodPost,
			path:   "/api/v0/code/flow/cfg-summary",
			family: "code_flow",
			mount: func(srv *Server, h http.Handler) {
				srv.WithCodeFlowCfgSummaryCompute(true).WithCodeFlowCfgSummaryHandler(h)
			},
		},
		{
			name:   "wave_compute",
			method: http.MethodGet,
			path:   "/api/v0/metrics/timeseries",
			family: "metrics",
			mount: func(srv *Server, h http.Handler) {
				srv.WithWaveCompute(WaveLaneMetrics, true).WithWaveComputeHandler(WaveLaneMetrics, h)
			},
		},
		{
			name:   "status_compute",
			method: http.MethodGet,
			path:   statusIngestersPath,
			family: "status",
			mount: func(srv *Server, h http.Handler) {
				srv.WithStatusCompute(true).WithStatusLibrary(h).WithStatusStoreReady(true)
			},
		},
		{
			name:   "admin_mutation",
			method: http.MethodPost,
			path:   "/api/v0/admin/replay",
			family: "recovery",
			mount: func(srv *Server, h http.Handler) {
				srv.WithAdminMutationAuthContext(func(ctx context.Context) context.Context { return ctx }).
					WithAdminMutationCompute(AdminMutationReplay, true).
					WithAdminMutationHandler(AdminMutationReplay, h)
			},
		},
	}

	statuses := []struct {
		name        string
		code        int
		retryAfter  string
		wantOutcome string
	}{
		{"200", http.StatusOK, "", outcomeLocalOK},
		{"400", http.StatusBadRequest, "", outcomeLocalOK},
		{"404", http.StatusNotFound, "", outcomeLocalOK},
		{"500", http.StatusInternalServerError, "", outcomeLocalError},
		{"502", http.StatusBadGateway, "", outcomeLocalError},
		{"504", http.StatusGatewayTimeout, "", outcomeLocalError},
		{"503", http.StatusServiceUnavailable, "", outcomeLocal503},
		{"503_retry", http.StatusServiceUnavailable, "1", outcomeLocalRetryable},
	}

	for _, lane := range lanes {
		t.Run(lane.name, func(t *testing.T) {
			t.Parallel()
			for _, st := range statuses {
				t.Run(st.name, func(t *testing.T) {
					t.Parallel()
					tel := NewTelemetry(nil)
					srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel)
					lane.mount(srv, statusResponder(st.code, st.retryAfter))

					req := httptest.NewRequest(lane.method, lane.path, strings.NewReader(`{}`))
					req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
					rec := httptest.NewRecorder()
					srv.Handler("").ServeHTTP(rec, req)

					if rec.Code != st.code {
						t.Fatalf("status = %d, want %d", rec.Code, st.code)
					}
					native := tel.snapshot().dispatches[lane.family][viaNative]
					if native[st.wantOutcome] != 1 {
						t.Fatalf("dispatches[%s][native] = %v, want %s=1", lane.family, native, st.wantOutcome)
					}
					if st.wantOutcome != outcomeLocalOK && native[outcomeLocalOK] != 0 {
						t.Fatalf("dispatches[%s][native] unexpectedly recorded local_ok: %v", lane.family, native)
					}
				})
			}
		})
	}
}
