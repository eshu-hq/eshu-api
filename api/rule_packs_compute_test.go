// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/rulepack"
)

func TestRulePacksWaveLanesWiringAndFailClosed(t *testing.T) {
	t.Parallel()

	stub := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
	})

	cases := []struct {
		name        string
		method      string
		v0Path      string
		v1Path      string
		body        string
		withHandler func(*Server, http.Handler) *Server
		withReady   func(*Server, bool) *Server
	}{
		{
			name:        "list",
			method:      http.MethodGet,
			v0Path:      "/api/v0/rule-packs",
			v1Path:      "/api/v1/rule-packs",
			withHandler: (*Server).WithRulePacksListHandler,
			withReady:   (*Server).WithRulePacksListReady,
		},
		{
			name:        "detail",
			method:      http.MethodGet,
			v0Path:      "/api/v0/rule-packs/ec2_uses_profile",
			v1Path:      "/api/v1/rule-packs/ec2_uses_profile",
			withHandler: (*Server).WithRulePacksDetailHandler,
			withReady:   (*Server).WithRulePacksDetailReady,
		},
		{
			name:        "diff",
			method:      http.MethodPost,
			v0Path:      "/api/v0/rule-packs/diff",
			v1Path:      "/api/v1/rule-packs/diff",
			body:        `{"pack_yaml":"api_version: correlation-pack/v1"}`,
			withHandler: (*Server).WithRulePacksDiffHandler,
			withReady:   (*Server).WithRulePacksDiffReady,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Unwired fails closed 401 without key and 503 with key.
			unwired := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)
			rec401 := httptest.NewRecorder()
			unwired.ServeHTTP(rec401, waveReq(tc.method, tc.v0Path, tc.body, "", ""))
			if rec401.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated status = %d, want 401", rec401.Code)
			}
			rec503 := httptest.NewRecorder()
			unwired.ServeHTTP(rec503, waveReq(tc.method, tc.v0Path, tc.body, "Bearer "+skeletonTestKey, ""))
			if rec503.Code != http.StatusServiceUnavailable {
				t.Fatalf("unwired status = %d, want 503", rec503.Code)
			}

			// Wired + ready=false stays 503.
			srv := NewServer(skeletonTestKey)
			tc.withHandler(srv, stub)
			tc.withReady(srv, false)
			recUnready := httptest.NewRecorder()
			srv.Handler(DefaultV0Sunset).ServeHTTP(recUnready, waveReq(tc.method, tc.v0Path, tc.body, "Bearer "+skeletonTestKey, ""))
			if recUnready.Code != http.StatusServiceUnavailable {
				t.Fatalf("unready status = %d, want 503", recUnready.Code)
			}

			// Wired + ready=true answers 200 on v0 and v1.
			tc.withReady(srv, true)
			h := srv.Handler(DefaultV0Sunset)
			for _, p := range []string{tc.v0Path, tc.v1Path} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(tc.method, p, tc.body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"path"`) {
					t.Fatalf("%s %s status=%d body=%q, want 200", tc.method, p, rec.Code, rec.Body.String())
				}
			}

			// Production rulepack.Handler mux leaves trailing-slash paths as 404.
			prodMux := http.NewServeMux()
			(&rulepack.Handler{}).Mount(prodMux)
			prodSrv := NewServer(skeletonTestKey)
			tc.withHandler(prodSrv, prodMux)
			tc.withReady(prodSrv, true)
			recTrail := httptest.NewRecorder()
			prodSrv.Handler(DefaultV0Sunset).ServeHTTP(recTrail, waveReq(tc.method, tc.v0Path+"/", tc.body, "Bearer "+skeletonTestKey, ""))
			if recTrail.Code != http.StatusNotFound {
				t.Fatalf("trailing slash %s %s/ status=%d, want 404", tc.method, tc.v0Path, recTrail.Code)
			}
		})
	}
}
