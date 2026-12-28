// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/eshu-hq/eshu-api/internal/auth"
	"github.com/eshu-hq/eshu-api/internal/auth/declarative"
	"github.com/eshu-hq/eshu-api/internal/bootstrapauth"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/secretcrypto"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"
)

// TestApplyAuthLifecycleZeroDSNSkips pins the ruling's zero-DSN posture:
// with no cohesive pools, or with pools that never opened an auth writer,
// the lifecycle skips without error so the fail-closed 503 boot survives.
func TestApplyAuthLifecycleZeroDSNSkips(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.DiscardHandler)
	getenv := func(string) string { return "" }
	if err := applyAuthLifecycle(nil, getenv, log); err != nil {
		t.Fatalf("nil boot = %v, want nil", err)
	}
	if err := applyAuthLifecycle(&boot{}, getenv, log); err != nil {
		t.Fatalf("no pools = %v, want nil", err)
	}
	b := &boot{pgPools: &pgPoolsBoot{}}
	if err := applyAuthLifecycle(b, getenv, log); err != nil {
		t.Fatalf("no auth writer = %v, want nil", err)
	}
	if len(b.pools) != 0 {
		t.Fatalf("skipped lifecycle registered closers: %v", b.pools)
	}
}

// stageReadyAuthLifecycle builds a boot whose auth writer pool reads ready
// over the never-dialing test connector.
func stageReadyAuthLifecycle(t *testing.T, tel *telemetry) (*boot, *sql.DB) {
	t.Helper()
	authDB := sql.OpenDB(refuseConnect{})
	authDB.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = authDB.Close() })
	return &boot{pgPools: &pgPoolsBoot{authDB: authDB, authReady: true, tel: tel}}, authDB
}

// TestApplyAuthLifecycleSeedsAndSkipsWorkerWhenDisabled pins the ordered
// happy path: seed runs once over the ready auth writer, and with the
// refresh worker disabled no closer is registered.
func TestApplyAuthLifecycleSeedsAndSkipsWorkerWhenDisabled(t *testing.T) {
	seeds := 0
	origSeed := authLifecycleSeed
	authLifecycleSeed = func(context.Context, db.ExecQueryer, func(string) string, *localtelemetry.Instruments, *slog.Logger, bootstrapauth.GovernanceAuditAppender) error {
		seeds++
		return nil
	}
	t.Cleanup(func() { authLifecycleSeed = origSeed })

	b, _ := stageReadyAuthLifecycle(t, nil)
	getenv := func(string) string { return "" }
	if err := applyAuthLifecycle(b, getenv, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("applyAuthLifecycle = %v, want nil", err)
	}
	if seeds != 1 {
		t.Fatalf("seed calls = %d, want 1", seeds)
	}
	for _, c := range b.pools {
		if c.name == authLifecycleCloser {
			t.Fatal("disabled refresh worker registered a closer")
		}
	}
}

// TestApplyAuthLifecycleSeedFailureRefusesBoot pins fail-closed startup: a
// seed error over a ready auth writer refuses the boot with the stage
// named, as core-api did.
func TestApplyAuthLifecycleSeedFailureRefusesBoot(t *testing.T) {
	origSeed := authLifecycleSeed
	authLifecycleSeed = func(context.Context, db.ExecQueryer, func(string) string, *localtelemetry.Instruments, *slog.Logger, bootstrapauth.GovernanceAuditAppender) error {
		return errors.New("seed refused")
	}
	t.Cleanup(func() { authLifecycleSeed = origSeed })

	b, _ := stageReadyAuthLifecycle(t, nil)
	getenv := func(string) string { return "" }
	err := applyAuthLifecycle(b, getenv, slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), "seed initial admin") {
		t.Fatalf("applyAuthLifecycle = %v, want seed initial admin refusal", err)
	}
}

// TestApplyAuthLifecycleWorkerStartsAndDrainStopsIt pins the worker
// lifecycle: with the refresh gate on, the boot registers the
// auth_lifecycle closer, and closing it returns (the worker goroutine
// exited) instead of hanging until the bound.
func TestApplyAuthLifecycleWorkerStartsAndDrainStopsIt(t *testing.T) {
	seeds := 0
	origSeed := authLifecycleSeed
	authLifecycleSeed = func(context.Context, db.ExecQueryer, func(string) string, *localtelemetry.Instruments, *slog.Logger, bootstrapauth.GovernanceAuditAppender) error {
		seeds++
		return nil
	}
	t.Cleanup(func() { authLifecycleSeed = origSeed })

	b, _ := stageReadyAuthLifecycle(t, nil)
	getenv := func(key string) string {
		if key == "ESHU_AUTH_OIDC_SESSION_REFRESH_ENABLED" {
			return "true"
		}
		if key == "ESHU_AUTH_OIDC_SESSION_REFRESH_INTERVAL" {
			return "1h"
		}
		return ""
	}
	if err := applyAuthLifecycle(b, getenv, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("applyAuthLifecycle = %v, want nil", err)
	}
	if seeds != 1 {
		t.Fatalf("seed calls = %d, want 1", seeds)
	}
	var closer *poolCloser
	for i := range b.pools {
		if b.pools[i].name == authLifecycleCloser {
			closer = &b.pools[i]
		}
	}
	if closer == nil {
		t.Fatal("enabled refresh worker registered no auth_lifecycle closer")
	}
	// The closer must be first (reverse open order): the worker stops
	// before any pool it queries.
	if b.pools[0].name != authLifecycleCloser {
		t.Fatalf("first closer = %q, want %q", b.pools[0].name, authLifecycleCloser)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		closer.close(context.Background())
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("auth_lifecycle closer did not stop the refresh worker")
	}
}

// TestReconcileDeclarativeProvidersUnsetIsNoOp proves the wiring guard:
// with the declarative env unset the helper returns before touching the
// store or the keyring, so a deployment that never opted in keeps its
// local-user behavior even with a malformed DEK present.
func TestReconcileDeclarativeProvidersUnsetIsNoOp(t *testing.T) {
	t.Parallel()
	getenv := func(name string) string {
		if name == "ESHU_AUTH_SECRET_ENC_KEY" {
			return "not-a-valid-key"
		}
		return ""
	}
	if err := reconcileDeclarativeProviders(context.Background(), nil, getenv, nil, nil); err != nil {
		t.Fatalf("reconcileDeclarativeProviders with env unset = %v, want nil", err)
	}
}

// TestReconcileDeclarativeProvidersMissingKeyringFailsClosed proves a
// configured file with an enabled provider and no DEK fails startup
// through the reconciler's sentinel. It needs no database: the keyring
// gate runs before any store call.
func TestReconcileDeclarativeProvidersMissingKeyringFailsClosed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "secret")
	if err := os.WriteFile(secretPath, []byte("gh-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(dir, "providers.json")
	body := `{"providers": [{
		"provider_config_id": "pc_github_main",
		"provider_kind": "github",
		"client_id": "Iv1.example",
		"client_secret_file": "` + secretPath + `",
		"allowed_orgs": ["example-org"]
	}]}`
	if err := os.WriteFile(filePath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	getenv := func(name string) string {
		if name == declarative.FileEnv {
			return filePath
		}
		return ""
	}
	err := reconcileDeclarativeProviders(context.Background(), nil, getenv, nil, nil)
	if !errors.Is(err, declarative.ErrKeyringRequired) {
		t.Fatalf("error = %v, want declarative.ErrKeyringRequired", err)
	}
	if !errors.Is(err, secretcrypto.ErrKeyNotConfigured) {
		t.Fatalf("error = %v, want wrapped secretcrypto.ErrKeyNotConfigured", err)
	}
}

// TestAuthLifecycleMetricsReachScrape is the ruling's acceptance gate: the
// bootstrap seed counters and the OIDC refresh worker counters must be
// registered and emitted on the /metrics registry (the same WriteMetrics
// the boot appends to GET /metrics) after one observation each.
func TestAuthLifecycleMetricsReachScrape(t *testing.T) {
	prevMeter := otel.GetMeterProvider()
	t.Cleanup(func() { otel.SetMeterProvider(prevMeter) })
	restoreOtelGlobal(t)

	log := slog.New(slog.DiscardHandler)
	tel, err := buildTelemetry(func(string) string { return "" }, log)
	if err != nil {
		t.Fatalf("buildTelemetry = %v", err)
	}
	t.Cleanup(func() { tel.shutdown(context.Background()) })
	tel.installGlobals()

	ctx := context.Background()
	inst := tel.instruments
	inst.AuthBootstrapSeedTotal.Add(ctx, 1, metric.WithAttributes(
		attribute.String(localtelemetry.MetricDimensionOutcome, "generated")))
	inst.AuthBootstrapCredentialGeneratedTotal.Add(ctx, 1, metric.WithAttributes(
		attribute.String(localtelemetry.MetricDimensionResult, "generated")))
	inst.AuthSecretSealTotal.Add(ctx, 1, metric.WithAttributes(
		attribute.String(localtelemetry.MetricDimensionOperation, "onetime_admin_credential"),
		attribute.String(localtelemetry.MetricDimensionResult, "success")))

	// One refresh pass over the unreachable staged DB still counts a pass
	// on the worker's global-meter counters.
	_, authDB := stageReadyAuthLifecycle(t, tel)
	worker, err := auth.NewOIDCSessionRefreshWorker(func(key string) string {
		if key == "ESHU_AUTH_OIDC_SESSION_REFRESH_ENABLED" {
			return "true"
		}
		if key == "ESHU_AUTH_OIDC_SESSION_REFRESH_INTERVAL" {
			return "1h"
		}
		return ""
	}, authDB, inst, log)
	if err != nil || worker == nil {
		t.Fatalf("NewOIDCSessionRefreshWorker = (%v, %v), want worker", worker, err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	cancel()
	worker.Run(runCtx)

	var body bytes.Buffer
	tel.writeMetrics(&body)
	for _, want := range []string{
		"eshu_dp_auth_bootstrap_seed_total",
		"eshu_dp_auth_bootstrap_credential_generated_total",
		"eshu_dp_auth_secret_seal_total",
		"eshu_auth_oidc_session_refresh_passes_total",
	} {
		if !strings.Contains(body.String(), want) {
			t.Fatalf("/metrics body missing %q:\n%s", want, body.String())
		}
	}
}
