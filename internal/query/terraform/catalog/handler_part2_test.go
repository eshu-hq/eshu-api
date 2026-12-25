// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	terraformcatalog "github.com/eshu-hq/eshu-api/internal/pgstore/terraform/catalog"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

func TestValidationProfileAndBackendErrors(t *testing.T) {
	t.Parallel()

	// 400: mutually exclusive version_below and major_below
	mux := newTestMux(&fakeStore{}, querycontract.ProfileProduction)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/terraform/providers?version_below=5.0&major_below=5", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("mutually exclusive status = %d, want 400", rec.Code)
	}

	// 400: major_below overflow beyond int32 / maxVersionDigits
	for _, bad := range []string{"999999999999", "2147483648", "-1", "5.5", "abc"} {
		recBad := httptest.NewRecorder()
		mux.ServeHTTP(recBad, httptest.NewRequest(http.MethodGet, "/api/v0/terraform/providers?major_below="+bad, nil))
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("major_below=%q status = %d, want 400", bad, recBad.Code)
		}
	}

	// 400: empty cursor ({} -> e30) rejected on both endpoints
	for _, path := range []string{
		"/api/v0/terraform/providers?cursor=e30",
		"/api/v0/terraform/modules?cursor=e30",
	} {
		recCur := httptest.NewRecorder()
		mux.ServeHTTP(recCur, httptest.NewRequest(http.MethodGet, path, nil))
		if recCur.Code != http.StatusBadRequest {
			t.Fatalf("empty cursor %s status = %d, want 400", path, recCur.Code)
		}
	}

	// 501: local_lightweight unsupported
	muxLight := newTestMux(&fakeStore{}, querycontract.ProfileLocalLightweight)
	recLight := httptest.NewRecorder()
	muxLight.ServeHTTP(recLight, httptest.NewRequest(http.MethodGet, "/api/v0/terraform/modules", nil))
	if recLight.Code != http.StatusNotImplemented {
		t.Fatalf("local_lightweight status = %d, want 501", recLight.Code)
	}

	// 503: nil store
	muxNil := newTestMux(nil, querycontract.ProfileProduction)
	recNil := httptest.NewRecorder()
	muxNil.ServeHTTP(recNil, httptest.NewRequest(http.MethodGet, "/api/v0/terraform/providers", nil))
	if recNil.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil store status = %d, want 503", recNil.Code)
	}

	// 500: store error uses fixed message
	muxErr := newTestMux(&fakeStore{err: errors.New("secret db details")}, querycontract.ProfileProduction)
	recErr := httptest.NewRecorder()
	muxErr.ServeHTTP(recErr, httptest.NewRequest(http.MethodGet, "/api/v0/terraform/providers", nil))
	if recErr.Code != http.StatusInternalServerError {
		t.Fatalf("store error status = %d, want 500", recErr.Code)
	}
}

func collectQueryDurationMetrics(t *testing.T, reader *sdkmetric.ManualReader) map[string]string {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect metrics: %v", err)
	}
	outcomesByOp := map[string]string{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "eshu_dp_terraform_catalog_query_duration_seconds" {
				continue
			}
			hist := m.Data.(metricdata.Histogram[float64])
			for _, pt := range hist.DataPoints {
				op, _ := pt.Attributes.Value("operation")
				outcome, _ := pt.Attributes.Value("outcome")
				outcomesByOp[op.AsString()] = outcome.AsString()
			}
		}
	}
	return outcomesByOp
}

func TestListModulesConsumerCountRecordsTelemetryAndDegradedReason(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name              string
		consumerCounts    map[string]int
		consumerCountsErr error
		wantOutcome       string
		wantDegraded      bool
	}{
		{
			name:              "error sets degraded reason and records error telemetry",
			consumerCountsErr: errors.New("consumer count query timed out"),
			wantOutcome:       "error",
			wantDegraded:      true,
		},
		{
			name:           "success records ok telemetry without degraded reason",
			consumerCounts: map[string]int{"github.com/acme/tf-net": 2},
			wantOutcome:    "ok",
			wantDegraded:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			reader := sdkmetric.NewManualReader()
			provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
			inst, err := telemetry.NewInstruments(provider.Meter("test"))
			if err != nil {
				t.Fatalf("NewInstruments: %v", err)
			}

			store := &fakeStore{
				modulePage: terraformcatalog.ModulePage{
					Rows: []terraformcatalog.ModuleDeclarationRow{{
						ScopeID:          "git:repo-consumer",
						GenerationID:     "gen-1",
						RepoID:           "repo-consumer",
						RelativePath:     "main.tf",
						LineNumber:       10,
						ModuleName:       "net",
						Source:           "git::https://github.com/acme/tf-net.git?ref=v1.2.0",
						NormalizedSource: "github.com/acme/tf-net",
						SourceKind:       terraformcatalog.ModuleSourceKindGit,
						RawVersion:       "v1.2.0",
						SpecKind:         terraformcatalog.SpecKindExact,
					}},
				},
				consumerCounts:    tc.consumerCounts,
				consumerCountsErr: tc.consumerCountsErr,
			}
			mux := http.NewServeMux()
			(&Handler{Store: store, Profile: querycontract.ProfileProduction, Instruments: inst}).Mount(mux)

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/v0/terraform/modules", nil)
			req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}

			var env struct {
				Data struct {
					Reasons []string `json:"partial_reasons"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}
			hasDegraded := slices.Contains(env.Data.Reasons, "terraform_module_consumer_counts_unavailable")
			if hasDegraded != tc.wantDegraded {
				t.Fatalf("partial_reasons = %v, has consumer_counts_unavailable=%v, want %v", env.Data.Reasons, hasDegraded, tc.wantDegraded)
			}

			outcomesByOp := collectQueryDurationMetrics(t, reader)
			if got := outcomesByOp["module_consumer_counts"]; got != tc.wantOutcome {
				t.Fatalf("operation module_consumer_counts outcome = %q, want %q (all=%v)", got, tc.wantOutcome, outcomesByOp)
			}
			if got := outcomesByOp["module_relationships"]; got != "ok" {
				t.Fatalf("operation module_relationships outcome = %q, want ok (all=%v)", got, outcomesByOp)
			}
		})
	}
}
