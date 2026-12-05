// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const metricsTimeSeriesPath = "/api/v0/metrics/timeseries"

var metricsStampPattern = regexp.MustCompile(`"(observed_at|as_of)":"([^"]*)"`)

func normalizeMetricsParityBody(body string) string {
	now := time.Now()
	return metricsStampPattern.ReplaceAllStringFunc(body, func(field string) string {
		parts := metricsStampPattern.FindStringSubmatch(field)
		stamp, err := time.Parse(time.RFC3339, parts[2])
		if err != nil || stamp.Sub(now).Abs() > 2*time.Minute {
			return field
		}
		return `"` + parts[1] + `":"NORMALIZED"`
	})
}

func assertMetricsParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d (body=%q want=%q)", name, got.Code, want.Code, got.Body.String(), want.Body.String())
	}
	if gBody, wBody := normalizeMetricsParityBody(got.Body.String()), normalizeMetricsParityBody(want.Body.String()); gBody != wBody {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, gBody, wBody)
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for k := range h {
			if seen[k] || scannerParitySkipHeaders[k] {
				continue
			}
			seen[k] = true
			if gv, wv := got.Header().Values(k), want.Header().Values(k); !equalStrings(gv, wv) {
				t.Errorf("%s: header %s = %q, want %q", name, k, gv, wv)
			}
		}
	}
}

func newMetricsBoundedClient(tb testing.TB) *http.Client {
	tb.Helper()
	tr := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	tb.Cleanup(tr.CloseIdleConnections)
	return &http.Client{
		Transport: tr,
		Timeout:   WaveComputeRequestBudget,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func newMetricsStubPrometheus(tb testing.TB) (*httptest.Server, *atomic.Int64) {
	tb.Helper()
	var hits atomic.Int64
	fixedT1 := time.Date(2026, 6, 1, 11, 55, 0, 0, time.UTC).Unix()
	fixedT2 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	srv := newLingerServer(tb, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/prometheus/api/v1/query_range" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer prom-parity-tok" || r.Header.Get("X-Scope-OrgID") != "tenant-parity" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query().Get("query")
		switch {
		case strings.Contains(q, "eshu_dp_canonical_nodes_written_total"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
		case strings.Contains(q, "eshu_runtime_queue_dead_letter"):
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`upstream mimir failure secret=hunter2`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"values":[[%d,"12.5"],[%d,"19.25"]]}]}}`,
				fixedT1, fixedT2)
		}
	}))
	tb.Cleanup(srv.Close)
	return srv, &hits
}

func metricsParityMux(tb testing.TB, src coreserve.MetricsTimeSeriesSource) http.Handler {
	tb.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		Metrics:                   src,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		tb.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func metricsConfiguredSource(tb testing.TB, baseURL string) coreserve.MetricsTimeSeriesSource {
	tb.Helper()
	src, err := coreserve.NewPrometheusMetricsTimeSeriesSource(coreserve.PrometheusMetricsTimeSeriesConfig{
		BaseURL:    baseURL,
		PathPrefix: "/prometheus",
		Token:      "prom-parity-tok",
		TenantID:   "tenant-parity",
		Client:     newMetricsBoundedClient(tb),
		Now:        func() time.Time { return time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		tb.Fatalf("NewPrometheusMetricsTimeSeriesSource: %v", err)
	}
	return src
}

func TestMetricsTimeSeriesParityConfiguredAndUnconfigured(t *testing.T) {
	t.Parallel()

	t.Run("configured Prometheus source", func(t *testing.T) {
		t.Parallel()
		prom, promHits := newMetricsStubPrometheus(t)
		localMux := metricsParityMux(t, metricsConfiguredSource(t, prom.URL))
		refMux := metricsParityMux(t, metricsConfiguredSource(t, prom.URL))

		coreHits := &countingLibrary{body: "unused"}
		upstream := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.calls.Add(1)
			refMux.ServeHTTP(w, r)
		}))
		t.Cleanup(upstream.Close)

		srv := NewServer(upstream.URL, skeletonTestKey).
			WithMetricsCompute(true).WithMetricsHandler(localMux).WithMetricsReady(true)
		counter := InstallCoreCallCounter(srv)
		onHandler := srv.Handler(DefaultV0Sunset)
		standalone := deprecationHeadersMiddleware(v1PrefixAliasMiddleware(srv.instrumented(viaNative, refMux)), DefaultV0Sunset)

		fwdSrv := NewServer(upstream.URL, skeletonTestKey).
			WithMetricsHandler(localMux).WithMetricsReady(true)
		fwdHandler := fwdSrv.Handler(DefaultV0Sunset)

		cases := []struct {
			name   string
			target string
			accept string
			status int
		}{
			{"200 v0 json queue_depth", metricsTimeSeriesPath + "?metric=queue_depth&window=1h&step=5m", "", http.StatusOK},
			{"200 v0 envelope queue_depth", metricsTimeSeriesPath + "?metric=queue_depth&window=1h&step=5m", EnvelopeMIME, http.StatusOK},
			{"200 v1 alias ingest_rate", "/api/v1/metrics/timeseries?metric=ingest_rate&window=1h&step=5m", "", http.StatusOK},
			{"200 empty building series", metricsTimeSeriesPath + "?metric=graph_nodes&window=1h&step=5m", "", http.StatusOK},
			{"404 trailing slash parity", metricsTimeSeriesPath + "/?metric=queue_depth", "", http.StatusNotFound},
			{"400 missing metric", metricsTimeSeriesPath, "", http.StatusBadRequest},
			{"400 unsupported metric", metricsTimeSeriesPath + "?metric=not_a_metric", "", http.StatusBadRequest},
			{"400 unsupported metric envelope", metricsTimeSeriesPath + "?metric=not_a_metric", EnvelopeMIME, http.StatusBadRequest},
			{"400 invalid step below min", metricsTimeSeriesPath + "?metric=queue_depth&window=1h&step=1s", "", http.StatusBadRequest},
			{"400 too many samples", metricsTimeSeriesPath + "?metric=queue_depth&window=30d&step=10s", "", http.StatusBadRequest},
			{"500 upstream failure fixed body", metricsTimeSeriesPath + "?metric=dead_letters&window=1h&step=5m", "", http.StatusInternalServerError},
		}

		for _, tc := range cases {
			want := serveRepositoriesIdentical(standalone, tc.target, tc.accept)
			got := serveRepositoriesIdentical(onHandler, tc.target, tc.accept)
			if got.Code != tc.status {
				t.Errorf("%s: status = %d, want %d (body=%q)", tc.name, got.Code, tc.status, got.Body.String())
			}
			if strings.Contains(got.Body.String(), "hunter2") {
				t.Errorf("%s: response leaked upstream error: %s", tc.name, got.Body.String())
			}
			assertMetricsParity(t, tc.name+"/standalone", got, want)
			counter.AssertZero(t, tc.name)

			before := coreHits.callCount()
			fwdSrv.WithMetricsCompute(false)
			offRec := serveRepositoriesIdentical(fwdHandler, tc.target, tc.accept)
			if hits := coreHits.callCount(); hits != before+1 {
				t.Errorf("%s: OFF core hits %d -> %d, want +1", tc.name, before, hits)
			}
			fwdSrv.WithMetricsCompute(true)
			localRec := serveRepositoriesIdentical(fwdHandler, tc.target, tc.accept)
			if hits := coreHits.callCount(); hits != before+1 {
				t.Errorf("%s: ON core hits %d -> %d, want 0 new core calls", tc.name, before+1, hits)
			}
			assertMetricsParity(t, tc.name+"/off-forward", localRec, offRec)
		}

		if promHits.Load() == 0 {
			t.Fatal("expected stub Prometheus to be queried")
		}

		// Verify real samples and freshness shapes (envelope carries truth).
		okRec := serveRepositoriesIdentical(onHandler, metricsTimeSeriesPath+"?metric=queue_depth&window=1h&step=5m", EnvelopeMIME)
		for _, want := range []string{`"metric":"queue_depth"`, `"unit":"items"`, `"v":12.5`, `"v":19.25`, `"state":"fresh"`} {
			if !strings.Contains(okRec.Body.String(), want) {
				t.Errorf("200 envelope body missing %s: %s", want, okRec.Body.String())
			}
		}

		// Auth classes: keyless & junk cookie -> 401 with zero core & zero Prometheus calls.
		for _, tc := range []struct {
			name, cookie string
		}{
			{name: "keyless"},
			{name: "junk cookie", cookie: "theme=dark"},
		} {
			beforeCore := coreHits.callCount()
			beforeProm := promHits.Load()
			req := httptest.NewRequest(http.MethodGet, metricsTimeSeriesPath+"?metric=queue_depth", nil)
			if tc.cookie != "" {
				req.Header.Set("Cookie", tc.cookie)
			}
			rec := httptest.NewRecorder()
			onHandler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || coreHits.callCount() != beforeCore || promHits.Load() != beforeProm {
				t.Errorf("%s = (%d, core=%d->%d, prom=%d->%d), want 401/0/0",
					tc.name, rec.Code, beforeCore, coreHits.callCount(), beforeProm, promHits.Load())
			}
		}

		// Foreign bearer and session cookie still relay explicitly to core even when ON.
		for _, tc := range []struct {
			name, header, value string
		}{
			{"foreign bearer", "Authorization", "Bearer foreign-scoped-token"},
			{"session cookie", "Cookie", "eshu_session=opaque-session-id"},
		} {
			beforeCore := coreHits.callCount()
			req := httptest.NewRequest(http.MethodGet, metricsTimeSeriesPath+"?metric=queue_depth", nil)
			req.Header.Set(tc.header, tc.value)
			rec := httptest.NewRecorder()
			onHandler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || coreHits.callCount() != beforeCore+1 {
				t.Errorf("%s relay = (%d, core=%d->%d), want core 401 with +1 core hit",
					tc.name, rec.Code, beforeCore, coreHits.callCount())
			}
		}

		// 403 family-deny when authorizer rejects non-all-scopes.
		denyRec := httptest.NewRecorder()
		denyReq := authedRequest(http.MethodGet, metricsTimeSeriesPath+"?metric=queue_depth")
		srv.serveWaveComputeLocalAs(denyRec, denyReq, false, mustWaveComputeLaneIndex(WaveLaneMetrics), authorizeW8aSharedKey, w8aFamilyDenyMessage)
		if denyRec.Code != http.StatusForbidden || !strings.Contains(denyRec.Body.String(), w8aFamilyDenyMessage) {
			t.Errorf("403 deny = (%d, %q)", denyRec.Code, denyRec.Body.String())
		}

		// 503 fail-closed when ON + unready/unwired with zero core calls.
		unreadySrv := NewServer(upstream.URL, skeletonTestKey).WithMetricsCompute(true).WithMetricsReady(false)
		unreadyCounter := InstallCoreCallCounter(unreadySrv)
		rec503 := serveRepositoriesIdentical(unreadySrv.Handler(DefaultV0Sunset), metricsTimeSeriesPath+"?metric=queue_depth", "")
		if rec503.Code != http.StatusServiceUnavailable {
			t.Errorf("unready status = %d, want 503", rec503.Code)
		}
		unreadyCounter.AssertZero(t, "unready 503")
	})

	t.Run("unconfigured Prometheus source (Metrics nil) matches core byte-for-byte", func(t *testing.T) {
		t.Parallel()
		localMux := metricsParityMux(t, nil)
		refMux := metricsParityMux(t, nil)

		coreHits := &countingLibrary{body: "unused"}
		upstream := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.calls.Add(1)
			refMux.ServeHTTP(w, r)
		}))
		t.Cleanup(upstream.Close)

		srv := NewServer(upstream.URL, skeletonTestKey).
			WithMetricsCompute(true).WithMetricsHandler(localMux).WithMetricsReady(true)
		counter := InstallCoreCallCounter(srv)
		onHandler := srv.Handler(DefaultV0Sunset)
		offHandler := NewServer(upstream.URL, skeletonTestKey).WithMetricsCompute(false).Handler(DefaultV0Sunset)
		standalone := deprecationHeadersMiddleware(v1PrefixAliasMiddleware(srv.instrumented(viaNative, refMux)), DefaultV0Sunset)

		for _, tc := range []struct {
			name, target, accept string
			status               int
		}{
			{"unconfigured 200 json", metricsTimeSeriesPath + "?metric=queue_depth", "", http.StatusOK},
			{"unconfigured 200 envelope", metricsTimeSeriesPath + "?metric=queue_depth", EnvelopeMIME, http.StatusOK},
			{"unconfigured 200 v1 alias", "/api/v1/metrics/timeseries?metric=ingest_rate&window=6h&step=15m", "", http.StatusOK},
			{"unconfigured 400 missing metric", metricsTimeSeriesPath, "", http.StatusBadRequest},
			{"unconfigured 404 trailing slash", metricsTimeSeriesPath + "/?metric=queue_depth", "", http.StatusNotFound},
		} {
			wantStandalone := serveRepositoriesIdentical(standalone, tc.target, tc.accept)
			gotLocal := serveRepositoriesIdentical(onHandler, tc.target, tc.accept)
			if gotLocal.Code != tc.status {
				t.Errorf("%s: status = %d, want %d (body=%q)", tc.name, gotLocal.Code, tc.status, gotLocal.Body.String())
			}
			assertMetricsParity(t, tc.name+"/standalone", gotLocal, wantStandalone)
			counter.AssertZero(t, tc.name)

			before := coreHits.callCount()
			wantOff := serveRepositoriesIdentical(offHandler, tc.target, tc.accept)
			if coreHits.callCount() != before+1 {
				t.Errorf("%s: OFF core hits = %d, want %d", tc.name, coreHits.callCount(), before+1)
			}
			assertMetricsParity(t, tc.name+"/off-forward", gotLocal, wantOff)
		}

		rec := serveRepositoriesIdentical(onHandler, metricsTimeSeriesPath+"?metric=queue_depth", EnvelopeMIME)
		for _, want := range []string{`"points":[]`, `"state":"unavailable"`, `"missing_collector_completion"`, `"level":"fallback"`} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("unconfigured 200 envelope missing %s: %s", want, rec.Body.String())
			}
		}
	})
}

// Not parallel: swaps http.DefaultTransport.
func TestMetricsTimeSeriesOnUsesNoDefaultTransportOrCore(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	prom, promHits := newMetricsStubPrometheus(t)
	library := metricsParityMux(t, metricsConfiguredSource(t, prom.URL))
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)

	srv := NewServer(upstream.URL, skeletonTestKey).
		WithMetricsCompute(true).WithMetricsHandler(library).WithMetricsReady(true)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	for _, target := range []string{
		metricsTimeSeriesPath + "?metric=queue_depth&window=1h&step=5m",
		metricsTimeSeriesPath + "?metric=graph_nodes&window=1h&step=5m",
		metricsTimeSeriesPath + "?metric=not_a_metric",
	} {
		rec := serveRepositoriesIdentical(handler, target, "")
		if rec.Code >= http.StatusInternalServerError {
			t.Errorf("%s = %d %q, want non-5xx", target, rec.Code, rec.Body.String())
		}
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
	if core.hits != 0 || promHits.Load() != 2 {
		t.Fatalf("core.hits=%d promHits=%d, want 0 and 2", core.hits, promHits.Load())
	}
	counter.AssertZero(t, "metrics default transport tripwire")
}

func BenchmarkMetricsTimeSeriesLocal(b *testing.B) {
	const path = metricsTimeSeriesPath + "?metric=queue_depth&window=1h&step=5m"

	b.Run("local-unconfigured", func(b *testing.B) {
		library := metricsParityMux(b, nil)
		srv := NewServer("http://core.invalid", skeletonTestKey).
			WithMetricsCompute(true).WithMetricsHandler(library).WithMetricsReady(true)
		handler := srv.Handler(DefaultV0Sunset)
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
			if rec.Code != http.StatusOK {
				b.Fatalf("local-unconfigured status = %d, want 200", rec.Code)
			}
		}
	})

	b.Run("local-configured", func(b *testing.B) {
		prom, _ := newMetricsStubPrometheus(b)
		library := metricsParityMux(b, metricsConfiguredSource(b, prom.URL))
		srv := NewServer("http://core.invalid", skeletonTestKey).
			WithMetricsCompute(true).WithMetricsHandler(library).WithMetricsReady(true)
		handler := srv.Handler(DefaultV0Sunset)
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
			if rec.Code != http.StatusOK {
				b.Fatalf("local-configured status = %d, want 200", rec.Code)
			}
		}
	})

	b.Run("relay-configured", func(b *testing.B) {
		prom, _ := newMetricsStubPrometheus(b)
		refMux := metricsParityMux(b, metricsConfiguredSource(b, prom.URL))
		upstream := newLingerServer(b, refMux)
		b.Cleanup(upstream.Close)
		handler := NewServer(upstream.URL, skeletonTestKey).
			WithMetricsCompute(false).Handler(DefaultV0Sunset)
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
			if rec.Code != http.StatusOK {
				b.Fatalf("relay-configured status = %d, want 200", rec.Code)
			}
		}
	})
}
