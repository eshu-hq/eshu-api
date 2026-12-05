// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestZeroCore_ServiceCatalogCorrelationsClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: serviceCatalogCorrelationsRoute, Handler: "Server.serveServiceCatalogCorrelationsLocal", Credential: "shared-key"},
	})
}

func TestServiceCatalogComputeEnabled_Parsing(t *testing.T) {
	t.Parallel()
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == ServiceCatalogComputeEnvVar {
				return v
			}
			return ""
		}
	}
	for _, truthy := range []string{"1", "true", "TRUE", " True "} {
		if !ServiceCatalogComputeEnabled(env(truthy)) {
			t.Fatalf("ServiceCatalogComputeEnabled(%q) = false, want true", truthy)
		}
	}
	for _, falsy := range []string{"", "0", "false", "FALSE", "yes", "on"} {
		if ServiceCatalogComputeEnabled(env(falsy)) {
			t.Fatalf("ServiceCatalogComputeEnabled(%q) = true, want false", falsy)
		}
	}
}

func TestServiceCatalogCompute_RoutingAndGates(t *testing.T) {
	t.Parallel()

	const apiKey = "sc-test-shared-key"

	t.Run("flag OFF forwards to core even if local handler wired", func(t *testing.T) {
		t.Parallel()
		var coreHits, libHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"source":"core"}`))
		}))
		defer core.Close()

		srv := NewServer(core.URL, apiKey).
			WithServiceCatalogCompute(false).
			WithServiceCatalogDBReady(true).
			WithServiceCatalogHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				libHits.Add(1)
				w.WriteHeader(http.StatusOK)
			}))

		req := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath+"?repository_id=org/repo", nil)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		rec := httptest.NewRecorder()
		srv.Handler("").ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"core"`) {
			t.Fatalf("got %d %q, want core 200", rec.Code, rec.Body.String())
		}
		if coreHits.Load() != 1 || libHits.Load() != 0 {
			t.Fatalf("hits core=%d lib=%d, want 1/0", coreHits.Load(), libHits.Load())
		}
	})

	t.Run("flag ON serves locally with zero core calls", func(t *testing.T) {
		t.Parallel()
		var coreHits, libHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer core.Close()

		srv := NewServer(core.URL, apiKey).
			WithServiceCatalogCompute(true).
			WithServiceCatalogDBReady(true).
			WithServiceCatalogHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				libHits.Add(1)
				if r.URL.Path == serviceCatalogCorrelationsPath+"/" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/eshu.envelope+json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"data":{"local_descriptors":{"state":"ready"}}}`))
			}))
		handler := srv.Handler("")

		req := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath+"?repository_id=repo-1", nil)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Accept", "application/eshu.envelope+json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"ready"`) {
			t.Fatalf("exact path = %d %q", rec.Code, rec.Body.String())
		}
		if coreHits.Load() != 0 || libHits.Load() != 1 {
			t.Fatalf("hits core=%d lib=%d, want 0/1", coreHits.Load(), libHits.Load())
		}

		// Trailing slash reaches library (404).
		slashReq := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath+"/", nil)
		slashReq.Header.Set("Authorization", "Bearer "+apiKey)
		slashRec := httptest.NewRecorder()
		handler.ServeHTTP(slashRec, slashReq)
		if slashRec.Code != http.StatusNotFound || coreHits.Load() != 0 || libHits.Load() != 2 {
			t.Fatalf("trailing slash = %d core=%d lib=%d, want 404/0/2", slashRec.Code, coreHits.Load(), libHits.Load())
		}

		// Subtree /extra confined before library/core.
		extraReq := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath+"/extra", nil)
		extraReq.Header.Set("Authorization", "Bearer "+apiKey)
		extraRec := httptest.NewRecorder()
		handler.ServeHTTP(extraRec, extraReq)
		if extraRec.Code != http.StatusNotFound || coreHits.Load() != 0 || libHits.Load() != 2 {
			t.Fatalf("subtree /extra = %d core=%d lib=%d, want 404/0/2", extraRec.Code, coreHits.Load(), libHits.Load())
		}

		// Wrong method confined.
		postReq := httptest.NewRequest(http.MethodPost, serviceCatalogCorrelationsPath, nil)
		postReq.Header.Set("Authorization", "Bearer "+apiKey)
		postRec := httptest.NewRecorder()
		srv.serveServiceCatalogCorrelationsLocal(postRec, postReq)
		if postRec.Code != http.StatusNotFound || coreHits.Load() != 0 || libHits.Load() != 2 {
			t.Fatalf("POST local = %d core=%d lib=%d, want 404/0/2", postRec.Code, coreHits.Load(), libHits.Load())
		}
	})

	t.Run("foreign creds relay and keyless takes 401", func(t *testing.T) {
		t.Parallel()
		var coreHits, libHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"relayed":true}`))
		}))
		defer core.Close()

		srv := NewServer(core.URL, apiKey).
			WithServiceCatalogCompute(true).
			WithServiceCatalogDBReady(true).
			WithServiceCatalogHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				libHits.Add(1)
			}))
		handler := srv.Handler("")

		for _, tc := range []struct {
			name   string
			header string
			value  string
		}{
			{"foreign bearer", "Authorization", "Bearer eshu_scoped_foreign_tok"},
			{"session cookie", "Cookie", "eshu_session=sess_123"},
		} {
			before := coreHits.Load()
			req := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil)
			req.Header.Set(tc.header, tc.value)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || coreHits.Load() != before+1 {
				t.Fatalf("%s = %d core %d->%d, want relay 200", tc.name, rec.Code, before, coreHits.Load())
			}
		}

		for _, req := range []*http.Request{
			httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil),
			func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil)
				r.Header.Set("Cookie", "tracking=abc")
				return r
			}(),
			func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil)
				r.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
				return r
			}(),
		} {
			before := coreHits.Load()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || coreHits.Load() != before {
				t.Fatalf("keyless = %d core %d->%d, want 401/0", rec.Code, before, coreHits.Load())
			}
		}
		if libHits.Load() != 0 {
			t.Fatalf("libHits = %d, want 0", libHits.Load())
		}
	})

	t.Run("s.core nil returns permanent local 503 without Retry-After", func(t *testing.T) {
		t.Parallel()
		var libHits atomic.Int32
		srv := NewServer("", apiKey).
			WithServiceCatalogCompute(true).
			WithServiceCatalogDBReady(true).
			WithServiceCatalogHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				libHits.Add(1)
			}))

		req := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		rec := httptest.NewRecorder()
		srv.Handler("").ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || libHits.Load() != 0 {
			t.Fatalf("code=%d Retry-After=%q libHits=%d, want 503/empty/0", rec.Code, rec.Header().Get("Retry-After"), libHits.Load())
		}
	})

	t.Run("dbReady false or nil handler returns local 503 without touching library or core", func(t *testing.T) {
		t.Parallel()
		var coreHits, libHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
		}))
		defer core.Close()

		for _, tc := range []struct {
			name    string
			dbReady bool
			handler http.Handler
		}{
			{"db unready even with non-nil handler", false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { libHits.Add(1) })},
			{"nil handler even with dbReady true", true, nil},
		} {
			srv := NewServer(core.URL, apiKey).
				WithServiceCatalogCompute(true).
				WithServiceCatalogDBReady(tc.dbReady).
				WithServiceCatalogHandler(tc.handler)

			req := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil)
			req.Header.Set("Authorization", "Bearer "+apiKey)
			rec := httptest.NewRecorder()
			srv.Handler("").ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Fatalf("%s: code=%d Retry-After=%q, want 503/empty", tc.name, rec.Code, rec.Header().Get("Retry-After"))
			}
		}
		if coreHits.Load() != 0 || libHits.Load() != 0 {
			t.Fatalf("hits core=%d lib=%d, want 0/0", coreHits.Load(), libHits.Load())
		}
	})

	t.Run("authorizer deny returns 403", func(t *testing.T) {
		t.Parallel()
		core := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer core.Close()

		tel := NewTelemetry(nil)
		srv := NewServer(core.URL, apiKey).
			WithTelemetry(tel).
			WithServiceCatalogCompute(true).
			WithServiceCatalogDBReady(true).
			WithServiceCatalogHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

		req := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil)
		rec := httptest.NewRecorder()
		srv.serveServiceCatalogCorrelationsLocalAs(rec, req, false)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("code = %d, want 403", rec.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode 403 body: %v", err)
		}
		if body["error_code"] != http.StatusText(http.StatusForbidden) {
			t.Fatalf("error_code = %v, want %q", body["error_code"], http.StatusText(http.StatusForbidden))
		}
		details, _ := body["details"].(map[string]any)
		if details["reason"] != reasonForbidden {
			t.Fatalf("details.reason = %v, want %q", details["reason"], reasonForbidden)
		}
	})

	t.Run("timeout returns retryable 503 with Retry-After 1 and budget constant is 30s", func(t *testing.T) {
		t.Parallel()
		if ServiceCatalogRequestBudget != 30*time.Second {
			t.Fatalf("ServiceCatalogRequestBudget = %v, want 30s", ServiceCatalogRequestBudget)
		}
		core := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer core.Close()

		srv := NewServer(core.URL, apiKey).
			WithServiceCatalogCompute(true).
			WithServiceCatalogDBReady(true).
			WithServiceCatalogBudget(15 * time.Millisecond).
			WithServiceCatalogHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			}))

		req := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		rec := httptest.NewRecorder()
		srv.Handler("").ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
			t.Fatalf("code=%d Retry-After=%q, want 503/1", rec.Code, rec.Header().Get("Retry-After"))
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode 503 body: %v", err)
		}
		if body["error_code"] != backendUnavailableCode {
			t.Fatalf("error_code = %v, want %q", body["error_code"], backendUnavailableCode)
		}
	})

	t.Run("500 written after DeadlineExceeded converts to 503 Retry-After 1 timeout", func(t *testing.T) {
		t.Parallel()
		core := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer core.Close()

		srv := NewServer(core.URL, apiKey).
			WithServiceCatalogCompute(true).
			WithServiceCatalogDBReady(true).
			WithServiceCatalogBudget(15 * time.Millisecond).
			WithServiceCatalogHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error_code":"internal_error"}`))
			}))

		req := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		rec := httptest.NewRecorder()
		srv.Handler("").ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
			t.Fatalf("code=%d Retry-After=%q, want 503/1", rec.Code, rec.Header().Get("Retry-After"))
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode 503 body: %v", err)
		}
		details, _ := body["details"].(map[string]any)
		if body["error_code"] != backendUnavailableCode || details["reason"] != reasonTimeout {
			t.Fatalf("body = %v, want error_code=%q reason=%q", body, backendUnavailableCode, reasonTimeout)
		}
	})

	t.Run("client context.Canceled returns 503 reason other without Retry-After", func(t *testing.T) {
		t.Parallel()
		core := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer core.Close()

		started := make(chan struct{})
		release := make(chan struct{})
		handlerDone := make(chan struct{})
		srv := NewServer(core.URL, apiKey).
			WithServiceCatalogCompute(true).
			WithServiceCatalogDBReady(true).
			WithServiceCatalogBudget(5 * time.Second).
			WithServiceCatalogHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(handlerDone)
				close(started)
				<-release
			}))

		reqCtx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest(http.MethodGet, serviceCatalogCorrelationsPath, nil).WithContext(reqCtx)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		rec := httptest.NewRecorder()
		serveDone := make(chan struct{})
		go func() {
			defer close(serveDone)
			srv.Handler("").ServeHTTP(rec, req)
		}()
		<-started
		cancel()
		<-serveDone
		close(release)
		<-handlerDone

		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("code=%d Retry-After=%q, want 503/empty", rec.Code, rec.Header().Get("Retry-After"))
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode 503 body: %v", err)
		}
		details, _ := body["details"].(map[string]any)
		if body["error_code"] != backendUnavailableCode || details["reason"] != reasonOther {
			t.Fatalf("body = %v, want error_code=%q reason=%q", body, backendUnavailableCode, reasonOther)
		}
	})
}
