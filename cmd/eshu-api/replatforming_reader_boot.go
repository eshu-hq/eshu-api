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
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/replatformingread"
)

// replatformingReadPoolCloser is the drain closer name of the
// replatforming reader pool (eshu-hq/eshu-api#69 Wave 2B: #256, #435,
// #436, #437).
const (
	replatformingReadPoolCloser = "replatforming_read_pool"
	replatformingProbeRole      = "replatforming reader"
)

type replatformingReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// replatformingReaderSource opens, budgets, registers, and probes the
// dedicated replatforming reader pool at most once per boot.
type replatformingReaderSource func() (*replatformingReader, []string, error)

// replatformingReaderRuntime opens and probes the primary-pinned
// replatforming reader pool at most once per boot when
// ESHU_API_REPLATFORMING_COMPUTE is on. Function fields hold the
// production seams so tests can replace them cleanly.
type replatformingReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	loadConfig     func(func(string) string) (replatformingread.Config, error)
	open           func(replatformingread.Config, replatformingread.OpenOptions) (*sql.DB, error)
	probe          func(context.Context, *sql.DB) (replatformingread.Report, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *replatformingReader
	missing []string
	err     error
}

func newReplatformingReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *replatformingReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &replatformingReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		loadConfig:     replatformingread.LoadConfig,
		open:           replatformingread.Open,
		probe:          replatformingread.Probe,
		buildTelemetry: telemetryBuilder,
	}
}

func (rt *replatformingReaderRuntime) source() (*replatformingReader, []string, error) {
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *replatformingReaderRuntime) build() (*replatformingReader, []string, error) {
	cfg, err := rt.loadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + replatformingread.DSNEnv + ")"}, nil
	}
	terms := postServicesPrimaryLineTerms(rt.b, replatformingProbeRole, cfg.MaxConns())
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
	if rt.b != nil {
		rt.b.wave5PrimaryPools = append(rt.b.wave5PrimaryPools, primaryLineTerm{
			name:  replatformingProbeRole,
			conns: cfg.MaxConns(),
		})
	}
	rt.log.Info("replatforming reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(replatformingread.PoolName, replatformingread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, replatformingread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	if rt.b != nil {
		rt.b.opened(replatformingReadPoolCloser, func(context.Context) { _ = db.Close() })
	}
	if err := tel.providers.RegisterDBStats(replatformingread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	if missing := probeReplatformingRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &replatformingReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *replatformingReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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

func probeReplatformingRole(ctx context.Context, probe func(context.Context, *sql.DB) (replatformingread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("replatforming schema probe failed",
			"role", replatformingProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", replatformingProbeRole, reason)}
	}
	attrs := []any{
		"role", replatformingProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == replatformingread.VerdictCompatible {
		log.Info("replatforming schema probe passed", attrs...)
		return nil
	}
	log.Warn("replatforming schema probe did not pass; replatforming reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		replatformingProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}
