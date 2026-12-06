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
	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// compareReadPoolCloser is the drain closer name of the compare reader
// pool (epic eshu-hq/eshu-api#69, issue #399).
const compareReadPoolCloser = "compare_read_pool"

// compareProbeRole is the probe log role value of the reader.
const compareProbeRole = "compare reader"

// compareReader is what one ready reader hands the compare mux build:
// the reader pool (CoreServeDeps.DB, from which the library builds
// ContentReader) and the lane telemetry's Instruments.
type compareReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// compareReaderSource returns the reader the compare lane serves PG
// legs from, or the missing pieces, or an error that refuses the boot.
type compareReaderSource func() (*compareReader, []string, error)

// compareReaderRuntime builds the compare reader once per boot: the
// reader pool, its telemetry, and the boot schema probe.
type compareReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (compareread.Report, error)
	open           func(compareread.Config, compareread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *compareReader
	missing []string
	err     error
}

// newCompareReaderRuntime returns a runtime over the production seams.
// It must be built after applyWaveComputeLanes and the codeowners
// reader lane, whose pools it budgets with: it opens twenty-second and
// last among the primary-line consumers, so its joint check validates
// the final full twenty-two-term primary-line sum (the content reader's
// fourteen-term check, the semantic search reader's fifteen-term check,
// the work-item evidence reader's sixteen-term check, the
// service-catalog reader's seventeen-term check, the Wave 2 manifest
// reader's eighteen-term check, the Wave 2 correlations reader's
// nineteen-term check, the Wave 2 incident reader's twenty-term check,
// and the codeowners reader's twenty-one-term check are prefixes).
func newCompareReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *compareReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &compareReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          compareread.Probe,
		open:           compareread.Open,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized compareReaderSource.
func (rt *compareReaderRuntime) source() (*compareReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func codeownersReaderPerReplicaConns(b *boot) int {
	if b == nil || b.codeownersReader == nil || b.codeownersReader.db == nil {
		return 0
	}
	return b.codeownersReader.db.Stats().MaxOpenConnections
}

// comparePrimaryLine returns all twenty-two primary-line terms in boot
// open order (the seventeen pre-Wave-2 terms, Wave 2 primary-line pools
// such as the manifest, correlations, and incident readers, the
// codeowners reader, and this lane's ceiling last): the full
// twenty-two-term sum.
func (rt *compareReaderRuntime) comparePrimaryLine(own int) []primaryLineTerm {
	return append(
		appendActiveServicesReaderTerm(wavePrimaryLineBaseTerms(rt.b), rt.b),
		primaryLineTerm{name: "codeowners reader", conns: codeownersReaderPerReplicaConns(rt.b)},
		primaryLineTerm{name: "compare reader", conns: own},
	)
}

// build runs the compare reader boot steps in order:
//  1. Load compareread.Config (invalid refuses boot; unset DSN is a missing piece).
//  2. Validate the full twenty-two-term primary-line budget sum.
//  3. Acquire shared or lane-owned telemetry providers.
//  4. Open the lazily connecting primary-pinned pool with core's bounded connector.
//  5. Probe the role against compareread.Grants with compareread.Probe.
func (rt *compareReaderRuntime) build() (*compareReader, []string, error) {
	cfg, err := compareread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + compareread.DSNEnv + ")"}, nil
	}
	terms := rt.comparePrimaryLine(cfg.MaxConns())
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
	rt.log.Info("compare reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(compareread.PoolName, compareread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, compareread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(compareReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(compareread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeCompareRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &compareReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func probeCompareRole(ctx context.Context, probe func(context.Context, *sql.DB) (compareread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("compare schema probe failed",
			"role", compareProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", compareProbeRole, reason)}
	}
	attrs := []any{
		"role", compareProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == compareread.VerdictCompatible {
		log.Info("compare schema probe passed", attrs...)
		return nil
	}
	log.Warn("compare schema probe did not pass; compare reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		compareProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func (rt *compareReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if tel := existingWaveTelemetry(rt.b); tel != nil {
		return tel, false, nil
	}
	if rt.b != nil && rt.b.codeownersReader != nil && rt.b.codeownersReader.tel != nil {
		return rt.b.codeownersReader.tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

func compareLaneReader(source compareReaderSource) (*compareReader, []string, error) {
	if source == nil {
		return nil, []string{"compare reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"compare reader (source returned none)"}
	}
	return reader, missing, nil
}
