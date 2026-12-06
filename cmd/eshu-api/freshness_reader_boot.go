// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/freshnessread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const (
	freshnessReadPoolCloser = "freshness_read_pool"
	freshnessProbeRole      = "freshness reader"
)

type freshnessReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

type freshnessReaderSource func() (*freshnessReader, []string, error)

type freshnessReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (freshnessread.Report, error)
	open           func(freshnessread.Config, freshnessread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *freshnessReader
	missing []string
	err     error
}

func newFreshnessReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *freshnessReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &freshnessReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          freshnessread.Probe,
		open:           freshnessread.Open,
		buildTelemetry: telemetryBuilder,
	}
}

func (rt *freshnessReaderRuntime) source() (*freshnessReader, []string, error) {
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *freshnessReaderRuntime) build() (*freshnessReader, []string, error) {
	cfg, err := freshnessread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + freshnessread.DSNEnv + ")"}, nil
	}
	terms := postServicesPrimaryLineTerms(rt.b, freshnessProbeRole, cfg.MaxConns())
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
	rt.log.Info("freshness reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())

	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(freshnessread.PoolName, freshnessread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, freshnessread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	if rt.b != nil {
		rt.b.opened(freshnessReadPoolCloser, func(context.Context) { _ = db.Close() })
		rt.b.wave5PrimaryPools = append(rt.b.wave5PrimaryPools, primaryLineTerm{
			name:  freshnessProbeRole,
			conns: cfg.MaxConns(),
		})
	}
	if err := tel.providers.RegisterDBStats(freshnessread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned && rt.srv != nil {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeFreshnessRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &freshnessReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func probeFreshnessRole(ctx context.Context, probe func(context.Context, *sql.DB) (freshnessread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("freshness schema probe failed",
			"role", freshnessProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", freshnessProbeRole, reason)}
	}
	attrs := []any{
		"role", freshnessProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == freshnessread.VerdictCompatible {
		log.Info("freshness schema probe passed", attrs...)
		return nil
	}
	log.Warn("freshness schema probe did not pass; freshness routes left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		freshnessProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func (rt *freshnessReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if tel := existingPostServicesTelemetry(rt.b); tel != nil {
		return tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	if rt.b != nil {
		rt.b.opened(otelProvidersCloser, tel.shutdown)
		rt.b.wave5Telemetry = tel
	}
	return tel, true, nil
}

func freshnessLaneReader(source freshnessReaderSource) (*freshnessReader, []string, error) {
	if source == nil {
		return nil, []string{"freshness reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"freshness reader (source returned none)"}
	}
	return reader, missing, nil
}
