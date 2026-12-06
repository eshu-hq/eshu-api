// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// Metrics time-series boot (epic #69, issue #245, GET /api/v0/metrics/timeseries;
// census docs/decisions/metrics-census.md).
//
// Zero PostgreSQL pools, zero Neo4j drivers, zero poolbudget impact:
//   - Flag OFF (default): applyWaveComputeLanes never calls wireMetricsCompute,
//     reads no collector/metrics env vars, builds no client or mux, and keeps
//     byte-for-byte W8a core forward.
//   - Flag ON: validates ESHU_QUERY_PROFILE ("production" only) and shared-key
//     enforcement source, builds a bounded non-redirect HTTP client, resolves
//     the Prometheus/Mimir target via
//     coreserve.NewPrometheusMetricsTimeSeriesSourceFromEnvWithClient, and
//     mounts coreserve.NewCoreServeMux (DB: nil, Graph: nil, Metrics: src).
//     - Malformed/ambiguous collector config refuses boot without echoing
//       secrets, tokens, or URL credentials.
//     - Absent collector config ((nil, nil), matching live QA eshu-core) still
//       mounts coreserve.NewCoreServeMux with Metrics: nil so the route answers
//       core's exact unconfigured response locally with zero core-origin calls.

func init() {
	registerWaveLaneWirer(api.WaveLaneMetrics, wireMetricsCompute)
}

const (
	metricsHTTPClientCloser      = "metrics_http_client"
	metricsQueryProfile          = coreserve.QueryProfile("production")
	metricsDialTimeout           = 5 * time.Second
	metricsDialKeepAlive         = 30 * time.Second
	metricsTLSHandshakeTimeout   = 5 * time.Second
	metricsResponseHeaderTimeout = 10 * time.Second
	metricsExpectContinueTimeout = 1 * time.Second
	metricsIdleConnTimeout       = 60 * time.Second
	metricsMaxIdleConns          = 16
	metricsMaxIdleConnsPerHost   = 8
)

type metricsMuxConfig struct {
	unified     *unifiedAuthBoot
	getenv      func(string) string
	apiKey      string
	source      coreserve.MetricsTimeSeriesSource
	instruments *coreserve.Instruments
	log         *slog.Logger
}

type metricsReaderRuntime struct {
	b              *boot
	srv            *api.Server
	unified        *unifiedAuthBoot
	getenv         func(string) string
	apiKey         string
	log            *slog.Logger
	buildClient    func() (*http.Client, func())
	newSource      func(func(string) string, *http.Client) (coreserve.MetricsTimeSeriesSource, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)
	buildMux       func(metricsMuxConfig) (http.Handler, error)
}

func newMetricsReaderRuntime(deps waveLaneBootDeps) *metricsReaderRuntime {
	getenv := deps.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	b := deps.Boot
	if b == nil {
		b = &boot{api: deps.Server}
	}
	return &metricsReaderRuntime{
		b:              b,
		srv:            deps.Server,
		unified:        deps.unifiedAuth(),
		getenv:         getenv,
		apiKey:         deps.APIKey,
		log:            log,
		buildClient:    newMetricsHTTPClient,
		newSource:      coreserve.NewPrometheusMetricsTimeSeriesSourceFromEnvWithClient,
		buildTelemetry: telemetryBuilder,
		buildMux:       buildMetricsMux,
	}
}

// wireMetricsCompute wires GET /api/v0/metrics/timeseries (and its /api/v1
// alias) when ESHU_API_METRICS_COMPUTE is on. Invoked only when the flag is
// enabled, so flag-OFF leaves collector env vars unread and builds nothing.
func wireMetricsCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return newMetricsReaderRuntime(deps).wire()
}

func (rt *metricsReaderRuntime) wire() (http.Handler, []string, error) {
	if profile := rt.getenv(contentQueryProfileEnv); !contentQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("metrics compute: %s=%q in eshu-api's environment; the metrics lane answers as the %s profile only (unset it or set %s)",
			contentQueryProfileEnv, profile, metricsQueryProfile, metricsQueryProfile)
	}
	if !laneEnforcementConfigured(rt.unified, rt.apiKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}

	client, closeIdle := rt.buildClient()
	src, err := rt.newSource(rt.getenv, client)
	if err != nil {
		if closeIdle != nil {
			closeIdle()
		}
		return nil, nil, sanitizeMetricsSourceError(err)
	}
	if src != nil {
		if closeIdle != nil {
			rt.b.opened(metricsHTTPClientCloser, func(context.Context) { closeIdle() })
		}
	} else if closeIdle != nil {
		closeIdle()
	}

	bootDeps := waveLaneBootDeps{
		Boot:           rt.b,
		Getenv:         rt.getenv,
		Log:            rt.log,
		buildTelemetry: rt.buildTelemetry,
	}
	tel, owned, err := bootDeps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}

	mux, err := rt.buildMux(metricsMuxConfig{
		unified:     rt.unified,
		getenv:      rt.getenv,
		apiKey:      rt.apiKey,
		source:      src,
		instruments: tel.instruments,
		log:         rt.log,
	})
	if err != nil {
		return nil, nil, err
	}
	if owned {
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	rt.log.Info("metrics compute lane configured", "source_configured", src != nil)
	return mux, nil, nil
}

// newMetricsHTTPClient builds a bounded, non-redirect HTTP client for
// Prometheus/Mimir query_range calls: explicit dial/TLS/header timeouts,
// TLS 1.2 minimum, Proxy disabled, and CheckRedirect returning
// http.ErrUseLastResponse so redirects cannot bypass egress boundaries or
// forward bearer/tenant credentials to another host.
func newMetricsHTTPClient() (*http.Client, func()) {
	tr := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   metricsDialTimeout,
			KeepAlive: metricsDialKeepAlive,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          metricsMaxIdleConns,
		MaxIdleConnsPerHost:   metricsMaxIdleConnsPerHost,
		IdleConnTimeout:       metricsIdleConnTimeout,
		TLSHandshakeTimeout:   metricsTLSHandshakeTimeout,
		ResponseHeaderTimeout: metricsResponseHeaderTimeout,
		ExpectContinueTimeout: metricsExpectContinueTimeout,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   api.WaveComputeRequestBudget,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client, tr.CloseIdleConnections
}

func buildMetricsMux(cfg metricsMuxConfig) (http.Handler, error) {
	return newCoreServeMuxWithUnified(cfg.unified, coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		Metrics:                   cfg.source,
		Getenv:                    func(string) string { return "" },
		APIKey:                    cfg.apiKey,
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		AuthEnforcementConfigured: cfg.apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(cfg.getenv, cfg.apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               cfg.instruments,
		Logger:                    cfg.log,
		Profile:                   metricsQueryProfile,
	})
}

// sanitizeMetricsSourceError maps collector-inventory / Prometheus source
// configuration errors to fixed, secret-free messages so raw JSON, URLs with
// embedded credentials (*url.Error), bearer tokens, or misconfigured env field
// values can never leak into boot errors or logs.
func sanitizeMetricsSourceError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return errors.New("invalid prometheus/mimir target base_url")
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "parse ESHU_COLLECTOR_INSTANCES_JSON"):
		return errors.New("invalid ESHU_COLLECTOR_INSTANCES_JSON")
	case strings.Contains(msg, "not found"):
		return errors.New("configured ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID not found")
	case strings.Contains(msg, "multiple prometheus/mimir collector instances"):
		return errors.New("multiple prometheus/mimir collector instances configured; set ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID")
	case strings.Contains(msg, "decode prometheus/mimir collector configuration"):
		return errors.New("invalid prometheus/mimir collector configuration in ESHU_COLLECTOR_INSTANCES_JSON")
	case strings.Contains(msg, "multiple enabled prometheus/mimir targets"):
		return errors.New("multiple enabled prometheus/mimir targets configured")
	case strings.Contains(msg, "provider must be prometheus or mimir"):
		return errors.New("prometheus/mimir target provider must be prometheus or mimir")
	case strings.Contains(msg, "token_env"):
		return errors.New("prometheus/mimir target token_env did not resolve a value")
	case strings.Contains(msg, "tenant_id_env"):
		return errors.New("prometheus/mimir target tenant_id_env did not resolve a value")
	case strings.Contains(msg, "must include scheme and host"):
		return errors.New("prometheus/mimir target base_url must include scheme and host")
	case strings.Contains(msg, "must not include credentials"):
		return errors.New("prometheus/mimir target base_url must not include credentials")
	default:
		return errors.New("invalid prometheus/mimir metrics source configuration")
	}
}
