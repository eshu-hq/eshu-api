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
)

func serviceReportParityEdge(t *testing.T, mux http.Handler, sunset string) (http.Handler, *countingCore) {
	t.Helper()
	core := newCountingCore(t)
	h := NewServer(core.srv.URL, skeletonTestKey).
		WithServiceReportCompute(true).
		WithServiceReportLibrary(mux).
		Handler(sunset)
	return h, core
}

func assertServiceReportParityCase(t *testing.T, refMux, edge http.Handler, core *countingCore, url, body, accept string, wantStatus int) []byte {
	t.Helper()
	beforeCore := core.calls.Load()

	doReq := func(h http.Handler) *httptest.ResponseRecorder {
		req := g2AuthedReq(http.MethodPost, url, body)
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
		t.Fatalf("POST %s hit core (%d -> %d)", url, beforeCore, core.calls.Load())
	}
	if got.Code != want.Code || got.Code != wantStatus {
		t.Fatalf("POST %s status got=%d want=%d (expected=%d)\ngotBody=%s\nwantBody=%s",
			url, got.Code, want.Code, wantStatus, got.Body.String(), want.Body.String())
	}
	if gotCT, wantCT := got.Header().Get("Content-Type"), want.Header().Get("Content-Type"); gotCT != wantCT {
		t.Fatalf("POST %s Content-Type got=%q want=%q", url, gotCT, wantCT)
	}
	if wantStatus == http.StatusNotFound {
		if got.Body.String() != want.Body.String() {
			t.Fatalf("POST %s 404 body got=%q want=%q", url, got.Body.String(), want.Body.String())
		}
		return got.Body.Bytes()
	}

	gotNorm := g2ParityNormalize(t, got.Body.Bytes())
	wantNorm := g2ParityNormalize(t, want.Body.Bytes())
	if !reflect.DeepEqual(gotNorm, wantNorm) {
		t.Fatalf("POST %s body diverged:\ngot:  %s\nwant: %s", url, got.Body.String(), want.Body.String())
	}
	return got.Body.Bytes()
}

func TestServiceReportComposeDifferentialParity(t *testing.T) {
	t.Parallel()

	refMux := serviceReportRefMux(t)
	edge, core := serviceReportParityEdge(t, refMux, "")

	minimalDossier := `{"dossier":{"service":"checkout","summary":"Checkout service"}}`
	fullDossier := `{
		"dossier":{"service":"checkout","summary":"Checkout service","repository":"org/checkout"},
		"truth":{"level":"complete","profile":"production"},
		"supply_chain":{"service":"checkout","findings":[{"id":"CVE-2026-0001"}]},
		"supply_chain_truth":{"level":"complete","profile":"production"}
	}`
	oversizeBody := `{"dossier":{"service":"checkout","pad":"` + strings.Repeat("a", (1<<20)+64) + `"}}`

	cases := []struct {
		name       string
		url        string
		body       string
		accept     string
		wantStatus int
		wantEnvErr bool
	}{
		{"200 minimal json", serviceReportComposePath, minimalDossier, "application/json", http.StatusOK, false},
		{"200 minimal envelope", serviceReportComposePath, minimalDossier, EnvelopeMIME, http.StatusOK, false},
		{"200 full json", serviceReportComposePath, fullDossier, "application/json", http.StatusOK, false},
		{"200 full envelope", serviceReportComposePath, fullDossier, EnvelopeMIME, http.StatusOK, false},
		{"400 empty body json", serviceReportComposePath, "", "application/json", http.StatusBadRequest, false},
		{"400 empty body envelope", serviceReportComposePath, "", EnvelopeMIME, http.StatusBadRequest, true},
		{"400 malformed json plain", serviceReportComposePath, `{bad`, "application/json", http.StatusBadRequest, false},
		{"400 malformed json envelope", serviceReportComposePath, `{bad`, EnvelopeMIME, http.StatusBadRequest, true},
		{"400 unknown field json", serviceReportComposePath, `{"dossire":{"service":"checkout"}}`, "application/json", http.StatusBadRequest, false},
		{"400 unknown field envelope", serviceReportComposePath, `{"dossire":{"service":"checkout"}}`, EnvelopeMIME, http.StatusBadRequest, true},
		{"400 trailing json token plain", serviceReportComposePath, minimalDossier + `{"extra":1}`, "application/json", http.StatusBadRequest, false},
		{"400 trailing json token envelope", serviceReportComposePath, minimalDossier + `{"extra":1}`, EnvelopeMIME, http.StatusBadRequest, true},
		{"400 missing dossier json", serviceReportComposePath, `{}`, "application/json", http.StatusBadRequest, false},
		{"400 missing dossier envelope", serviceReportComposePath, `{}`, EnvelopeMIME, http.StatusBadRequest, true},
		{"400 empty dossier json", serviceReportComposePath, `{"dossier":{}}`, "application/json", http.StatusBadRequest, false},
		{"400 empty dossier envelope", serviceReportComposePath, `{"dossier":{}}`, EnvelopeMIME, http.StatusBadRequest, true},
		{"413 oversize body json", serviceReportComposePath, oversizeBody, "application/json", http.StatusRequestEntityTooLarge, false},
		{"413 oversize body envelope", serviceReportComposePath, oversizeBody, EnvelopeMIME, http.StatusRequestEntityTooLarge, true},
		{"404 trailing slash", serviceReportComposePath + "/", minimalDossier, "application/json", http.StatusNotFound, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := assertServiceReportParityCase(t, refMux, edge, core, tc.url, tc.body, tc.accept, tc.wantStatus)
			if tc.wantEnvErr {
				// #442 uses querycontract.WriteErrorEnvelope, so Accept: application/eshu.envelope+json
				// wraps 400 and 413 in ResponseEnvelope{error:{code,message}}.
				var env struct {
					Error *struct {
						Code    string `json:"code"`
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal(raw, &env); err != nil || env.Error == nil || env.Error.Code == "" || env.Error.Message == "" {
					t.Fatalf("envelope error body = %s (%v), want ResponseEnvelope{error:{code,message}}", string(raw), err)
				}
			}
		})
	}
	if core.calls.Load() != 0 {
		t.Fatalf("core calls = %d, want 0", core.calls.Load())
	}
}

func TestServiceReportSunsetAndV1AliasParity(t *testing.T) {
	t.Parallel()

	refMux := serviceReportRefMux(t)
	edge, core := serviceReportParityEdge(t, refMux, "2027-06-30")

	const body = `{"dossier":{"service":"checkout","summary":"Checkout service"}}`

	recV0 := httptest.NewRecorder()
	edge.ServeHTTP(recV0, g2AuthedReq(http.MethodPost, serviceReportComposePath, body))
	if recV0.Code != http.StatusOK {
		t.Fatalf("v0 status = %d; body=%s", recV0.Code, recV0.Body.String())
	}
	if recV0.Header().Get("Sunset") == "" || recV0.Header().Get("Deprecation") != "true" {
		t.Fatalf("v0 missing Sunset/Deprecation headers: %v", recV0.Header())
	}

	recV1 := httptest.NewRecorder()
	edge.ServeHTTP(recV1, g2AuthedReq(http.MethodPost, "/api/v1/service/report/compose", body))
	if recV1.Code != http.StatusOK {
		t.Fatalf("v1 status = %d; body=%s", recV1.Code, recV1.Body.String())
	}
	if recV1.Header().Get("Sunset") != "" || recV1.Header().Get("Deprecation") != "" {
		t.Fatalf("v1 should omit Sunset/Deprecation headers: %v", recV1.Header())
	}
	normV0 := g2ParityNormalize(t, recV0.Body.Bytes())
	normV1 := g2ParityNormalize(t, recV1.Body.Bytes())
	if !reflect.DeepEqual(normV0, normV1) {
		t.Fatalf("v0 vs v1 body diverged:\nv0=%s\nv1=%s", recV0.Body.String(), recV1.Body.String())
	}

	// /api/v1/service/report/compose/ trailing slash returns 404 locally with 0 core calls.
	recV1Slash := httptest.NewRecorder()
	edge.ServeHTTP(recV1Slash, g2AuthedReq(http.MethodPost, "/api/v1/service/report/compose/", body))
	if recV1Slash.Code != http.StatusNotFound {
		t.Fatalf("v1 trailing slash status = %d, want 404", recV1Slash.Code)
	}
	if core.calls.Load() != 0 {
		t.Fatalf("core calls = %d, want 0", core.calls.Load())
	}
}
