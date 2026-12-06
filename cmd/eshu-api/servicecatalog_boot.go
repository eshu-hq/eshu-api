// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/servicecatalogread"
)

const (
	serviceCatalogReadPoolCloser = "service_catalog_read_pool"
	serviceCatalogProbeRole      = "service-catalog reader"
)

type serviceCatalogReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

type serviceCatalogReaderSource func() (*serviceCatalogReader, []string, error)

type serviceCatalogMuxBuilder func(*coreserve.ScopedTokenAuth, func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error)

type serviceCatalogReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (servicecatalogread.Report, error)
	open           func(servicecatalogread.Config, servicecatalogread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *serviceCatalogReader
	missing []string
	err     error
}

func newServiceCatalogReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *serviceCatalogReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &serviceCatalogReaderRuntime{
		b:              b,
		srv:            srv,
		getenv:         getenv,
		log:            log,
		probe:          servicecatalogread.Probe,
		open:           servicecatalogread.Open,
		buildTelemetry: telemetryBuilder,
	}
}

func (rt *serviceCatalogReaderRuntime) source() (*serviceCatalogReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *serviceCatalogReaderRuntime) build() (*serviceCatalogReader, []string, error) {
	cfg, err := servicecatalogread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + servicecatalogread.DSNEnv + ")"}, nil
	}
	terms := rt.serviceCatalogPrimaryLine(cfg.MaxConns())
	total, summary := sumPrimaryLineTerms(terms)
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return nil, nil, fmt.Errorf("primary-line pool budget (%s per replica, share %d): %w",
			summary, poolbudget.PrimaryPerReplicaShare(), err)
	}
	rt.log.Info("service-catalog reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := reuseOrBuildLaneTelemetry(rt.b, nil, rt.getenv, rt.log, rt.buildTelemetry)
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(servicecatalogread.PoolName, servicecatalogread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, servicecatalogread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(serviceCatalogReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(servicecatalogread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeServiceCatalogRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &serviceCatalogReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *serviceCatalogReaderRuntime) serviceCatalogPrimaryLine(own int) []primaryLineTerm {
	admin := 0
	if m := rt.b.adminMutation; m != nil {
		admin = m.perReplicaConns
	}
	return []primaryLineTerm{
		{"auth", authPerReplicaConns(rt.b.authPools)},
		{"adminwrite", admin},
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
		{"search reader", searchReaderPerReplicaConns(rt.b)},
		{"work-item evidence reader", workItemReaderPerReplicaConns(rt.b)},
		{"service-catalog reader", own},
	}
}

func serviceCatalogReaderPerReplicaConns(b *boot) int {
	if b == nil || b.serviceCatalogReader == nil {
		return 0
	}
	b.serviceCatalogReader.mu.Lock()
	db := b.serviceCatalogReader.db
	if db == nil && b.serviceCatalogReader.reader != nil {
		db = b.serviceCatalogReader.reader.DB
	}
	b.serviceCatalogReader.mu.Unlock()
	if db == nil {
		return 0
	}
	return db.Stats().MaxOpenConnections
}

func probeServiceCatalogRole(ctx context.Context, probe func(context.Context, *sql.DB) (servicecatalogread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("service-catalog schema probe failed",
			"role", serviceCatalogProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", serviceCatalogProbeRole, reason)}
	}
	attrs := []any{
		"role", serviceCatalogProbeRole,
		"verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == servicecatalogread.VerdictCompatible {
		log.Info("service-catalog schema probe passed", attrs...)
		return nil
	}
	log.Warn("service-catalog schema probe did not pass; service-catalog reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		serviceCatalogProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func serviceCatalogLaneReader(source serviceCatalogReaderSource) (*serviceCatalogReader, []string, error) {
	if source == nil {
		return nil, []string{"service-catalog reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"service-catalog reader (source returned none)"}
	}
	return reader, missing, nil
}

func applyServiceCatalogCompute(srv *api.Server, getenv func(string) string, apiKey string, source serviceCatalogReaderSource, chains *supplyChainChainSource, buildMux serviceCatalogMuxBuilder, log *slog.Logger) error {
	if !api.ServiceCatalogComputeEnabled(getenv) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !contentQueryProfileValid(getenv(contentQueryProfileEnv)) {
		return fmt.Errorf("%s: unsupported %s (want empty or %q)", api.ServiceCatalogComputeEnvVar, contentQueryProfileEnv, contentQueryProfile)
	}
	srv.WithServiceCatalogCompute(true)
	if !laneEnforcementConfigured(chains.unifiedAuth(), apiKey) {
		log.Error("service-catalog compute is on but there is no shared key; nothing opens and the route answers 401",
			"flag", api.ServiceCatalogComputeEnvVar,
			"missing", "enforcement source (shared key)")
		return nil
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, api.ServiceCatalogComputeEnvVar)
	if err != nil {
		return err
	}
	if scoped == nil || !scoped.EnforcementConfigured {
		log.Error("service-catalog compute is on without auth enforcement; flipped ON route answers the local 503",
			"flag", api.ServiceCatalogComputeEnvVar)
		return nil
	}
	reader, missing, err := serviceCatalogLaneReader(source)
	if err != nil {
		return err
	}
	if len(missing) > 0 || reader == nil {
		log.Error("service-catalog compute is on but the service-catalog reader is unconfigured; flipped ON route answers the local 503",
			"missing", missing)
		return nil
	}
	if buildMux == nil {
		return errors.New("service-catalog compute: mux builder is nil")
	}
	handler, err := buildMux(scoped, getenv, apiKey, reader.DB, reader.Instruments, log, api.ServiceCatalogComputeEnvVar)
	if err != nil {
		return err
	}
	srv.WithServiceCatalogHandler(handler).WithServiceCatalogDBReady(true)
	log.Info("service-catalog compute wired", "route", "GET /api/v0/service-catalog/correlations")
	return nil
}

func buildServiceCatalogMuxForFlag(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildServiceCatalogMuxForFlagUnified(nil, scoped, getenv, apiKey, db, instruments, log, flag)
}

func serviceCatalogMuxWithUnified(unified *unifiedAuthBoot) func(*coreserve.ScopedTokenAuth, func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error) {
	return func(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
		return buildServiceCatalogMuxForFlagUnified(unified, scoped, getenv, apiKey, db, instruments, log, flag)
	}
}

func buildServiceCatalogMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, _ *slog.Logger, flag string) (http.Handler, error) {
	if db == nil {
		return nil, fmt.Errorf("%s: service-catalog reader pool is nil", flag)
	}
	if scoped == nil {
		return nil, fmt.Errorf("%s: scoped-token chain is nil", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Profile:                   contentQueryProfile,
		APIKey:                    apiKey,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, scoped.EnforcementConfigured),
		ScopedTokenResolver:       scoped.Resolver,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Getenv:                    func(string) string { return "" },
	})
	if err != nil {
		return nil, fmt.Errorf("%s: coreserve mux: %w", flag, err)
	}
	return mux, nil
}
