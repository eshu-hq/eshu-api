// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

var v0918ReadSpecKeys = []string{
	observabilityDashboardsPath,
	observabilityRulesPath,
	observabilitySignalsPath,
	incidentsListPath,
	incidentsServicesPath,
	incidentsEscalationPath,
	incidentsOnCallPath,
}

func TestV0918ReadRoutesRouteToLaneHandlersAndAuthGate(t *testing.T) {
	t.Parallel()

	obsHits := map[string]int{}
	obsHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		obsHits[r.URL.Path]++
		w.WriteHeader(http.StatusOK)
	})
	incHits := map[string]int{}
	incHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		incHits[r.URL.Path]++
		w.WriteHeader(http.StatusOK)
	})

	srv := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneObservability, true).
		WithWaveComputeReady(WaveLaneObservability, true).
		WithWaveComputeHandler(WaveLaneObservability, obsHandler).
		WithWaveCompute(WaveLaneIncident, true).
		WithWaveComputeReady(WaveLaneIncident, true).
		WithWaveComputeHandler(WaveLaneIncident, incHandler)
	handler := srv.Handler(DefaultV0Sunset)

	for _, path := range []string{
		observabilityDashboardsPath,
		observabilityRulesPath,
		observabilitySignalsPath,
		incidentsListPath,
		incidentsServicesPath,
		incidentsEscalationPath,
		incidentsOnCallPath,
	} {
		unauthReq := httptest.NewRequest(http.MethodGet, path, nil)
		unauthRec := httptest.NewRecorder()
		handler.ServeHTTP(unauthRec, unauthReq)
		if unauthRec.Code != http.StatusUnauthorized {
			t.Errorf("unauthenticated GET %s = %d, want 401", path, unauthRec.Code)
		}

		req := authedRequest(http.MethodGet, path)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("authenticated GET %s = %d, want 200", path, rec.Code)
		}

		v1Path := "/api/v1" + path[len("/api/v0"):]
		v1Req := authedRequest(http.MethodGet, v1Path)
		v1Rec := httptest.NewRecorder()
		handler.ServeHTTP(v1Rec, v1Req)
		if v1Rec.Code != http.StatusOK {
			t.Errorf("authenticated GET %s = %d, want 200", v1Path, v1Rec.Code)
		}
	}

	for _, path := range []string{observabilityDashboardsPath, observabilityRulesPath, observabilitySignalsPath} {
		if obsHits[path] != 2 {
			t.Errorf("observability handler hits for %s = %d, want 2 (v0 + v1)", path, obsHits[path])
		}
	}
	for _, path := range []string{incidentsListPath, incidentsServicesPath, incidentsEscalationPath, incidentsOnCallPath} {
		if incHits[path] != 2 {
			t.Errorf("incident handler hits for %s = %d, want 2 (v0 + v1)", path, incHits[path])
		}
	}
}
