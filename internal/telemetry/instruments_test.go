// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestNewInstrumentsRegistersAllAndRecordsToPrometheus(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	b, err := NewBootstrap("eshu-api")
	if err != nil {
		t.Fatal(err)
	}
	providers, err := NewProviders(ctx, b, WithGetenv(func(string) string { return "" }))
	if err != nil {
		t.Fatalf("NewProviders: %v", err)
	}
	defer func() {
		if err := providers.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
	}()

	meter := providers.MeterProvider.Meter(DefaultSignalName)
	inst, err := NewInstruments(meter)
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}
	if err := RecordGOMEMLIMIT(meter); err != nil {
		t.Fatalf("RecordGOMEMLIMIT: %v", err)
	}

	// Verify every exported field on Instruments is populated (non-nil).
	v := reflect.ValueOf(inst).Elem()
	for i := range v.NumField() {
		f := v.Field(i)
		if f.IsNil() {
			t.Fatalf("Instruments.%s is nil", v.Type().Field(i).Name)
		}
	}

	// Exercise all recording methods and package helpers.
	inst.RecordAdminReplayLedgerOutcome(ctx, AdminReplayLedgerOperationReplay, AdminReplayLedgerOutcomeClaimed)
	inst.RecordAdminReplayLedgerStrandedInProgress(ctx, 3)
	inst.RecordAdminReplayLedgerStrandedInProgress(ctx, -2)
	inst.RecordEcosystemDependencyGraph(ctx, EcosystemDependencyGraphScopePlatform, EcosystemDependencyGraphOutcomeOK, 25*time.Millisecond)
	inst.RecordEcosystemDependencyGraph(ctx, "unknown-scope", "unknown-outcome", 50*time.Millisecond)
	inst.RecordGoFenceAdvisoryLockWait(ctx, 10*time.Millisecond, true)
	inst.RecordNVDBaselinePaused(ctx, true)
	inst.RecordNVDBaselinePaused(ctx, false)
	inst.RecordNVDBaselineControlTransition(ctx, NVDBaselineControlActionPaused)
	inst.RecordNVDBaselineControlTransition(ctx, "unknown")
	inst.RecordNVDBaselineTripTransition(ctx, NVDBaselineTripClosed)
	inst.RecordNVDBaselineTripTransition(ctx, "unknown")
	inst.RecordQueryReadCacheRequest(ctx, QueryReadCacheFamilySecurity, QueryReadCacheOutcomeHit)
	inst.RecordQueryReadCacheEviction(ctx, QueryReadCacheFamilyStatus, QueryReadCacheEvictionExpired, 2)
	inst.RecordQueryReadCacheEviction(ctx, QueryReadCacheFamilyStatus, QueryReadCacheEvictionExpired, 0)
	inst.RecordQueryReadCacheSize(ctx, 10, 4096)
	inst.RecordQueryReadCacheSize(ctx, -1, -5)
	inst.RecordServiceStorySectionWithheld(ctx, "cloud_resources", "withheld")
	inst.RecordSupplyChainImpactSupportsRead(ctx, SupplyChainImpactSupportsReaderFanoutHolders, SupplyChainImpactSupportsReadServed)
	RecordReducerRequeue(ctx, inst, RequeueReasonAdminReplay, 2)
	RecordReducerRequeue(ctx, inst, RequeueReasonAdminReplay, 0)
	RecordConfigStateDriftRepoReopenOutcome(ctx, inst, ConfigStateDriftRepoReopenOutcomeReopened)
	InvariantReporter(inst)("test_invariant", "ignored", 1)

	// Exercise direct fields across all 5 OTel instrument kinds.
	inst.RelationshipBreakdownInFlight.Add(ctx, 1)
	inst.RelationshipBreakdownQueued.Add(ctx, 1)
	inst.ProjectorDeltaUnionFacts.Record(ctx, 42)
	inst.SupplyChainImpactActiveEvidencePayloadBytes.Record(ctx, 1024)
	inst.Neo4jQueryDuration.Record(ctx, 0.05)

	rec := httptest.NewRecorder()
	providers.PrometheusHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, metricName := range []string{
		"eshu_dp_admin_replay_ledger_outcomes_total",
		"eshu_dp_ecosystem_dependency_graph_duration_seconds",
		"eshu_dp_ecosystem_dependency_graph_errors_total",
		"eshu_dp_go_fence_advisory_lock_wait_seconds",
		"eshu_dp_go_fence_advisory_lock_timeouts_total",
		"eshu_dp_nvd_baseline_paused",
		"eshu_dp_nvd_baseline_control_transitions_total",
		"eshu_dp_nvd_baseline_trip_transitions_total",
		"eshu_dp_query_read_cache_requests_total",
		"eshu_dp_query_read_cache_evictions_total",
		"eshu_dp_query_read_cache_entries",
		"eshu_dp_query_read_cache_bytes",
		"eshu_dp_service_story_section_withheld_total",
		"eshu_dp_supply_chain_impact_supports_reads_total",
		"eshu_dp_reducer_requeue_total",
		"eshu_dp_config_state_drift_repo_reopen_outcomes_total",
		"eshu_dp_runtime_invariant_violations_total",
		"eshu_dp_relationship_breakdown_in_flight",
		"eshu_dp_projector_delta_union_facts",
	} {
		if !strings.Contains(body, metricName) {
			t.Errorf("/metrics output missing %s", metricName)
		}
	}
}

func TestInstrumentsNilReceiverAndZeroStructSafe(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	for _, inst := range []*Instruments{nil, {}} {
		inst.RecordAdminReplayLedgerOutcome(ctx, AdminReplayLedgerOperationReplay, AdminReplayLedgerOutcomeClaimed)
		inst.RecordAdminReplayLedgerStrandedInProgress(ctx, 1)
		inst.RecordEcosystemDependencyGraph(ctx, EcosystemDependencyGraphScopeAll, EcosystemDependencyGraphOutcomeError, time.Second)
		inst.RecordGoFenceAdvisoryLockWait(ctx, time.Second, true)
		inst.RecordNVDBaselinePaused(ctx, true)
		inst.RecordNVDBaselineControlTransition(ctx, NVDBaselineControlActionResumed)
		inst.RecordNVDBaselineTripTransition(ctx, NVDBaselineTripOpened)
		inst.RecordQueryReadCacheRequest(ctx, QueryReadCacheFamilySecurity, QueryReadCacheOutcomeMiss)
		inst.RecordQueryReadCacheEviction(ctx, QueryReadCacheFamilySecurity, QueryReadCacheEvictionPurge, 1)
		inst.RecordQueryReadCacheSize(ctx, 1, 1)
		inst.RecordServiceStorySectionWithheld(ctx, "cloud_resources", "reason")
		inst.RecordSupplyChainImpactSupportsRead(ctx, SupplyChainImpactSupportsReaderFactWriteStop, SupplyChainImpactSupportsReadNotReady)
		RecordReducerRequeue(ctx, inst, RequeueReasonAdminReopen, 1)
		RecordConfigStateDriftRepoReopenOutcome(ctx, inst, ConfigStateDriftRepoReopenOutcomeError)
		RecordInvariantViolation(ctx, inst, "inv")
		InvariantReporter(inst)("inv")
	}
}

func TestNewInstrumentsManualReaderLabelValues(t *testing.T) {
	t.Parallel()

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	inst, err := NewInstruments(mp.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	inst.RecordQueryReadCacheRequest(ctx, QueryReadCacheFamilySupplyChain, QueryReadCacheOutcomeCoalesced)
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatal(err)
	}
	if len(rm.ScopeMetrics) == 0 || len(rm.ScopeMetrics[0].Metrics) == 0 {
		t.Fatal("expected collected metrics from ManualReader")
	}
}

type failingMeter struct {
	metric.Meter
	failKind string
	err      error
}

func (m failingMeter) Int64Counter(name string, opts ...metric.Int64CounterOption) (metric.Int64Counter, error) {
	if m.failKind == "counter" {
		return nil, m.err
	}
	return m.Meter.Int64Counter(name, opts...)
}

func (m failingMeter) Int64Gauge(name string, opts ...metric.Int64GaugeOption) (metric.Int64Gauge, error) {
	if m.failKind == "gauge" {
		return nil, m.err
	}
	return m.Meter.Int64Gauge(name, opts...)
}

func (m failingMeter) Int64UpDownCounter(name string, opts ...metric.Int64UpDownCounterOption) (metric.Int64UpDownCounter, error) {
	if m.failKind == "updown" {
		return nil, m.err
	}
	return m.Meter.Int64UpDownCounter(name, opts...)
}

func (m failingMeter) Float64Histogram(name string, opts ...metric.Float64HistogramOption) (metric.Float64Histogram, error) {
	if m.failKind == "f64hist" {
		return nil, m.err
	}
	return m.Meter.Float64Histogram(name, opts...)
}

func (m failingMeter) Int64Histogram(name string, opts ...metric.Int64HistogramOption) (metric.Int64Histogram, error) {
	if m.failKind == "i64hist" {
		return nil, m.err
	}
	return m.Meter.Int64Histogram(name, opts...)
}

func (m failingMeter) Int64ObservableGauge(name string, opts ...metric.Int64ObservableGaugeOption) (metric.Int64ObservableGauge, error) {
	if m.failKind == "obs" {
		return nil, m.err
	}
	return m.Meter.Int64ObservableGauge(name, opts...)
}

func TestNewInstrumentsErrors(t *testing.T) {
	t.Parallel()

	if _, err := NewInstruments(nil); err == nil {
		t.Fatal("expected error for nil meter")
	}
	boom := errors.New("register boom")
	base := noop.NewMeterProvider().Meter("test")
	for _, kind := range []string{"counter", "gauge", "updown", "f64hist", "i64hist"} {
		_, err := NewInstruments(failingMeter{Meter: base, failKind: kind, err: boom})
		if !errors.Is(err, boom) {
			t.Errorf("failKind=%s: err = %v, want %v", kind, err, boom)
		}
	}
	if err := RecordGOMEMLIMIT(nil); err != nil {
		t.Fatalf("expected nil no-op for nil meter in RecordGOMEMLIMIT, got %v", err)
	}
	if err := RecordGOMEMLIMIT(failingMeter{Meter: base, failKind: "obs", err: boom}); !errors.Is(err, boom) {
		t.Errorf("RecordGOMEMLIMIT failKind=obs: err = %v, want %v", err, boom)
	}
}
