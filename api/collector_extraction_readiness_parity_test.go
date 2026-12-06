// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func readinessParityEdge(t *testing.T, mux http.Handler, sunset string) (http.Handler, *countingCore) {
	t.Helper()
	core := newCountingCore(t)
	h := NewServer(core.srv.URL, skeletonTestKey).
		WithCollectorExtractionReadinessCompute(true).
		WithCollectorExtractionReadinessLibrary(mux).
		Handler(sunset)
	return h, core
}

func assertReadinessParityCase(t *testing.T, refMux, edge http.Handler, core *countingCore, method, url, accept string, wantStatus int, wantPlainText bool) []byte {
	t.Helper()
	beforeCore := core.calls.Load()

	doReq := func(h http.Handler) *httptest.ResponseRecorder {
		req := g2AuthedReq(method, url, "")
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
	if wantPlainText {
		if got.Body.String() != want.Body.String() {
			t.Fatalf("%s %s body got=%q want=%q", method, url, got.Body.String(), want.Body.String())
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

func assertReadinessEnvelopeProfile(t *testing.T, raw []byte, status int) {
	t.Helper()
	var env struct {
		Truth *struct {
			Profile string `json:"profile"`
		} `json:"truth"`
		Error *struct {
			Code       string `json:"code"`
			Capability string `json:"capability"`
			Profiles   struct {
				Current  string `json:"current"`
				Required string `json:"required"`
			} `json:"profiles"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v; raw=%s", err, string(raw))
	}
	if status == http.StatusOK {
		if env.Truth == nil || env.Truth.Profile != "production" {
			t.Fatalf("200 envelope truth = %+v, want profile=production; raw=%s", env.Truth, string(raw))
		}
		return
	}
	if env.Error == nil || env.Error.Code == "" || env.Error.Capability == "" || env.Error.Profiles.Current != "production" {
		t.Fatalf("%d envelope error = %+v, want contract error with profile=production; raw=%s", status, env.Error, string(raw))
	}
}

func TestCollectorExtractionReadinessListParity(t *testing.T) {
	t.Parallel()

	refMux := readinessRefMux(t)
	edge, core := readinessParityEdge(t, refMux, "")

	cases := []struct {
		name          string
		url           string
		accept        string
		wantStatus    int
		wantPlainText bool
		wantEnvelope  bool
	}{
		{"default json", g2CollectorExtractionReadinessPath, "application/json", http.StatusOK, false, false},
		{"default envelope", g2CollectorExtractionReadinessPath, EnvelopeMIME, http.StatusOK, false, true},
		{"limit 3 json", g2CollectorExtractionReadinessPath + "?limit=3", "application/json", http.StatusOK, false, false},
		{"limit 3 envelope", g2CollectorExtractionReadinessPath + "?limit=3", EnvelopeMIME, http.StatusOK, false, true},
		{"limit 0 json 400", g2CollectorExtractionReadinessPath + "?limit=0", "application/json", http.StatusBadRequest, false, false},
		{"limit 0 envelope 400", g2CollectorExtractionReadinessPath + "?limit=0", EnvelopeMIME, http.StatusBadRequest, false, true},
		{"limit 501 json 400", g2CollectorExtractionReadinessPath + "?limit=501", "application/json", http.StatusBadRequest, false, false},
		{"limit 501 envelope 400", g2CollectorExtractionReadinessPath + "?limit=501", EnvelopeMIME, http.StatusBadRequest, false, true},
		{"limit abc json 400", g2CollectorExtractionReadinessPath + "?limit=abc", "application/json", http.StatusBadRequest, false, false},
		{"limit abc envelope 400", g2CollectorExtractionReadinessPath + "?limit=abc", EnvelopeMIME, http.StatusBadRequest, false, true},
		{"trailing slash 404", g2CollectorExtractionReadinessPath + "/", "application/json", http.StatusNotFound, true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := assertReadinessParityCase(t, refMux, edge, core, http.MethodGet, tc.url, tc.accept, tc.wantStatus, tc.wantPlainText)
			if tc.wantEnvelope {
				assertReadinessEnvelopeProfile(t, raw, tc.wantStatus)
			}
		})
	}
}

func TestCollectorExtractionReadinessFamilyParity(t *testing.T) {
	t.Parallel()

	refMux := readinessRefMux(t)
	edge, core := readinessParityEdge(t, refMux, "")

	cases := []struct {
		name          string
		url           string
		accept        string
		wantStatus    int
		wantPlainText bool
		wantEnvelope  bool
	}{
		{"git json 200", g2CollectorExtractionReadinessPath + "/git", "application/json", http.StatusOK, false, false},
		{"git envelope 200", g2CollectorExtractionReadinessPath + "/git", EnvelopeMIME, http.StatusOK, false, true},
		{"unknown json 404", g2CollectorExtractionReadinessPath + "/unknown", "application/json", http.StatusNotFound, false, false},
		{"unknown envelope 404", g2CollectorExtractionReadinessPath + "/unknown", EnvelopeMIME, http.StatusNotFound, false, true},
		{"uppercase GIT 404", g2CollectorExtractionReadinessPath + "/GIT", "application/json", http.StatusNotFound, false, false},
		{"webhook untracked 404", g2CollectorExtractionReadinessPath + "/webhook", EnvelopeMIME, http.StatusNotFound, false, true},
		{"blank %20 json 400", g2CollectorExtractionReadinessPath + "/%20", "application/json", http.StatusBadRequest, false, false},
		{"blank %20 envelope 400", g2CollectorExtractionReadinessPath + "/%20", EnvelopeMIME, http.StatusBadRequest, false, true},
		{"encoded slash %2F 404", g2CollectorExtractionReadinessPath + "/git%2Fextra", "application/json", http.StatusNotFound, false, false},
		{"encoded slash %2F envelope 404", g2CollectorExtractionReadinessPath + "/git%2Fextra", EnvelopeMIME, http.StatusNotFound, false, true},
		{"multi-segment /git/extra 404", g2CollectorExtractionReadinessPath + "/git/extra", "application/json", http.StatusNotFound, true, false},
		{"trailing slash /git/ 404", g2CollectorExtractionReadinessPath + "/git/", "application/json", http.StatusNotFound, true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := assertReadinessParityCase(t, refMux, edge, core, http.MethodGet, tc.url, tc.accept, tc.wantStatus, tc.wantPlainText)
			if tc.wantEnvelope {
				assertReadinessEnvelopeProfile(t, raw, tc.wantStatus)
			}
		})
	}
}

func TestCollectorExtractionReadinessHeadParityOverHTTP(t *testing.T) {
	t.Parallel()

	refMux := readinessRefMux(t)
	edge, core := readinessParityEdge(t, refMux, "")

	refSrv := httptest.NewServer(refMux)
	t.Cleanup(refSrv.Close)
	edgeSrv := httptest.NewServer(edge)
	t.Cleanup(edgeSrv.Close)

	cases := []struct {
		name       string
		path       string
		accept     string
		wantStatus int
	}{
		{"list 200", g2CollectorExtractionReadinessPath, "application/json", http.StatusOK},
		{"list envelope 200", g2CollectorExtractionReadinessPath + "?limit=3", EnvelopeMIME, http.StatusOK},
		{"list invalid limit 400", g2CollectorExtractionReadinessPath + "?limit=0", EnvelopeMIME, http.StatusBadRequest},
		{"list trailing slash 404", g2CollectorExtractionReadinessPath + "/", "application/json", http.StatusNotFound},
		{"family git 200", g2CollectorExtractionReadinessPath + "/git", "application/json", http.StatusOK},
		{"family git envelope 200", g2CollectorExtractionReadinessPath + "/git", EnvelopeMIME, http.StatusOK},
		{"family unknown 404", g2CollectorExtractionReadinessPath + "/unknown", EnvelopeMIME, http.StatusNotFound},
		{"family blank %20 400", g2CollectorExtractionReadinessPath + "/%20", EnvelopeMIME, http.StatusBadRequest},
		{"family multi-segment 404", g2CollectorExtractionReadinessPath + "/git/extra", "application/json", http.StatusNotFound},
		{"family trailing slash 404", g2CollectorExtractionReadinessPath + "/git/", "application/json", http.StatusNotFound},
	}

	client := edgeSrv.Client()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doHead := func(baseURL string) (int, http.Header, []byte) {
				req, err := http.NewRequest(http.MethodHead, baseURL+tc.path, nil)
				if err != nil {
					t.Fatalf("NewRequest: %v", err)
				}
				req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
				if tc.accept != "" {
					req.Header.Set("Accept", tc.accept)
				}
				resp, err := client.Do(req)
				if err != nil {
					t.Fatalf("HEAD %s: %v", baseURL+tc.path, err)
				}
				defer func() { _ = resp.Body.Close() }()
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatalf("read body: %v", err)
				}
				return resp.StatusCode, resp.Header, body
			}

			gotStatus, gotHdr, gotBody := doHead(edgeSrv.URL)
			wantStatus, wantHdr, wantBody := doHead(refSrv.URL)

			if gotStatus != wantStatus || gotStatus != tc.wantStatus {
				t.Fatalf("HEAD %s status got=%d want=%d (expected=%d)", tc.path, gotStatus, wantStatus, tc.wantStatus)
			}
			if len(gotBody) != 0 || len(wantBody) != 0 {
				t.Fatalf("HEAD %s non-empty body got=%q want=%q", tc.path, string(gotBody), string(wantBody))
			}
			if gotHdr.Get("Content-Type") != wantHdr.Get("Content-Type") {
				t.Fatalf("HEAD %s Content-Type got=%q want=%q", tc.path, gotHdr.Get("Content-Type"), wantHdr.Get("Content-Type"))
			}
			if gotHdr.Get("X-Content-Type-Options") != wantHdr.Get("X-Content-Type-Options") {
				t.Fatalf("HEAD %s X-Content-Type-Options got=%q want=%q",
					tc.path, gotHdr.Get("X-Content-Type-Options"), wantHdr.Get("X-Content-Type-Options"))
			}
		})
	}
	if core.calls.Load() != 0 {
		t.Fatalf("HEAD parity hit core %d times, want 0", core.calls.Load())
	}
}

func TestCollectorExtractionReadinessV1AliasAndSunsetParity(t *testing.T) {
	t.Parallel()

	refMux := readinessRefMux(t)
	edge, core := readinessParityEdge(t, refMux, DefaultV0Sunset)

	for _, tc := range []struct {
		v0, v1     string
		wantStatus int
	}{
		{g2CollectorExtractionReadinessPath + "?limit=3", "/api/v1/collector-extraction-readiness?limit=3", http.StatusOK},
		{g2CollectorExtractionReadinessPath + "/git", "/api/v1/collector-extraction-readiness/git", http.StatusOK},
		{g2CollectorExtractionReadinessPath + "/%20", "/api/v1/collector-extraction-readiness/%20", http.StatusBadRequest},
		{g2CollectorExtractionReadinessPath + "/unknown", "/api/v1/collector-extraction-readiness/unknown", http.StatusNotFound},
		{g2CollectorExtractionReadinessPath + "/", "/api/v1/collector-extraction-readiness/", http.StatusNotFound},
		{g2CollectorExtractionReadinessPath + "/git/", "/api/v1/collector-extraction-readiness/git/", http.StatusNotFound},
		{g2CollectorExtractionReadinessPath + "/git/extra", "/api/v1/collector-extraction-readiness/git/extra", http.StatusNotFound},
	} {
		recV0 := httptest.NewRecorder()
		edge.ServeHTTP(recV0, g2AuthedReq(http.MethodGet, tc.v0, ""))
		if recV0.Code != tc.wantStatus {
			t.Fatalf("v0 %s status = %d, want %d", tc.v0, recV0.Code, tc.wantStatus)
		}
		if recV0.Header().Get("Sunset") != DefaultV0Sunset || recV0.Header().Get("Deprecation") != "true" {
			t.Fatalf("v0 %s missing Sunset/Deprecation headers: %v", tc.v0, recV0.Header())
		}

		recV1 := httptest.NewRecorder()
		edge.ServeHTTP(recV1, g2AuthedReq(http.MethodGet, tc.v1, ""))
		if recV1.Code != tc.wantStatus {
			t.Fatalf("v1 %s status = %d, want %d", tc.v1, recV1.Code, tc.wantStatus)
		}
		if recV1.Header().Get("Sunset") != "" || recV1.Header().Get("Deprecation") != "" {
			t.Fatalf("v1 %s should omit Sunset/Deprecation headers: %v", tc.v1, recV1.Header())
		}

		if strings.HasPrefix(recV0.Header().Get("Content-Type"), "text/plain") {
			if recV0.Body.String() != recV1.Body.String() {
				t.Fatalf("v0 vs v1 plain body diverged for %s", tc.v0)
			}
			continue
		}
		normV0 := g2ParityNormalize(t, recV0.Body.Bytes())
		normV1 := g2ParityNormalize(t, recV1.Body.Bytes())
		if !reflect.DeepEqual(normV0, normV1) {
			t.Fatalf("v0 vs v1 json body diverged for %s:\nv0=%s\nv1=%s", tc.v0, recV0.Body.String(), recV1.Body.String())
		}
	}
	if core.calls.Load() != 0 {
		t.Fatalf("core calls = %d, want 0", core.calls.Load())
	}
}
