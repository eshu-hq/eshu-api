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
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// codeownersReadPoolCloser is the drain closer name of the codeowners
// reader pool (epic eshu-hq/eshu-api#69, issue #205).
const codeownersReadPoolCloser = "codeowners_read_pool"

// codeownersProbeRole is the probe log role value of the reader.
const codeownersProbeRole = "codeowners reader"

// codeownersReader is what one ready reader hands the codeowners mux
// build: the reader pool (CoreServeDeps.DB, from which the library
// builds ServiceCatalogCorrelationStore) and the lane telemetry's
// Instruments.
type codeownersReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// codeownersReaderSource returns the reader the codeowners lane serves
// PG legs from, or the missing pieces, or an error that refuses the
// boot.
type codeownersReaderSource func() (*codeownersReader, []string, error)

// codeownersReaderRuntime builds the codeowners reader once per boot:
// the reader pool, its telemetry, and the boot schema probe.
type codeownersReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (codeownersread.Report, error)
	open           func(codeownersread.Config, codeownersread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *codeownersReader
	missing []string
	err     error
}

// newCodeownersReaderRuntime returns a runtime over the production
// seams. It must be built after applyWaveComputeLanes, whose primary-line
// pools (the manifest, correlations, and incident readers) it budgets
// with, and before the compare reader lane: its joint check validates
// the twenty-one-term primary-line prefix (the content reader's
// fourteen-term check, the semantic search reader's fifteen-term check,
// the work-item evidence reader's sixteen-term check, the
// service-catalog reader's seventeen-term check, the Wave 2 manifest
// reader's eighteen-term check, the Wave 2 correlations reader's
// nineteen-term check, and the Wave 2 incident reader's twenty-term
// check are earlier prefixes), and the compare reader's twenty-two-term
// check is the final full sum.
func newCodeownersReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *codeownersReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &codeownersReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          codeownersread.Probe,
		open:           codeownersread.Open,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized codeownersReaderSource.
func (rt *codeownersReaderRuntime) source() (*codeownersReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// codeownersPrimaryLine returns the twenty-one primary-line prefix terms
// in boot open order (the seventeen pre-Wave-2 terms, Wave 2 primary-line
// pools such as the manifest, correlations, and incident readers, and
// this lane's ceiling last, ahead of the compare reader lane).
func (rt *codeownersReaderRuntime) codeownersPrimaryLine(own int) []primaryLineTerm {
	return append(
		appendActiveServicesReaderTerm(wavePrimaryLineBaseTerms(rt.b), rt.b),
		primaryLineTerm{name: "codeowners reader", conns: own},
	)
}

// build runs the codeowners reader boot steps in order:
//  1. Load codeownersread.Config (invalid refuses boot; unset DSN is a missing piece).
//  2. Validate the twenty-one-term primary-line budget prefix.
//  3. Acquire shared or lane-owned telemetry providers.
//  4. Open the lazily connecting primary-pinned pool with core's bounded connector.
//  5. Probe the role against codeownersread.Grants with codeownersread.Probe.
func (rt *codeownersReaderRuntime) build() (*codeownersReader, []string, error) {
	cfg, err := codeownersread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + codeownersread.DSNEnv + ")"}, nil
	}
	terms := rt.codeownersPrimaryLine(cfg.MaxConns())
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
	rt.log.Info("codeowners reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(codeownersread.PoolName, codeownersread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, codeownersread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(codeownersReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(codeownersread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeCodeownersRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &codeownersReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func probeCodeownersRole(ctx context.Context, probe func(context.Context, *sql.DB) (codeownersread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("codeowners schema probe failed",
			"role", codeownersProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", codeownersProbeRole, reason)}
	}
	attrs := []any{
		"role", codeownersProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == codeownersread.VerdictCompatible {
		log.Info("codeowners schema probe passed", attrs...)
		return nil
	}
	log.Warn("codeowners schema probe did not pass; codeowners reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		codeownersProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func (rt *codeownersReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if tel := existingWaveTelemetry(rt.b); tel != nil {
		return tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

func codeownersLaneReader(source codeownersReaderSource) (*codeownersReader, []string, error) {
	if source == nil {
		return nil, []string{"codeowners reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"codeowners reader (source returned none)"}
	}
	return reader, missing, nil
}
