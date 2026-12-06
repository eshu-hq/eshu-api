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
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
)

// servicesReadPoolCloser is the drain closer name of the services reader
// pool (epic eshu-hq/eshu-api#69, issues #277/#278/#279/#281).
const servicesReadPoolCloser = "services_read_pool"

// servicesProbeRole is the probe log role value of the reader.
const servicesProbeRole = "services reader"

// servicesReader is what one ready reader hands the services mux build:
// the reader pool (CoreServeDeps.DB) and the lane telemetry's Instruments.
type servicesReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// servicesReaderSource returns the reader the services lane serves PG
// legs from, or the missing pieces, or an error that refuses the boot.
type servicesReaderSource func() (*servicesReader, []string, error)

// servicesReaderRuntime builds the services reader once per boot: the
// reader pool, its telemetry, and the boot schema probe.
type servicesReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (servicesread.Report, error)
	open           func(servicesread.Config, servicesread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *servicesReader
	missing []string
	err     error
}

// newServicesReaderRuntime returns a runtime over the production seams.
// It must be built after applyCompareCompute, whose pool it budgets with:
// it opens twenty-third and last among the primary-line consumers, so its
// joint check validates the final full twenty-three-term primary-line sum.
func newServicesReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *servicesReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &servicesReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          servicesread.Probe,
		open:           servicesread.Open,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized servicesReaderSource.
func (rt *servicesReaderRuntime) source() (*servicesReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func compareReaderPerReplicaConns(b *boot) int {
	if b == nil || b.compareReader == nil || b.compareReader.db == nil {
		return 0
	}
	return b.compareReader.db.Stats().MaxOpenConnections
}

// servicesPrimaryLine returns all twenty-three primary-line terms in boot
// open order (the seventeen pre-Wave-2 terms, Wave 2 primary-line pools,
// codeowners reader, compare reader, and this lane's ceiling last): the
// full twenty-three-term sum.
func (rt *servicesReaderRuntime) servicesPrimaryLine(own int) []primaryLineTerm {
	return append(
		wavePrimaryLineTerms(rt.b, "codeowners reader", codeownersReaderPerReplicaConns(rt.b)),
		primaryLineTerm{name: "compare reader", conns: compareReaderPerReplicaConns(rt.b)},
		primaryLineTerm{name: "services reader", conns: own},
	)
}

// build runs the services reader boot steps in order:
//  1. Load servicesread.Config (invalid refuses boot; unset DSN is a missing piece).
//  2. Validate the full twenty-three-term primary-line budget sum.
//  3. Acquire shared or lane-owned telemetry providers.
//  4. Open the lazily connecting primary-pinned pool with core's bounded connector.
//  5. Probe the role against servicesread.Grants with servicesread.Probe.
func (rt *servicesReaderRuntime) build() (*servicesReader, []string, error) {
	cfg, err := servicesread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + servicesread.DSNEnv + ")"}, nil
	}
	terms := rt.servicesPrimaryLine(cfg.MaxConns())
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
	rt.log.Info("services reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(servicesread.PoolName, servicesread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, servicesread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(servicesReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(servicesread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeServicesRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &servicesReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func probeServicesRole(ctx context.Context, probe func(context.Context, *sql.DB) (servicesread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("services schema probe failed",
			"role", servicesProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", servicesProbeRole, reason)}
	}
	attrs := []any{
		"role", servicesProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == servicesread.VerdictCompatible {
		log.Info("services schema probe passed", attrs...)
		return nil
	}
	log.Warn("services schema probe did not pass; services reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		servicesProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func (rt *servicesReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if tel := existingWaveTelemetry(rt.b); tel != nil {
		return tel, false, nil
	}
	if rt.b != nil && rt.b.codeownersReader != nil && rt.b.codeownersReader.tel != nil {
		return rt.b.codeownersReader.tel, false, nil
	}
	if rt.b != nil && rt.b.compareReader != nil && rt.b.compareReader.tel != nil {
		return rt.b.compareReader.tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

func servicesLaneReader(source servicesReaderSource) (*servicesReader, []string, error) {
	if source == nil {
		return nil, []string{"services reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"services reader (source returned none)"}
	}
	return reader, missing, nil
}
