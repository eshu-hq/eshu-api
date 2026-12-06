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
	"sync"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/entityread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// entityReadPoolCloser is the drain closer name of the entity reader
// pool (epic eshu-hq/eshu-api#69, issues #220 and #408).
const entityReadPoolCloser = "entity_read_pool"

// entityProbeRole is the probe log and budget term name of the reader.
const entityProbeRole = "entity reader"

// entityReader is what one ready reader hands the entities mux build:
// the reader pool (CoreServeDeps.DB) and the lane telemetry's Instruments.
type entityReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// entityReaderSource returns the reader the entities lane serves PG
// legs from, or the missing pieces, or an error that refuses the boot.
type entityReaderSource func() (*entityReader, []string, error)

// entityReaderRuntime builds the entity reader once per boot: the
// primary-line budget validation, shared/owned telemetry, primary-pinned
// pool, and least-privilege schema/function probe.
type entityReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (entityread.Report, error)
	open           func(entityread.Config, entityread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *entityReader
	missing []string
	err     error
}

func newEntityReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *entityReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &entityReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          entityread.Probe,
		open:           entityread.Open,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized entityReaderSource.
func (rt *entityReaderRuntime) source() (*entityReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *entityReaderRuntime) build() (*entityReader, []string, error) {
	cfg, err := entityread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + entityread.DSNEnv + ")"}, nil
	}
	terms := postServicesPrimaryLineTerms(rt.b, entityProbeRole, cfg.MaxConns())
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
	rt.log.Info("entity reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(entityread.PoolName, entityread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, entityread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	if rt.b != nil {
		rt.b.wave5PrimaryPools = append(rt.b.wave5PrimaryPools, primaryLineTerm{name: entityProbeRole, conns: cfg.MaxConns()})
		rt.b.opened(entityReadPoolCloser, func(context.Context) { _ = db.Close() })
	}
	if err := tel.providers.RegisterDBStats(entityread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	if missing := probeEntityRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &entityReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func probeEntityRole(ctx context.Context, probe func(context.Context, *sql.DB) (entityread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("entity schema probe failed",
			"role", entityProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", entityProbeRole, reason)}
	}
	attrs := []any{
		"role", entityProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == entityread.VerdictCompatible {
		log.Info("entity schema probe passed", attrs...)
		return nil
	}
	log.Warn("entity schema probe did not pass; entity reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		entityProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func (rt *entityReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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

func entitiesLaneReader(source entityReaderSource) (*entityReader, []string, error) {
	if source == nil {
		return nil, []string{"entity reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"entity reader (source returned none)"}
	}
	return reader, missing, nil
}
