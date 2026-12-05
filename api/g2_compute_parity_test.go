// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func g2ParityRefMux(t *testing.T) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func g2ParityEdge(t *testing.T, mux http.Handler, sunset string) (http.Handler, *countingCore) {
	t.Helper()
	core := newCountingCore(t)
	h := NewServer(core.srv.URL, skeletonTestKey).
		WithSurfaceInventoryCompute(true).
		WithSurfaceInventoryLibrary(mux).
		WithVisualizationsCompute(true).
		WithVisualizationsLibrary(mux).
		Handler(sunset)
	return h, core
}

func g2ParityNormalize(t *testing.T, raw []byte) any {
	t.Helper()
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal %q: %v", string(raw), err)
	}
	return g2StripVolatile(doc)
}

func g2StripVolatile(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	delete(m, "request_id")
	delete(m, "generated_at")
	for k, val := range m {
		if arr, ok := val.([]any); ok {
			for i, item := range arr {
				arr[i] = g2StripVolatile(item)
			}
			continue
		}
		m[k] = g2StripVolatile(val)
	}
	return m
}

func assertG2ParityCase(t *testing.T, refMux, edge http.Handler, core *countingCore, method, url, body, accept string, wantStatus int, wantPlainErr bool) []byte {
	t.Helper()
	beforeCore := core.calls.Load()

	doReq := func(h http.Handler) *httptest.ResponseRecorder {
		req := g2AuthedReq(method, url, body)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	got := doReq(edge)
	want := doReq(refMux)

	if core.calls.Load() != beforeCore {
		t.Fatalf("%s %s hit core (%d -> %d)", method, url, beforeCore, core.calls.Load())
	}
	if got.Code != want.Code || got.Code != wantStatus {
		t.Fatalf("%s %s status got=%d want=%d (expected=%d)\ngotBody=%s\nwantBody=%s",
			method, url, got.Code, want.Code, wantStatus, got.Body.String(), want.Body.String())
	}
	gotCT, wantCT := got.Header().Get("Content-Type"), want.Header().Get("Content-Type")
	if gotCT != wantCT {
		t.Fatalf("%s %s Content-Type got=%q want=%q", method, url, gotCT, wantCT)
	}
	if wantPlainErr && strings.Contains(gotCT, EnvelopeMIME) {
		t.Fatalf("%s %s 400 unexpectedly used envelope MIME %q", method, url, gotCT)
	}
	if wantStatus == http.StatusNotFound {
		if got.Body.String() != want.Body.String() {
			t.Fatalf("%s %s 404 body got=%q want=%q", method, url, got.Body.String(), want.Body.String())
		}
		return got.Body.Bytes()
	}

	gotNorm := g2ParityNormalize(t, got.Body.Bytes())
	wantNorm := g2ParityNormalize(t, want.Body.Bytes())
	if !reflect.DeepEqual(gotNorm, wantNorm) {
		t.Fatalf("%s %s body diverged:\ngot:  %s\nwant: %s", method, url, got.Body.String(), want.Body.String())
	}
	return got.Body.Bytes()
}

func TestG2PureSurfaceInventoryParity(t *testing.T) {
	t.Parallel()

	refMux := g2ParityRefMux(t)
	edge, core := g2ParityEdge(t, refMux, "")

	cases := []struct {
		name       string
		url        string
		accept     string
		wantStatus int
		wantPlain  bool
	}{
		{"default json", g2SurfaceInventoryPath, "application/json", http.StatusOK, false},
		{"default envelope", g2SurfaceInventoryPath, EnvelopeMIME, http.StatusOK, false},
		{"limit and offset", g2SurfaceInventoryPath + "?limit=2&offset=1", "application/json", http.StatusOK, false},
		{"category filter", g2SurfaceInventoryPath + "?category=repository", "application/json", http.StatusOK, false},
		{"readiness filter", g2SurfaceInventoryPath + "?readiness=ready", "application/json", http.StatusOK, false},
		{"combined filters", g2SurfaceInventoryPath + "?category=repository&readiness=ready&limit=10", EnvelopeMIME, http.StatusOK, false},
		{"offset past total", g2SurfaceInventoryPath + "?offset=99999", "application/json", http.StatusOK, false},
		{"limit zero 400", g2SurfaceInventoryPath + "?limit=0", EnvelopeMIME, http.StatusBadRequest, true},
		{"limit non-int 400", g2SurfaceInventoryPath + "?limit=abc", EnvelopeMIME, http.StatusBadRequest, true},
		{"limit over max 400", g2SurfaceInventoryPath + "?limit=1001", "application/json", http.StatusBadRequest, true},
		{"offset negative 400", g2SurfaceInventoryPath + "?offset=-1", EnvelopeMIME, http.StatusBadRequest, true},
		{"offset non-int 400", g2SurfaceInventoryPath + "?offset=bad", "application/json", http.StatusBadRequest, true},
		{"trailing slash 404", g2SurfaceInventoryPath + "/", "application/json", http.StatusNotFound, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := assertG2ParityCase(t, refMux, edge, core, http.MethodGet, tc.url, "", tc.accept, tc.wantStatus, tc.wantPlain)
			if tc.name == "default envelope" {
				var env struct {
					Truth struct {
						Profile string `json:"profile"`
					} `json:"truth"`
				}
				if err := json.Unmarshal(raw, &env); err != nil || env.Truth.Profile != "production" {
					t.Fatalf("envelope truth.profile = %q (%v), want production; raw=%s", env.Truth.Profile, err, string(raw))
				}
			}
		})
	}
}

func TestG2PureVisualizationsDeriveParity(t *testing.T) {
	t.Parallel()

	refMux := g2ParityRefMux(t)
	edge, core := g2ParityEdge(t, refMux, "")

	cases := []struct {
		name       string
		url        string
		body       string
		accept     string
		wantStatus int
		wantPlain  bool
	}{
		{"service_story json", g2VisualizationsDerivePath, `{"view":"service_story","source_response":{"service":"payments"}}`, "application/json", http.StatusOK, false},
		{"service_story envelope", g2VisualizationsDerivePath, `{"view":"service_story","source_response":{"service":"payments"}}`, EnvelopeMIME, http.StatusOK, false},
		{"evidence_citation", g2VisualizationsDerivePath, `{"view":"evidence_citation","source_response":{"claim":"c1"}}`, "application/json", http.StatusOK, false},
		{"incident_context", g2VisualizationsDerivePath, `{"view":"incident_context","source_response":{"incident_id":"inc-1"}}`, "application/json", http.StatusOK, false},
		{"empty source_response omitted", g2VisualizationsDerivePath, `{"view":"service_story"}`, "application/json", http.StatusOK, false},
		{"empty source_response null", g2VisualizationsDerivePath, `{"view":"service_story","source_response":null}`, EnvelopeMIME, http.StatusOK, false},
		{"source_truth fallback", g2VisualizationsDerivePath, `{"view":"service_story","source_response":{}}`, EnvelopeMIME, http.StatusOK, false},
		{"source_truth custom profile", g2VisualizationsDerivePath, `{"view":"service_story","source_response":{},"source_truth":{"profile":"custom_profile"}}`, EnvelopeMIME, http.StatusOK, false},
		{"missing view 400", g2VisualizationsDerivePath, `{}`, EnvelopeMIME, http.StatusBadRequest, true},
		{"blank view 400", g2VisualizationsDerivePath, `{"view":"   "}`, EnvelopeMIME, http.StatusBadRequest, true},
		{"unknown view 400", g2VisualizationsDerivePath, `{"view":"unknown"}`, EnvelopeMIME, http.StatusBadRequest, true},
		{"malformed json 400", g2VisualizationsDerivePath, `{bad`, EnvelopeMIME, http.StatusBadRequest, true},
		{"empty body 400", g2VisualizationsDerivePath, "", EnvelopeMIME, http.StatusBadRequest, true},
		{"invalid source_response 400", g2VisualizationsDerivePath, `{"view":"service_story","source_response":"not-an-object"}`, EnvelopeMIME, http.StatusBadRequest, true},
		{"trailing slash 404", g2VisualizationsDerivePath + "/", `{"view":"service_story"}`, "application/json", http.StatusNotFound, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := assertG2ParityCase(t, refMux, edge, core, http.MethodPost, tc.url, tc.body, tc.accept, tc.wantStatus, tc.wantPlain)
			if tc.name == "source_truth fallback" {
				var env struct {
					Truth struct {
						Profile string `json:"profile"`
					} `json:"truth"`
				}
				if err := json.Unmarshal(raw, &env); err != nil || env.Truth.Profile != "local_lightweight" {
					t.Fatalf("fallback truth.profile = %q (%v), want local_lightweight; raw=%s", env.Truth.Profile, err, string(raw))
				}
			}
			if tc.name == "source_truth custom profile" {
				var env struct {
					Truth struct {
						Profile string `json:"profile"`
					} `json:"truth"`
				}
				if err := json.Unmarshal(raw, &env); err != nil || env.Truth.Profile != "custom_profile" {
					t.Fatalf("preserved truth.profile = %q (%v), want custom_profile; raw=%s", env.Truth.Profile, err, string(raw))
				}
			}
		})
	}
}

func TestG2PureSunsetAndV1AliasParity(t *testing.T) {
	t.Parallel()

	refMux := g2ParityRefMux(t)
	edge, core := g2ParityEdge(t, refMux, "2027-06-30")

	for _, tc := range []struct {
		method string
		v0     string
		v1     string
		body   string
	}{
		{http.MethodGet, g2SurfaceInventoryPath, "/api/v1/surface-inventory", ""},
		{http.MethodPost, g2VisualizationsDerivePath, "/api/v1/visualizations/derive", `{"view":"service_story"}`},
	} {
		recV0 := httptest.NewRecorder()
		edge.ServeHTTP(recV0, g2AuthedReq(tc.method, tc.v0, tc.body))
		if recV0.Code != http.StatusOK {
			t.Fatalf("%s v0 status = %d", tc.v0, recV0.Code)
		}
		if recV0.Header().Get("Sunset") == "" || recV0.Header().Get("Deprecation") != "true" {
			t.Fatalf("%s v0 missing Sunset/Deprecation headers: %v", tc.v0, recV0.Header())
		}

		recV1 := httptest.NewRecorder()
		edge.ServeHTTP(recV1, g2AuthedReq(tc.method, tc.v1, tc.body))
		if recV1.Code != http.StatusOK {
			t.Fatalf("%s v1 status = %d", tc.v1, recV1.Code)
		}
		if recV1.Header().Get("Sunset") != "" || recV1.Header().Get("Deprecation") != "" {
			t.Fatalf("%s v1 should omit Sunset/Deprecation headers: %v", tc.v1, recV1.Header())
		}
		normV0 := g2ParityNormalize(t, recV0.Body.Bytes())
		normV1 := g2ParityNormalize(t, recV1.Body.Bytes())
		if !reflect.DeepEqual(normV0, normV1) {
			t.Fatalf("%s v0 vs v1 body diverged:\nv0=%s\nv1=%s", tc.v0, recV0.Body.String(), recV1.Body.String())
		}
	}
	if core.calls.Load() != 0 {
		t.Fatalf("core calls = %d, want 0", core.calls.Load())
	}
}
