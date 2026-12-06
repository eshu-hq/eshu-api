// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"
	"weak"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/correlationsread"
)

// correlationsReadPoolCloser is the drain closer name of the shared
// correlations reader pool (epic eshu-hq/eshu-api#69 Wave 2:
// kubernetes #244 and observability #246).
const (
	correlationsReadPoolCloser = "correlations_read_pool"
	correlationsProbeRole      = "correlations reader"
	correlationsQueryProfile   = coreserve.QueryProfile("production")
)

func init() {
	registerWaveLaneWirer(api.WaveLaneKubernetes, wireCorrelationsWaveLane)
	registerWaveLaneWirer(api.WaveLaneObservability, wireCorrelationsWaveLane)
}

type correlationsMuxBuilder func(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error)

// correlationsLaneRuntime opens the shared correlations reader pool,
// probes the role, and builds the coreserve mux at most once per boot.
// Both WaveLaneKubernetes (#244) and WaveLaneObservability (#246) share
// one runtime per *boot so enabling both flags opens one pool and one
// mux while keeping each flag independently toggleable.
type correlationsLaneRuntime struct {
	srv     *api.Server
	unified *unifiedAuthBoot
	getenv  func(string) string
	apiKey  string
	log     *slog.Logger

	probe          func(context.Context, *sql.DB) (correlationsread.Report, error)
	open           func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)
	buildMux       correlationsMuxBuilder

	mu      sync.Mutex
	built   bool
	handler http.Handler
	missing []string
	err     error
}

var (
	correlationsBootMu    sync.Mutex
	correlationsBootCache = map[weak.Pointer[boot]]*correlationsLaneRuntime{}
)

func correlationsRuntimeFor(deps waveLaneBootDeps) *correlationsLaneRuntime {
	if deps.Boot == nil {
		return newCorrelationsLaneRuntime(deps)
	}
	wp := weak.Make(deps.Boot)
	correlationsBootMu.Lock()
	defer correlationsBootMu.Unlock()
	if rt, ok := correlationsBootCache[wp]; ok {
		return rt
	}
	rt := newCorrelationsLaneRuntime(deps)
	correlationsBootCache[wp] = rt
	runtime.AddCleanup(deps.Boot, func(key weak.Pointer[boot]) {
		correlationsBootMu.Lock()
		delete(correlationsBootCache, key)
		correlationsBootMu.Unlock()
	}, wp)
	return rt
}

func newCorrelationsLaneRuntime(deps waveLaneBootDeps) *correlationsLaneRuntime {
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	unified := deps.unifiedAuth()
	builder := correlationsMuxBuilder(buildCorrelationsMux)
	if unified != nil {
		builder = func(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
			return buildCorrelationsMuxWithUnified(unified, getenv, apiKey, db, instruments, log)
		}
	}
	return &correlationsLaneRuntime{
		srv:            deps.Server,
		unified:        unified,
		getenv:         deps.Getenv,
		apiKey:         deps.APIKey,
		log:            log,
		probe:          correlationsread.Probe,
		open:           correlationsread.Open,
		buildTelemetry: telemetryBuilder,
		buildMux:       builder,
	}
}

func wireCorrelationsWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return correlationsRuntimeFor(deps).resolve(deps.Boot)
}

func (rt *correlationsLaneRuntime) resolve(b *boot) (http.Handler, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.handler, rt.missing, rt.err = rt.build(b)
		rt.srv = nil
		rt.getenv = nil
		rt.log = nil
	}
	return rt.handler, rt.missing, rt.err
}

func (rt *correlationsLaneRuntime) build(b *boot) (http.Handler, []string, error) {
	if err := validateProductionQueryProfile(rt.getenv, "correlations compute"); err != nil {
		return nil, nil, err
	}
	if !laneEnforcementConfigured(rt.unified, rt.apiKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	cfg, err := correlationsread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + correlationsread.DSNEnv + ")"}, nil
	}
	bootDeps := waveLaneBootDeps{
		Boot:           b,
		Getenv:         rt.getenv,
		Log:            rt.log,
		buildTelemetry: rt.buildTelemetry,
	}
	total, err := bootDeps.reservePrimaryLinePool(correlationsProbeRole, cfg.MaxConns())
	if err != nil {
		return nil, nil, err
	}
	rt.log.Info("correlations reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", total)
	tel, owned, err := bootDeps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	countFailure, err := tel.providers.RegisterConnectFailures(correlationsread.PoolName, correlationsread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, correlationsread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	if b != nil {
		b.opened(correlationsReadPoolCloser, func(context.Context) { _ = db.Close() })
	}
	if err := tel.providers.RegisterDBStats(correlationsread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	if missing := probeCorrelationsRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	mux, err := rt.buildMux(rt.getenv, rt.apiKey, db, tel.instruments, rt.log)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func probeCorrelationsRole(ctx context.Context, probe func(context.Context, *sql.DB) (correlationsread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("correlations schema probe failed",
			"role", correlationsProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", correlationsProbeRole, reason)}
	}
	attrs := []any{
		"role", correlationsProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == correlationsread.VerdictCompatible {
		log.Info("correlations schema probe passed", attrs...)
		return nil
	}
	log.Warn("correlations schema probe did not pass; correlations reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		correlationsProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func correlationsGateGetenv(string) string { return "" }

func buildCorrelationsMux(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildCorrelationsMuxWithUnified(nil, getenv, apiKey, db, instruments, log)
}

func buildCorrelationsMuxWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, correlationsMuxDeps(getenv, apiKey, db, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("correlations library mux: %w", err)
	}
	return mux, nil
}

func correlationsMuxDeps(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) coreserve.CoreServeDeps {
	return coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    correlationsGateGetenv,
		APIKey:                    apiKey,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   correlationsQueryProfile,
	}
}
