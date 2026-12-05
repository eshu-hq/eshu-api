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
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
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
	b      *boot
	srv    *api.Server
	getenv func(string) string
	apiKey string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (correlationsread.Report, error)
	open           func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)
	buildMux       correlationsMuxBuilder

	mu      sync.Mutex
	built   bool
	db      *sql.DB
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
	return &correlationsLaneRuntime{
		b:              deps.Boot,
		srv:            deps.Server,
		getenv:         deps.Getenv,
		apiKey:         deps.APIKey,
		log:            log,
		probe:          correlationsread.Probe,
		open:           correlationsread.Open,
		buildTelemetry: telemetryBuilder,
		buildMux:       buildCorrelationsMux,
	}
}

func wireCorrelationsWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return correlationsRuntimeFor(deps).resolve()
}

func (rt *correlationsLaneRuntime) resolve() (http.Handler, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.handler, rt.missing, rt.err = rt.build()
	}
	return rt.handler, rt.missing, rt.err
}

func (rt *correlationsLaneRuntime) build() (http.Handler, []string, error) {
	if rt.apiKey == "" {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	cfg, err := correlationsread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + correlationsread.DSNEnv + ")"}, nil
	}
	terms := rt.primaryLine(cfg.MaxConns())
	total := 0
	parts := make([]string, 0, len(terms))
	for _, term := range terms {
		total = poolbudget.SaturatingAdd(total, term.conns)
		parts = append(parts, fmt.Sprintf("%s %d", term.name, term.conns))
	}
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return nil, nil, fmt.Errorf("primary-line pool budget (%s per replica, share %d): %w",
			strings.Join(parts, " + "), poolbudget.PrimaryPerReplicaShare(), err)
	}
	rt.log.Info("correlations reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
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
	rt.db = db
	if rt.b != nil {
		rt.b.opened(correlationsReadPoolCloser, func(context.Context) { _ = db.Close() })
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

func (rt *correlationsLaneRuntime) primaryLine(own int) []primaryLineTerm {
	if rt.b == nil {
		return []primaryLineTerm{{"correlations reader", own}}
	}
	writers := 0
	if m := rt.b.adminMutation; m != nil {
		writers = m.perReplicaConns
	}
	return []primaryLineTerm{
		{"auth", authPerReplicaConns(rt.b.authPools)},
		{"adminwrite", writers},
		{"delta-union reader", rt.b.deltaUnionPerReplicaConns},
		{"collector-failure reader", collectorReaderPerReplicaConns(rt.b)},
		{"supply-chain reader", supplyChainReaderPerReplicaConns(rt.b)},
		{"supply-chain suppression writer", supplyChainSuppressionWriterPerReplicaConns(rt.b)},
		{"code-flow reader", codeFlowReaderPerReplicaConns(rt.b)},
		{"code-content reader", codeContentReaderPerReplicaConns(rt.b)},
		{"status reader", statusReaderPerReplicaConns(rt.b)},
		{"impact reader", impactReaderPerReplicaConns(rt.b)},
		{"repositories reader", repositoriesReaderPerReplicaConns(rt.b)},
		{"findings reader", findingsReaderPerReplicaConns(rt.b)},
		{"package registry reader", packageRegistryReaderPerReplicaConns(rt.b)},
		{"content reader", contentReaderPerReplicaConns(rt.b)},
		{"correlations reader", own},
	}
}

func contentReaderPerReplicaConns(b *boot) int {
	if b == nil || b.contentReader == nil || b.contentReader.db == nil {
		return 0
	}
	return b.contentReader.db.Stats().MaxOpenConnections
}

func (rt *correlationsLaneRuntime) laneTelemetry() (*telemetry, bool, error) {
	if b := rt.b; b != nil {
		for _, candidate := range []*telemetry{
			bootTelemetryFromAuth(b),
			bootTelemetryFromAdmin(b),
			bootTelemetryFromReaders(b),
		} {
			if candidate != nil {
				return candidate, false, nil
			}
		}
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	if rt.b != nil {
		rt.b.opened(otelProvidersCloser, tel.shutdown)
	}
	return tel, true, nil
}

func bootTelemetryFromAuth(b *boot) *telemetry {
	if b.libraryAuth != nil {
		return b.libraryAuth.telemetry
	}
	return nil
}

func bootTelemetryFromAdmin(b *boot) *telemetry {
	if b.adminMutation != nil {
		return b.adminMutation.tel
	}
	return nil
}

func bootTelemetryFromReaders(b *boot) *telemetry {
	switch {
	case b.collectorFailureReader != nil && b.collectorFailureReader.tel != nil:
		return b.collectorFailureReader.tel
	case b.supplyChainReader != nil && b.supplyChainReader.tel != nil:
		return b.supplyChainReader.tel
	case b.supplyChainSuppressionWriter != nil && b.supplyChainSuppressionWriter.tel != nil:
		return b.supplyChainSuppressionWriter.tel
	case b.codeFlowReader != nil && b.codeFlowReader.tel != nil:
		return b.codeFlowReader.tel
	case b.codeStores != nil && b.codeStores.tel != nil:
		return b.codeStores.tel
	case b.statusReader != nil && b.statusReader.tel != nil:
		return b.statusReader.tel
	case b.impactReader != nil && b.impactReader.tel != nil:
		return b.impactReader.tel
	case b.repositoriesReader != nil && b.repositoriesReader.tel != nil:
		return b.repositoriesReader.tel
	case b.findingsReader != nil && b.findingsReader.tel != nil:
		return b.findingsReader.tel
	case b.packageRegistryReader != nil && b.packageRegistryReader.tel != nil:
		return b.packageRegistryReader.tel
	case b.contentReader != nil && b.contentReader.tel != nil:
		return b.contentReader.tel
	default:
		return nil
	}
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
	mux, err := coreserve.NewCoreServeMux(correlationsMuxDeps(getenv, apiKey, db, instruments, log))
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
