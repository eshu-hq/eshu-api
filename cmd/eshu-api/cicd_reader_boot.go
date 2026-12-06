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
	"github.com/eshu-hq/eshu-api/internal/cicdread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// cicdReadPoolCloser is the drain closer name of the CI/CD reader pool
// (epic eshu-hq/eshu-api#69, issues #199/#200/#201).
const cicdReadPoolCloser = "cicd_read_pool"

// cicdProbeRole is the probe log role value of the reader.
const cicdProbeRole = "cicd reader"

// cicdReader is what one ready reader hands the CI/CD mux build: the
// reader pool (CoreServeDeps.DB) and the lane telemetry's Instruments.
type cicdReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// cicdReaderSource returns the reader the CI/CD lane serves PG reads
// from, or the missing pieces, or an error that refuses the boot.
type cicdReaderSource func() (*cicdReader, []string, error)

// cicdReaderRuntime builds the CI/CD reader once per boot: the reader
// pool, its telemetry, and the boot schema probe.
type cicdReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (cicdread.Report, error)
	open           func(cicdread.Config, cicdread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *cicdReader
	missing []string
	err     error
}

// newCICDReaderRuntime returns a runtime over the production seams. It
// runs inside applyWave5Lanes after servicesReader, validating against
// postServicesPrimaryLineTerms.
func newCICDReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *cicdReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &cicdReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          cicdread.Probe,
		open:           cicdread.Open,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized cicdReaderSource.
func (rt *cicdReaderRuntime) source() (*cicdReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// build runs the CI/CD reader boot steps in order:
//  1. Load cicdread.Config (invalid refuses boot; unset DSN is a missing piece).
//  2. Validate the cumulative primary-line budget via postServicesPrimaryLineTerms.
//  3. Acquire shared or lane-owned telemetry providers via existingPostServicesTelemetry.
//  4. Open the lazily connecting primary-pinned pool with core's bounded connector.
//  5. Record the pool on wave5PrimaryPools and register drain closer + DB stats.
//  6. Probe the role against cicdread.Grants with cicdread.Probe.
func (rt *cicdReaderRuntime) build() (*cicdReader, []string, error) {
	cfg, err := cicdread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + cicdread.DSNEnv + ")"}, nil
	}
	terms := postServicesPrimaryLineTerms(rt.b, cicdProbeRole, cfg.MaxConns())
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
	rt.log.Info("cicd reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	if owned && rt.b != nil {
		rt.b.wave5Telemetry = tel
	}
	countFailure, err := tel.providers.RegisterConnectFailures(cicdread.PoolName, cicdread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, cicdread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	if rt.b != nil {
		rt.b.opened(cicdReadPoolCloser, func(context.Context) { _ = db.Close() })
		rt.b.wave5PrimaryPools = append(rt.b.wave5PrimaryPools, primaryLineTerm{name: cicdProbeRole, conns: cfg.MaxConns()})
	}
	if err := tel.providers.RegisterDBStats(cicdread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeCICDRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &cicdReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func probeCICDRole(ctx context.Context, probe func(context.Context, *sql.DB) (cicdread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("cicd schema probe failed",
			"role", cicdProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", cicdProbeRole, reason)}
	}
	attrs := []any{
		"role", cicdProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == cicdread.VerdictCompatible {
		log.Info("cicd schema probe passed", attrs...)
		return nil
	}
	log.Warn("cicd schema probe did not pass; cicd reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		cicdProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func (rt *cicdReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if tel := existingPostServicesTelemetry(rt.b); tel != nil {
		return tel, false, nil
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

func cicdLaneReader(source cicdReaderSource) (*cicdReader, []string, error) {
	if source == nil {
		return nil, []string{"cicd reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"cicd reader (source returned none)"}
	}
	return reader, missing, nil
}
