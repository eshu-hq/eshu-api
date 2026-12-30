// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package metricsenv

import (
	"testing"
)

// TestResolveConfigDirectPrometheusFallback pins #13600: a deployment
// that wires Prometheus/Mimir directly (no prometheus_mimir collector
// instance in ESHU_COLLECTOR_INSTANCES_JSON) still resolves a metrics
// time-series source from the ESHU_METRICS_PROMETHEUS_* variables.
func TestResolveConfigDirectPrometheusFallback(t *testing.T) {
	t.Parallel()
	got, ok, err := ResolveConfig(envLookup(map[string]string{
		"ESHU_METRICS_PROMETHEUS_BASE_URL":    "http://prometheus:9090/",
		"ESHU_METRICS_PROMETHEUS_PATH_PREFIX": "/prometheus",
		"ESHU_METRICS_PROMETHEUS_TENANT_ID":   "tenant-prod",
		"ESHU_METRICS_PROMETHEUS_TOKEN":       "direct-token",
	}))
	if err != nil {
		t.Fatalf("ResolveConfig error = %v, want nil", err)
	}
	if !ok {
		t.Fatal("ResolveConfig ok = false, want direct fallback config")
	}
	if got.BaseURL != "http://prometheus:9090" || got.PathPrefix != "/prometheus" ||
		got.TenantID != "tenant-prod" || got.Token != "direct-token" {
		t.Fatalf("config = %+v, want the direct env values", got)
	}
}

// TestResolveConfigDirectFallbackOnlyWhenCollectorAbsent pins the
// precedence: an enabled prometheus_mimir collector instance wins over
// the direct variables, and the direct variables apply only when the
// collector inventory carries no usable prometheus_mimir target.
func TestResolveConfigDirectFallbackOnlyWhenCollectorAbsent(t *testing.T) {
	t.Parallel()
	direct := map[string]string{
		"ESHU_METRICS_PROMETHEUS_BASE_URL": "http://direct:9090",
	}
	collectorJSON := `[{
		"instance_id": "prom-1",
		"collector_kind": "prometheus_mimir",
		"mode": "continuous",
		"enabled": true,
		"configuration": {"targets": [{
			"provider": "mimir",
			"base_url": "http://collector:8080",
			"enabled": true
		}]}
	}]`
	withCollector := map[string]string{CollectorInstancesVar: collectorJSON}
	for k, v := range direct {
		withCollector[k] = v
	}
	got, ok, err := ResolveConfig(envLookup(withCollector))
	if err != nil || !ok {
		t.Fatalf("ResolveConfig = ok %v err %v, want collector config", ok, err)
	}
	if got.BaseURL != "http://collector:8080" {
		t.Fatalf("BaseURL = %q, want collector precedence over direct env", got.BaseURL)
	}

	otherKindOnly := `[{
		"instance_id": "loki-1",
		"collector_kind": "loki",
		"mode": "continuous",
		"enabled": true,
		"configuration": {"targets": []}
	}]`
	withOther := map[string]string{CollectorInstancesVar: otherKindOnly}
	for k, v := range direct {
		withOther[k] = v
	}
	got, ok, err = ResolveConfig(envLookup(withOther))
	if err != nil || !ok {
		t.Fatalf("ResolveConfig = ok %v err %v, want direct fallback", ok, err)
	}
	if got.BaseURL != "http://direct:9090" {
		t.Fatalf("BaseURL = %q, want the direct fallback", got.BaseURL)
	}
}

// TestResolveConfigUnconfiguredStaysUnconfigured pins that neither
// source configured keeps the historical (false, nil) answer, and that
// a direct config with a blank base URL does not count as configured.
func TestResolveConfigUnconfiguredStaysUnconfigured(t *testing.T) {
	t.Parallel()
	for name, env := range map[string]map[string]string{
		"nothing set":    {},
		"blank base url": {"ESHU_METRICS_PROMETHEUS_BASE_URL": "  "},
		"token only":     {"ESHU_METRICS_PROMETHEUS_TOKEN": "token-value"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, ok, err := ResolveConfig(envLookup(env))
			if err != nil {
				t.Fatalf("ResolveConfig error = %v, want nil", err)
			}
			if ok {
				t.Fatal("ResolveConfig ok = true, want unconfigured")
			}
		})
	}
}

// TestResolveConfigPinnedDisabledInstanceDoesNotFallBack pins that when
// ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID explicitly pins a disabled
// collector instance, metrics stay unconfigured rather than silently falling
// back to ESHU_METRICS_PROMETHEUS_BASE_URL.
func TestResolveConfigPinnedDisabledInstanceDoesNotFallBack(t *testing.T) {
	t.Parallel()
	_, ok, err := ResolveConfig(envLookup(map[string]string{
		"ESHU_COLLECTOR_INSTANCES_JSON":               `[{"instance_id":"mimir-disabled","collector_kind":"prometheus_mimir","enabled":false,"configuration":{"base_url":"http://mimir:9009"}}]`,
		"ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID": "mimir-disabled",
		"ESHU_METRICS_PROMETHEUS_BASE_URL":            "http://direct:9090",
	}))
	if err != nil {
		t.Fatalf("ResolveConfig error = %v, want nil", err)
	}
	if ok {
		t.Fatal("ResolveConfig ok = true, want false when explicitly pinned collector instance is disabled")
	}

	_, ok, err = ResolveConfig(envLookup(map[string]string{
		"ESHU_COLLECTOR_INSTANCES_JSON":               `[{"instance_id":"mimir-no-targets","collector_kind":"prometheus_mimir","enabled":true,"configuration":{"targets":[{"name":"t1","base_url":"http://mimir:9009","enabled":false}]}}]`,
		"ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID": "mimir-no-targets",
		"ESHU_METRICS_PROMETHEUS_BASE_URL":            "http://direct:9090",
	}))
	if err != nil {
		t.Fatalf("ResolveConfig (pinned disabled targets) error = %v, want nil", err)
	}
	if ok {
		t.Fatal("ResolveConfig ok = true, want false when explicitly pinned collector instance has all targets disabled")
	}
}

// TestNewSourceDirectPrometheusFallback pins that the direct variables
// produce a real source through the boot entry point.
func TestNewSourceDirectPrometheusFallback(t *testing.T) {
	t.Parallel()
	source, err := NewSource(envLookup(map[string]string{
		"ESHU_METRICS_PROMETHEUS_BASE_URL": "http://127.0.0.1:9090",
	}))
	if err != nil {
		t.Fatalf("NewSource error = %v, want nil", err)
	}
	if source == nil {
		t.Fatal("NewSource = nil, want a configured source from direct env")
	}
}
