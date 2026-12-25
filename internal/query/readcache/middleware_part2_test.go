// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package readcache

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestMiddlewareCancellationDetachesSingleCallerAndCancelsWhenZeroWaiters(t *testing.T) {
	t.Parallel()

	t.Run("leader_cancels_joiner_succeeds", func(t *testing.T) {
		t.Parallel()

		started := make(chan struct{})
		release := make(chan struct{})
		var backendCanceled atomic.Bool

		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/v0/status/pipeline", func(w http.ResponseWriter, r *http.Request) {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				backendCanceled.Store(true)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"health":"ok"}`))
		})

		handler := Middleware(mux, mux, New(DefaultConfig(), nil))

		leaderCtx, cancelLeader := context.WithCancel(context.Background())
		leaderDone := make(chan int, 1)
		go func() {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/status/pipeline", nil).WithContext(leaderCtx))
			leaderDone <- rec.Code
		}()

		<-started
		joinerDone := make(chan int, 1)
		go func() {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/status/pipeline", nil))
			joinerDone <- rec.Code
		}()

		// Give joiner a moment to register as waiter.
		time.Sleep(25 * time.Millisecond)
		cancelLeader()

		if code := <-leaderDone; code != querycontract.StatusClientClosedRequest {
			t.Fatalf("canceled leader status = %d, want 499", code)
		}
		close(release)
		if code := <-joinerDone; code != http.StatusOK {
			t.Fatalf("joiner status = %d, want 200", code)
		}
		if backendCanceled.Load() {
			t.Fatal("backend fetch was canceled despite active joiner")
		}
	})

	t.Run("all_waiters_cancel_cancels_backend", func(t *testing.T) {
		t.Parallel()

		started := make(chan struct{})
		backendCanceled := make(chan struct{})

		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/v0/status/pipeline", func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
			close(backendCanceled)
		})

		handler := Middleware(mux, mux, New(DefaultConfig(), nil))

		ctx1, cancel1 := context.WithCancel(context.Background())
		ctx2, cancel2 := context.WithCancel(context.Background())
		code1 := make(chan int, 1)
		code2 := make(chan int, 1)

		go func() {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/status/pipeline", nil).WithContext(ctx1))
			code1 <- rec.Code
		}()
		<-started
		go func() {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/status/pipeline", nil).WithContext(ctx2))
			code2 <- rec.Code
		}()

		time.Sleep(25 * time.Millisecond)
		cancel1()
		cancel2()

		if c := <-code1; c != querycontract.StatusClientClosedRequest {
			t.Fatalf("caller 1 status = %d, want 499", c)
		}
		if c := <-code2; c != querycontract.StatusClientClosedRequest {
			t.Fatalf("caller 2 status = %d, want 499", c)
		}
		select {
		case <-backendCanceled:
		case <-time.After(2 * time.Second):
			t.Fatal("backend fetch context was not canceled after last waiter disconnected")
		}
	})
}

func TestMiddlewarePanicRecoveryRemovesFlightAndDoesNotCache(t *testing.T) {
	t.Parallel()

	var attempt atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v0/security/posture", func(w http.ResponseWriter, _ *http.Request) {
		if attempt.Add(1) == 1 {
			close(started)
			<-release
			panic("simulated downstream panic")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"recovered":true}`))
	})

	cache := New(DefaultConfig(), nil)
	handler := Middleware(mux, mux, cache)

	res1 := make(chan int, 1)
	res2 := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/security/posture", nil))
		res1 <- rec.Code
	}()
	<-started
	go func() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/security/posture", nil))
		res2 <- rec.Code
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)

	if c := <-res1; c != http.StatusInternalServerError {
		t.Fatalf("leader panic status = %d, want 500", c)
	}
	if c := <-res2; c != http.StatusInternalServerError {
		t.Fatalf("joiner panic status = %d, want 500", c)
	}
	if n, _ := testCacheStats(cache); n != 0 {
		t.Fatalf("cache entries after panic = %d, want 0", n)
	}

	// Next request must start a fresh flight and succeed.
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/api/v0/security/posture", nil))
	if rec3.Code != http.StatusOK || rec3.Body.String() != `{"recovered":true}` {
		t.Fatalf("post-panic request = (%d, %q), want (200, recovered)", rec3.Code, rec3.Body.String())
	}
}

func TestMiddlewareSuppressionPostPurgesSupplyChainAndFencesInFlight(t *testing.T) {
	t.Parallel()

	var findingsVersion atomic.Int32
	findingsVersion.Store(1)
	inFlightStarted := make(chan struct{})
	inFlightRelease := make(chan struct{})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v0/supply-chain/impact/findings", func(w http.ResponseWriter, _ *http.Request) {
		v := findingsVersion.Load()
		if v == 2 {
			close(inFlightStarted)
			<-inFlightRelease
		}
		w.Header().Set("Content-Type", "application/json")
		if v == 1 {
			_, _ = w.Write([]byte(`{"suppressed":false,"v":1}`))
			return
		}
		if v == 2 {
			_, _ = w.Write([]byte(`{"suppressed":false,"v":2}`))
			return
		}
		_, _ = w.Write([]byte(`{"suppressed":true,"v":3}`))
	})
	mux.HandleFunc("GET /api/v0/security/findings", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sec":1}`))
	})
	mux.HandleFunc("POST /api/v0/supply-chain/impact/suppressions", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("fail") == "1" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"created":true}`))
	})

	cache := New(DefaultConfig(), nil)
	handler := Middleware(mux, mux, cache)

	// Warm supply_chain and security caches.
	recSC := httptest.NewRecorder()
	handler.ServeHTTP(recSC, httptest.NewRequest(http.MethodGet, "/api/v0/supply-chain/impact/findings", nil))
	recSec := httptest.NewRecorder()
	handler.ServeHTTP(recSec, httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil))
	if n, _ := testCacheStats(cache); n != 2 {
		t.Fatalf("warm stats = %d, want 2", n)
	}

	// Failed 400 POST must NOT purge supply_chain.
	recFail := httptest.NewRecorder()
	handler.ServeHTTP(recFail, httptest.NewRequest(http.MethodPost, "/api/v0/supply-chain/impact/suppressions?fail=1", nil))
	if n, _ := testCacheStats(cache); n != 2 {
		t.Fatalf("after 400 POST stats = %d, want 2", n)
	}

	// 201 POST purges supply_chain only, leaving security cached.
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, httptest.NewRequest(http.MethodPost, "/api/v0/supply-chain/impact/suppressions", nil))
	if recOK.Code != http.StatusCreated {
		t.Fatalf("POST status = %d, want 201", recOK.Code)
	}
	if n, _ := testCacheStats(cache); n != 1 {
		t.Fatalf("after 201 POST stats = %d, want 1 (security only)", n)
	}

	// Epoch fence: start an in-flight v=2 fetch, run another 201 suppression
	// POST while it is in flight, then let v=2 finish -> v=2 must NOT be stored!
	findingsVersion.Store(2)
	inFlightDone := make(chan struct{})
	go func() {
		defer close(inFlightDone)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/supply-chain/impact/findings", nil))
	}()
	<-inFlightStarted

	recOK2 := httptest.NewRecorder()
	handler.ServeHTTP(recOK2, httptest.NewRequest(http.MethodPost, "/api/v0/supply-chain/impact/suppressions", nil))
	if recOK2.Code != http.StatusCreated {
		t.Fatalf("second POST status = %d, want 201", recOK2.Code)
	}
	close(inFlightRelease)
	<-inFlightDone

	// Next GET must see v=3 (not stale v=2).
	findingsVersion.Store(3)
	recFresh := httptest.NewRecorder()
	handler.ServeHTTP(recFresh, httptest.NewRequest(http.MethodGet, "/api/v0/supply-chain/impact/findings", nil))
	if recFresh.Body.String() != `{"suppressed":true,"v":3}` {
		t.Fatalf("post-purge read = %q, want v=3 (in-flight pre-purge response must not populate cache)", recFresh.Body.String())
	}
}

func TestMiddlewareCrossTenantIsolationEndToEnd(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v0/security/findings", func(w http.ResponseWriter, r *http.Request) {
		authCtx, _ := auth.AuthContextFromContext(r.Context())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tenant":"` + authCtx.TenantID + `"}`))
	})

	handler := Middleware(mux, mux, New(DefaultConfig(), nil))

	for _, tenant := range []string{"tenant-a", "tenant-b", "tenant-a"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil)
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
			Mode:     auth.AuthModeScoped,
			TenantID: tenant,
		}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		want := `{"tenant":"` + tenant + `"}`
		if rec.Body.String() != want {
			t.Fatalf("tenant %s got %q, want %q", tenant, rec.Body.String(), want)
		}
	}
}

func TestMiddlewareEmitsTelemetryMetricsAndSpan(t *testing.T) {
	// Not parallel: installs global tracer provider for span verification.
	reader := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = meterProvider.Shutdown(context.Background()) })

	inst, err := telemetry.NewInstruments(meterProvider.Meter(telemetry.DefaultSignalName))
	if err != nil {
		t.Fatalf("NewInstruments() error = %v", err)
	}

	spanRecorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder))
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		_ = tp.Shutdown(context.Background())
	})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v0/supply-chain/advisories", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"advisories":[]}`))
	})
	mux.HandleFunc("POST /api/v0/supply-chain/impact/suppressions", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})

	handler := Middleware(mux, mux, New(DefaultConfig(), inst))

	// Miss -> Hit -> 304 -> Purge.
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/api/v0/supply-chain/advisories", nil))
	etag := rec1.Header().Get("ETag")

	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/v0/supply-chain/advisories", nil))

	req304 := httptest.NewRequest(http.MethodGet, "/api/v0/supply-chain/advisories", nil)
	req304.Header.Set("If-None-Match", etag)
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req304)

	recPurge := httptest.NewRecorder()
	handler.ServeHTTP(recPurge, httptest.NewRequest(http.MethodPost, "/api/v0/supply-chain/impact/suppressions", nil))

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	metricsByName := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			metricsByName[m.Name] = m
		}
	}

	reqSum := metricsByName["eshu_dp_query_read_cache_requests_total"].Data.(metricdata.Sum[int64])
	outcomes := map[string]int64{}
	for _, dp := range reqSum.DataPoints {
		if val, ok := dp.Attributes.Value("outcome"); ok {
			outcomes[val.AsString()] = dp.Value
		}
	}
	for _, wantOutcome := range []string{"miss", "hit", "not_modified"} {
		if outcomes[wantOutcome] != 1 {
			t.Fatalf("outcome %q count = %d, want 1 (all=%v)", wantOutcome, outcomes[wantOutcome], outcomes)
		}
	}

	evictSum := metricsByName["eshu_dp_query_read_cache_evictions_total"].Data.(metricdata.Sum[int64])
	if len(evictSum.DataPoints) != 1 || evictSum.DataPoints[0].Value != 1 {
		t.Fatalf("evictions = %+v, want 1 purge eviction", evictSum.DataPoints)
	}

	entriesGauge := metricsByName["eshu_dp_query_read_cache_entries"].Data.(metricdata.Gauge[int64])
	if len(entriesGauge.DataPoints) == 0 || entriesGauge.DataPoints[0].Value != 0 {
		t.Fatalf("entries gauge after purge = %+v, want 0", entriesGauge.DataPoints)
	}

	var foundSpan bool
	for _, s := range spanRecorder.Ended() {
		if s.Name() == telemetry.SpanQueryReadCache {
			foundSpan = true
			break
		}
	}
	if !foundSpan {
		t.Fatalf("missing span %q", telemetry.SpanQueryReadCache)
	}
}
