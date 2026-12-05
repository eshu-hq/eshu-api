// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	metricsInstancesEnvVar  = "ESHU_COLLECTOR_INSTANCES_JSON"
	metricsInstanceIDEnvVar = "ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID"
	metricsCanarySecret     = "hunter2-metrics-secret-tok"
)

var errMetricsSeamBoom = errors.New("metrics seam refused")

func metricsCollectorJSON(t *testing.T, targets []map[string]any) string {
	t.Helper()
	raw, err := json.Marshal([]map[string]any{{
		"instance_id": "prometheus-mimir-qa", "collector_kind": "prometheus_mimir",
		"mode": "continuous", "enabled": true,
		"configuration": map[string]any{"targets": targets},
	}})
	if err != nil {
		t.Fatalf("marshal collector instances: %v", err)
	}
	return string(raw)
}

func newFakePrometheusServer(t *testing.T, wantAuth, wantTenant string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/api/v1/query_range") {
			http.NotFound(w, r)
			return
		}
		if (wantAuth != "" && r.Header.Get("Authorization") != wantAuth) ||
			(wantTenant != "" && r.Header.Get("X-Scope-OrgID") != wantTenant) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		now := time.Now().UTC().Truncate(time.Minute)
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"values":[[%d,"2"],[%d,"5"]]}]}}`,
			now.Add(-5*time.Minute).Unix(), now.Unix())
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func newTestMetricsRuntime(t *testing.T, getenv func(string) string, apiKey string) (*metricsReaderRuntime, *boot, *bytes.Buffer) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("http://core.invalid", apiKey)
	b := &boot{api: srv}
	rt := newMetricsReaderRuntime(waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: getenv, APIKey: apiKey, Log: log,
	})
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf
}

func metricsBootReq(target, auth, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

func TestMetricsComputeInitRegistersWaveLane(t *testing.T) {
	if waveLaneWirers[api.WaveLaneMetrics] == nil {
		t.Fatal("init() must register WaveLaneMetrics wirer")
	}
}

func TestMetricsComputeBootOffReadsNoCollectorEnv(t *testing.T) {
	var seenCollectorEnv atomic.Bool
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"relayed":true}`)
	}))
	t.Cleanup(core.Close)

	srv := api.NewServer(core.URL, "shared-key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	getenv := func(k string) string {
		if k == metricsInstancesEnvVar || k == metricsInstanceIDEnvVar || k == contentQueryProfileEnv {
			seenCollectorEnv.Store(true)
			return "{invalid-json"
		}
		return ""
	}
	if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: getenv, APIKey: "shared-key", Log: slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF: %v", err)
	}
	if seenCollectorEnv.Load() || len(b.closers()) != 0 {
		t.Fatalf("flag OFF touched env=%v closers=%d, want false/0", seenCollectorEnv.Load(), len(b.closers()))
	}
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, metricsBootReq("/api/v0/metrics/timeseries?metric=queue_depth", "Bearer shared-key", ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
		t.Fatalf("flag OFF = %d %q, want 200 core forward", rec.Code, rec.Body.String())
	}
}

func TestMetricsComputeBootOnUnconfiguredCollectorServesCoreLocally(t *testing.T) {
	core := screamingCore(t)
	t.Cleanup(core.Close)

	log, buf := bootLog()
	srv := api.NewServer(core.URL, "shared-key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: bootEnv(map[string]string{api.MetricsComputeEnvVar: "1"}),
		APIKey: "shared-key", Log: log,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes ON unconfigured: %v", err)
	}
	if len(b.closers()) != 1 || len(b.wavePrimaryPools) != 0 {
		t.Fatalf("closers=%d wavePrimaryPools=%d, want 1 and 0", len(b.closers()), len(b.wavePrimaryPools))
	}
	if !strings.Contains(buf.String(), `"source_configured":false`) {
		t.Fatalf("logs = %s, want source_configured=false", buf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, metricsBootReq("/api/v0/metrics/timeseries?metric=queue_depth", "Bearer shared-key", api.EnvelopeMIME))
	if rec.Code != http.StatusOK {
		t.Fatalf("unconfigured ON status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"points":[]`, `"state":"unavailable"`, `"missing_collector_completion"`, `"level":"fallback"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("unconfigured envelope missing %s: %s", want, rec.Body.String())
		}
	}

	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, metricsBootReq("/api/v0/metrics/timeseries", "Bearer shared-key", ""))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("missing metric status = %d, want 400", badRec.Code)
	}
	noAuthRec := httptest.NewRecorder()
	h.ServeHTTP(noAuthRec, metricsBootReq("/api/v0/metrics/timeseries?metric=queue_depth", "", ""))
	if noAuthRec.Code != http.StatusUnauthorized {
		t.Fatalf("keyless status = %d, want 401", noAuthRec.Code)
	}
}

func TestMetricsComputeBootOnConfiguredPrometheusAndRedirectRefusal(t *testing.T) {
	t.Run("configured Prometheus serves real samples with core down", func(t *testing.T) {
		prom, promHits := newFakePrometheusServer(t, "Bearer "+metricsCanarySecret, "tenant-qa")
		rawJSON := metricsCollectorJSON(t, []map[string]any{{
			"provider": "mimir", "base_url": prom.URL, "path_prefix": "/prometheus",
			"token_env": "TEST_PROM_TOKEN", "tenant_id_env": "TEST_PROM_TENANT", "enabled": true,
		}})
		env := bootEnv(map[string]string{
			api.MetricsComputeEnvVar: "true", metricsInstancesEnvVar: rawJSON,
			"TEST_PROM_TOKEN": metricsCanarySecret, "TEST_PROM_TENANT": "tenant-qa",
		})

		log, buf := bootLog()
		srv := api.NewServer("http://127.0.0.1:1", "shared-key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: env, APIKey: "shared-key", Log: log,
		}); err != nil {
			t.Fatalf("applyWaveComputeLanes ON configured: %v", err)
		}
		if len(b.closers()) != 2 || strings.Contains(buf.String(), metricsCanarySecret) {
			t.Fatalf("closers=%d logs=%s, want 2 closers and no secret leak", len(b.closers()), buf.String())
		}

		h := srv.Handler(api.DefaultV0Sunset)
		for _, target := range []string{
			"/api/v0/metrics/timeseries?metric=queue_depth&window=1h&step=5m",
			"/api/v1/metrics/timeseries?metric=queue_depth&window=1h&step=5m",
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, metricsBootReq(target, "Bearer shared-key", api.EnvelopeMIME))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d, want 200 (body=%s)", target, rec.Code, rec.Body.String())
			}
			for _, want := range []string{`"v":2`, `"v":5`, `"state":"fresh"`} {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("%s body missing %s: %s", target, want, rec.Body.String())
				}
			}
		}
		if promHits.Load() != 2 {
			t.Fatalf("promHits = %d, want 2", promHits.Load())
		}

		slashRec := httptest.NewRecorder()
		h.ServeHTTP(slashRec, metricsBootReq("/api/v0/metrics/timeseries/?metric=queue_depth", "Bearer shared-key", ""))
		if slashRec.Code != http.StatusNotFound || promHits.Load() != 2 {
			t.Fatalf("trailing slash = (%d, promHits=%d), want 404 and 2", slashRec.Code, promHits.Load())
		}
	})

	t.Run("bounded HTTP client refuses redirects and sets strict transport bounds", func(t *testing.T) {
		client, closeIdle := newMetricsHTTPClient()
		t.Cleanup(closeIdle)
		tr, ok := client.Transport.(*http.Transport)
		if !ok || client.Timeout != api.WaveComputeRequestBudget || tr.Proxy != nil ||
			tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion != tls.VersionTLS12 ||
			tr.DialContext == nil || tr.TLSHandshakeTimeout != metricsTLSHandshakeTimeout ||
			tr.ResponseHeaderTimeout != metricsResponseHeaderTimeout {
			t.Fatalf("unexpected client/transport config: timeout=%v transport=%+v", client.Timeout, client.Transport)
		}
		if err := client.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
			t.Fatalf("CheckRedirect = %v, want http.ErrUseLastResponse", err)
		}

		var redirectHits atomic.Int64
		redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			redirectHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(redirectTarget.Close)

		redirectingProm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, redirectTarget.URL+"/steal", http.StatusFound)
		}))
		t.Cleanup(redirectingProm.Close)

		rawJSON := metricsCollectorJSON(t, []map[string]any{{
			"provider": "prometheus", "base_url": redirectingProm.URL, "token_env": "PROM_TOK", "enabled": true,
		}})
		env := bootEnv(map[string]string{
			api.MetricsComputeEnvVar: "1", metricsInstancesEnvVar: rawJSON, "PROM_TOK": metricsCanarySecret,
		})
		srv := api.NewServer("http://127.0.0.1:1", "shared-key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: env, APIKey: "shared-key", Log: slog.New(slog.DiscardHandler),
		}); err != nil {
			t.Fatalf("applyWaveComputeLanes redirect prom: %v", err)
		}

		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, metricsBootReq("/api/v0/metrics/timeseries?metric=queue_depth", "Bearer shared-key", ""))
		if rec.Code != http.StatusInternalServerError || redirectHits.Load() != 0 {
			t.Fatalf("redirect = (%d, hits=%d), want 500 and 0 redirect target hits", rec.Code, redirectHits.Load())
		}
		if strings.Contains(rec.Body.String(), metricsCanarySecret) || strings.Contains(rec.Body.String(), redirectTarget.URL) {
			t.Fatalf("500 response leaked secret or redirect target: %s", rec.Body.String())
		}
	})
}

func TestMetricsComputeBootMissingSharedKeyFailsClosed(t *testing.T) {
	var seenCollector atomic.Bool
	getenv := func(k string) string {
		if k == api.MetricsComputeEnvVar {
			return "1"
		}
		if k == metricsInstancesEnvVar {
			seenCollector.Store(true)
		}
		return ""
	}
	rt, b, _ := newTestMetricsRuntime(t, getenv, "")
	mux, missing, err := rt.wire()
	if err != nil || mux != nil || len(missing) != 1 || missing[0] != "enforcement source (shared key)" {
		t.Fatalf("wire(empty apiKey) = (%v, %v, %v)", mux, missing, err)
	}
	if seenCollector.Load() || len(b.closers()) != 0 {
		t.Fatalf("empty apiKey touched collector=%v closers=%d, want false/0", seenCollector.Load(), len(b.closers()))
	}

	core := screamingCore(t)
	t.Cleanup(core.Close)
	srv := api.NewServer(core.URL, "")
	if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
		Server: srv, Getenv: getenv, APIKey: "", Log: slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes empty apiKey: %v", err)
	}
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, metricsBootReq("/api/v0/metrics/timeseries?metric=queue_depth", "Bearer anything", ""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("empty apiKey request status = %d, want 401", rec.Code)
	}
}

func TestMetricsComputeBootRefusesInvalidConfigWithoutLeakingSecrets(t *testing.T) {
	twoInstances, err := json.Marshal([]map[string]any{
		{"instance_id": "pm-1", "collector_kind": "prometheus_mimir", "enabled": true, "configuration": map[string]any{}},
		{"instance_id": "pm-2", "collector_kind": "prometheus_mimir", "enabled": true, "configuration": map[string]any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	badInnerConfig, err := json.Marshal([]map[string]any{
		{"instance_id": "pm-bad", "collector_kind": "prometheus_mimir", "enabled": true, "configuration": "not-an-object"},
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]struct {
		env     map[string]string
		wantSub string
	}{
		"invalid query profile": {
			map[string]string{contentQueryProfileEnv: "staging"}, contentQueryProfileEnv,
		},
		"malformed collector JSON with secret": {
			map[string]string{metricsInstancesEnvVar: `[{"token":"` + metricsCanarySecret + `"`}, "invalid ESHU_COLLECTOR_INSTANCES_JSON",
		},
		"ambiguous multiple instances": {
			map[string]string{metricsInstancesEnvVar: string(twoInstances)}, metricsInstanceIDEnvVar,
		},
		"requested instance ID not found with secret": {
			map[string]string{metricsInstancesEnvVar: string(twoInstances), metricsInstanceIDEnvVar: metricsCanarySecret}, "not found",
		},
		"invalid inner collector config": {
			map[string]string{metricsInstancesEnvVar: string(badInnerConfig)}, "invalid prometheus/mimir collector configuration",
		},
		"multiple enabled targets": {
			map[string]string{metricsInstancesEnvVar: metricsCollectorJSON(t, []map[string]any{
				{"provider": "prometheus", "base_url": "http://127.0.0.1:9090", "enabled": true},
				{"provider": "mimir", "base_url": "http://127.0.0.1:8080", "enabled": true},
			})}, "multiple enabled prometheus/mimir targets",
		},
		"unsupported provider": {
			map[string]string{metricsInstancesEnvVar: metricsCollectorJSON(t, []map[string]any{
				{"provider": "datadog", "base_url": "http://127.0.0.1:9090", "enabled": true},
			})}, "provider must be prometheus or mimir",
		},
		"unresolved token_env with secret": {
			map[string]string{metricsInstancesEnvVar: metricsCollectorJSON(t, []map[string]any{
				{"provider": "prometheus", "base_url": "http://127.0.0.1:9090", "token_env": metricsCanarySecret, "enabled": true},
			})}, "token_env",
		},
		"unresolved tenant_id_env with secret": {
			map[string]string{metricsInstancesEnvVar: metricsCollectorJSON(t, []map[string]any{
				{"provider": "mimir", "base_url": "http://127.0.0.1:8080", "tenant_id_env": metricsCanarySecret, "enabled": true},
			})}, "tenant_id_env",
		},
		"malformed base_url with embedded password (*url.Error)": {
			map[string]string{metricsInstancesEnvVar: metricsCollectorJSON(t, []map[string]any{
				{"provider": "prometheus", "base_url": "http://admin:" + metricsCanarySecret + "@bad host:9090", "enabled": true},
			})}, "invalid prometheus/mimir target base_url",
		},
		"base_url missing scheme or host": {
			map[string]string{metricsInstancesEnvVar: metricsCollectorJSON(t, []map[string]any{
				{"provider": "prometheus", "base_url": "/relative-only", "enabled": true},
			})}, "must include scheme and host",
		},
		"base_url with embedded credentials": {
			map[string]string{metricsInstancesEnvVar: metricsCollectorJSON(t, []map[string]any{
				{"provider": "prometheus", "base_url": "http://admin:" + metricsCanarySecret + "@127.0.0.1:9090", "enabled": true},
			})}, "must not include credentials",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rt, b, _ := newTestMetricsRuntime(t, bootEnv(tc.env), "shared-key")
			var closed atomic.Bool
			origBuild := rt.buildClient
			rt.buildClient = func() (*http.Client, func()) {
				c, closeFn := origBuild()
				return c, func() {
					closed.Store(true)
					closeFn()
				}
			}
			mux, missing, err := rt.wire()
			if err == nil || mux != nil || len(missing) != 0 {
				t.Fatalf("wire = (%v, %v, %v), want refusal", mux, missing, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) || strings.Contains(err.Error(), metricsCanarySecret) {
				t.Fatalf("err = %q, want %q without canary secret", err.Error(), tc.wantSub)
			}
			if len(b.closers()) != 0 || (name != "invalid query profile" && !closed.Load()) {
				t.Fatalf("closers=%d closed=%v, want 0 and true", len(b.closers()), closed.Load())
			}
		})
	}

	sanitized := sanitizeMetricsSourceError(errors.New("unexpected " + metricsCanarySecret))
	if strings.Contains(sanitized.Error(), metricsCanarySecret) || !strings.Contains(sanitized.Error(), "invalid prometheus/mimir metrics source configuration") {
		t.Fatalf("sanitizeMetricsSourceError(default) = %q", sanitized.Error())
	}
}

func TestMetricsComputeBootTelemetryReuseErrorsAndNilDefaults(t *testing.T) {
	t.Run("reuses earlier telemetry and propagates buildMux error", func(t *testing.T) {
		rt, b, _ := newTestMetricsRuntime(t, bootEnv(nil), "shared-key")
		tel, err := telemetryBuilder(func(string) string { return "" }, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		b.opened(otelProvidersCloser, tel.shutdown)
		b.contentReader = &contentReaderRuntime{tel: tel}
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, errors.New("should reuse earlier telemetry")
		}
		rt.buildMux = func(metricsMuxConfig) (http.Handler, error) { return nil, errMetricsSeamBoom }
		if _, _, err := rt.wire(); !errors.Is(err, errMetricsSeamBoom) || len(b.closers()) != 1 {
			t.Fatalf("err=%v closers=%d, want errMetricsSeamBoom and 1 closer", err, len(b.closers()))
		}
	})

	t.Run("propagates telemetry builder error", func(t *testing.T) {
		rt, _, _ := newTestMetricsRuntime(t, bootEnv(nil), "shared-key")
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errMetricsSeamBoom }
		if _, _, err := rt.wire(); !errors.Is(err, errMetricsSeamBoom) {
			t.Fatalf("err = %v, want %v", err, errMetricsSeamBoom)
		}
	})

	t.Run("nil deps default cleanly", func(t *testing.T) {
		rt := newMetricsReaderRuntime(waveLaneBootDeps{APIKey: "shared-key"})
		rt.getenv = bootEnv(nil)
		rt.newSource = func(func(string) string, *http.Client) (coreserve.MetricsTimeSeriesSource, error) { return nil, nil }
		t.Cleanup(func() { closePools(rt.b.closers(), poolCloseTimeout, nil) })
		if mux, missing, err := rt.wire(); err != nil || len(missing) != 0 || mux == nil {
			t.Fatalf("wire(nil defaults) = (%v, %v, %v), want wired mux", mux, missing, err)
		}
	})
}
