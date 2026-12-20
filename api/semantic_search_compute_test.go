// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSemanticSearchComputeEnabledFlag(t *testing.T) {
	t.Parallel()

	onValues := []string{"1", " 1 ", "true", "TRUE", "True", " true "}
	for _, val := range onValues {
		if !SemanticSearchComputeEnabled(func(k string) string {
			if k == SemanticSearchComputeEnvVar {
				return val
			}
			return ""
		}) {
			t.Fatalf("SemanticSearchComputeEnabled(%q) = false; want true", val)
		}
	}

	offValues := []string{"", "0", "false", "FALSE", "yes", "on", "off"}
	for _, val := range offValues {
		if SemanticSearchComputeEnabled(func(k string) string {
			if k == SemanticSearchComputeEnvVar {
				return val
			}
			return ""
		}) {
			t.Fatalf("SemanticSearchComputeEnabled(%q) = true; want false", val)
		}
	}
	if SemanticSearchComputeEnabled(nil) {
		t.Fatalf("SemanticSearchComputeEnabled(nil) = true; want false")
	}
}

func TestZeroCore_SemanticSearchClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/search/semantic", Handler: "Server.serveSemanticSearchLocal", Credential: "shared-key"},
	})
}

func TestSemanticSearchComputeFlagOFFAnswersLocal503(t *testing.T) {
	t.Parallel()

	var coreHits, libHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		w.Header().Set("Content-Type", EnvelopeMIME)
		_, _ = io.WriteString(w, `{"ok":true,"path":"`+r.URL.Path+`"}`)
	}))
	defer core.Close()

	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libHits.Add(1)
		w.WriteHeader(http.StatusOK)
	})

	srv := NewServer(skeletonTestKey).
		WithSemanticSearchCompute(false).
		WithSemanticSearchDBReady(true).
		WithSemanticSearchLibrary(lib)
	h := srv.Handler(DefaultV0Sunset)

	for _, p := range []string{"/api/v0/search/semantic", "/api/v0/search/semantic/"} {
		req := w8aAuthedPost(p, EnvelopeMIME)
		req.Body = io.NopCloser(strings.NewReader(`{"query":"auth","mode":"keyword"}`))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("OFF %s status = %d; want local 503 unconfigured (%s)", p, rec.Code, rec.Body.String())
		}
	}
	if got := coreHits.Load(); got != 0 {
		t.Fatalf("coreHits = %d; want 0", got)
	}
	if got := libHits.Load(); got != 0 {
		t.Fatalf("libHits = %d; want 0 when OFF", got)
	}
}

func TestSemanticSearchComputeFlagONCredentialMatrix(t *testing.T) {
	t.Parallel()

	var coreHits, libHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"relayed":true}`)
	}))
	defer core.Close()

	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"local":true}`)
	})

	srv := NewServer(skeletonTestKey).
		WithSemanticSearchCompute(true).
		WithSemanticSearchDBReady(true).
		WithSemanticSearchLibrary(lib)
	h := srv.Handler(DefaultV0Sunset)

	t.Run("keyless and junk denied 401 with zero core or library", func(t *testing.T) {
		for _, authHdr := range []string{"", "Bearer ", "Basic abc"} {
			req := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(`{"query":"q"}`))
			if authHdr != "" {
				req.Header.Set("Authorization", authHdr)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("auth=%q status = %d; want 401", authHdr, rec.Code)
			}
		}
		if coreHits.Load() != 0 || libHits.Load() != 0 {
			t.Fatalf("hits = core %d / lib %d; want 0/0", coreHits.Load(), libHits.Load())
		}
	})

	t.Run("foreign token and session cookie fail closed 401 locally", func(t *testing.T) {
		beforeLib := libHits.Load()
		cases := []func(*http.Request){
			func(r *http.Request) { r.Header.Set("Authorization", "Bearer eshu_tok_foreign_scoped_123") },
			func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ1MSJ9.sig")
			},
			func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess_abc"}) },
		}
		for i, setCred := range cases {
			req := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(`{"query":"q"}`))
			setCred(req)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("foreign[%d] status = %d; want 401", i, rec.Code)
			}
		}
		if got := coreHits.Load(); got != 0 {
			t.Fatalf("coreHits = %d; want 0", got)
		}
		if libHits.Load() != beforeLib {
			t.Fatalf("libHits = %d; want %d for foreign credentials", libHits.Load(), beforeLib)
		}
	})

	t.Run("shared key executes locally with zero core calls", func(t *testing.T) {
		beforeCore := coreHits.Load()
		beforeLib := libHits.Load()
		req := w8aAuthedPost("/api/v0/search/semantic", "application/json")
		req.Body = io.NopCloser(strings.NewReader(`{"query":"q","mode":"keyword"}`))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"local":true`) {
			t.Fatalf("shared-key status=%d body=%s", rec.Code, rec.Body.String())
		}
		if coreHits.Load() != beforeCore || libHits.Load() != beforeLib+1 {
			t.Fatalf("hits = core +%d / lib +%d; want +0 / +1", coreHits.Load()-beforeCore, libHits.Load()-beforeLib)
		}
	})

	t.Run("non-shared scope denied 403 before library", func(t *testing.T) {
		before := libHits.Load()
		req := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(`{"query":"q"}`))
		rec := httptest.NewRecorder()
		srv.serveSemanticSearchLocalAs(rec, req, false)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d; want 403", rec.Code)
		}
		if libHits.Load() != before {
			t.Fatalf("library invoked on denied scope: got %d, want %d", libHits.Load(), before)
		}
	})
}

func TestSemanticSearchComputeNonPostUnconfigured503(t *testing.T) {
	t.Parallel()

	var coreHits, libHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"relayed":true,"method":"`+r.Method+`"}`)
	}))
	defer core.Close()

	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		libHits.Add(1)
		w.WriteHeader(http.StatusOK)
	})

	h := NewServer(skeletonTestKey).
		WithSemanticSearchCompute(true).
		WithSemanticSearchDBReady(true).
		WithSemanticSearchLibrary(lib).
		Handler("")

	req := authedRequest(http.MethodGet, "/api/v0/search/semantic")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("GET /api/v0/search/semantic status=%d body=%s, want local 503 unconfigured", rec.Code, rec.Body.String())
	}
	if got := coreHits.Load(); got != 0 {
		t.Fatalf("coreHits = %d; want 0", got)
	}
	if got := libHits.Load(); got != 0 {
		t.Fatalf("libHits = %d; want 0 for non-POST", got)
	}

	// Foreign credentials on a POST subpath fail closed 401 locally without unified auth.
	foreignReq := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic/probe", strings.NewReader(`{}`))
	foreignReq.Header.Set("Authorization", "Bearer foreign-oidc-jwt")
	foreignReq.Header.Set("Content-Type", "application/json")
	foreignRec := httptest.NewRecorder()
	h.ServeHTTP(foreignRec, foreignReq)
	if foreignRec.Code != http.StatusUnauthorized {
		t.Fatalf("foreign POST /api/v0/search/semantic/probe status=%d body=%s, want 401", foreignRec.Code, foreignRec.Body.String())
	}
	if got := coreHits.Load(); got != 0 {
		t.Fatalf("coreHits = %d; want 0", got)
	}
	if got := libHits.Load(); got != 0 {
		t.Fatalf("libHits = %d; want 0 for foreign subpath", got)
	}
}

func TestSemanticSearchComputeFailClosed503Contracts(t *testing.T) {
	t.Parallel()

	t.Run("standalone serves without core origin", func(t *testing.T) {
		var libHits atomic.Int64
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(skeletonTestKey).
			WithTelemetry(tel).
			WithSemanticSearchCompute(true).
			WithSemanticSearchDBReady(true).
			WithSemanticSearchLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				libHits.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
		h := srv.Handler(DefaultV0Sunset)

		for _, p := range []string{"/api/v0/search/semantic", "/api/v0/search/semantic/"} {
			req := w8aAuthedPost(p, "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d; want 200", p, rec.Code)
			}
		}
		if libHits.Load() != 2 {
			t.Fatalf("library invoked %d times, want 2", libHits.Load())
		}
	})

	t.Run("dbReady false or library nil refuses locally before coreserve", func(t *testing.T) {
		var libHits atomic.Int64
		for _, tc := range []struct {
			name    string
			dbReady bool
			withLib bool
		}{
			{name: "dbReady false with non-nil library", dbReady: false, withLib: true},
			{name: "library nil with dbReady true", dbReady: true, withLib: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				srv := NewServer(skeletonTestKey).
					WithSemanticSearchCompute(true).
					WithSemanticSearchDBReady(tc.dbReady)
				if tc.withLib {
					srv.WithSemanticSearchLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						libHits.Add(1)
					}))
				}
				h := srv.Handler(DefaultV0Sunset)
				req := w8aAuthedPost("/api/v0/search/semantic", "application/json")
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("status = %d; want 503", rec.Code)
				}
				if ra := rec.Header().Get("Retry-After"); ra != "" {
					t.Fatalf("Retry-After = %q; want empty", ra)
				}
			})
		}
		if libHits.Load() != 0 {
			t.Fatalf("libHits = %d; want 0", libHits.Load())
		}
	})

	t.Run("providerProfilesBlocked returns uniform 503 across all modes with zero library calls", func(t *testing.T) {
		var libHits atomic.Int64
		srv := NewServer(skeletonTestKey).
			WithSemanticSearchCompute(true).
			WithSemanticSearchDBReady(true).
			WithSemanticSearchProviderProfilesBlocked(true).
			WithSemanticSearchLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				libHits.Add(1)
			}))
		h := srv.Handler(DefaultV0Sunset)

		for _, mode := range []string{"keyword", "hybrid", "semantic"} {
			body, _ := json.Marshal(map[string]any{"query": "auth", "mode": mode})
			req := w8aAuthedPost("/api/v0/search/semantic", EnvelopeMIME)
			req.Body = io.NopCloser(bytes.NewReader(body))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("mode=%s status = %d; want 503", mode, rec.Code)
			}
		}
		if libHits.Load() != 0 {
			t.Fatalf("libHits = %d; want 0", libHits.Load())
		}
	})

	t.Run("subtree path rejected 404 before library and core", func(t *testing.T) {
		var libHits atomic.Int64
		srv := NewServer(skeletonTestKey).
			WithSemanticSearchCompute(true).
			WithSemanticSearchDBReady(true).
			WithSemanticSearchLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				libHits.Add(1)
			}))
		h := srv.Handler(DefaultV0Sunset)
		req := w8aAuthedPost("/api/v0/search/semantic/probe", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d; want 404", rec.Code)
		}
		if libHits.Load() != 0 {
			t.Fatalf("libHits = %d; want 0 on subtree", libHits.Load())
		}
	})

	t.Run("request budget expiry returns retryable 503 with Retry-After 1", func(t *testing.T) {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(skeletonTestKey).
			WithTelemetry(tel).
			WithSemanticSearchCompute(true).
			WithSemanticSearchDBReady(true).
			WithSemanticSearchRequestBudget(15 * time.Millisecond).
			WithSemanticSearchLibrary(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			}))
		h := srv.Handler(DefaultV0Sunset)
		req := w8aAuthedPost("/api/v0/search/semantic", EnvelopeMIME)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d; want 503", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "1" {
			t.Fatalf("Retry-After = %q; want 1", got)
		}
	})

	t.Run("request budget timeout after library writes 500 passes status through without Retry-After", func(t *testing.T) {
		srv := NewServer(skeletonTestKey).
			WithSemanticSearchCompute(true).
			WithSemanticSearchDBReady(true).
			WithSemanticSearchRequestBudget(15 * time.Millisecond).
			WithSemanticSearchLibrary(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"error":"deadline"}`)
			}))
		h := srv.Handler(DefaultV0Sunset)
		req := w8aAuthedPost("/api/v0/search/semantic", EnvelopeMIME)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d; want 500 passthrough", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Fatalf("Retry-After = %q; want empty on library-written 500", got)
		}
	})
}
