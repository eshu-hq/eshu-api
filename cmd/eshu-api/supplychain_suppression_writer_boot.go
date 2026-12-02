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
	"github.com/eshu-hq/eshu-api/internal/supplywrite"
)

// supplyChainSuppressionWritePoolCloser is the drain closer name of
// the supply-chain suppression writer pool (eshu-hq/eshu-api#443).
const supplyChainSuppressionWritePoolCloser = "supply_chain_suppression_write_pool"

// supplyChainSuppressionProbeRole is the probe log role value of
// the writer.
const supplyChainSuppressionProbeRole = "supply-chain suppression writer"

// supplyChainSuppressionWriter is what one ready writer hands the
// library mux build: the writer pool (CoreServeDeps.DB, from which
// the library builds the suppression mutation store) and the lane
// telemetry's Instruments (CoreServeDeps.Instruments, so
// store-query spans emit on the boot's providers — the reader
// lane's wiring).
type supplyChainSuppressionWriter struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// supplyChainSuppressionWriterSource returns the writer the
// suppression lane serves from, or the missing pieces, or an error
// that refuses the boot. The boot hands the lane one memoized
// source, so the pool opens once.
type supplyChainSuppressionWriterSource func() (*supplyChainSuppressionWriter, []string, error)

// supplyChainSuppressionWriterRuntime builds the suppression
// writer once per boot: the writer pool, its telemetry, and the
// boot schema probe. The function fields are the production seams;
// tests replace them on their own runtime. It mirrors
// supplyChainReaderRuntime.
type supplyChainSuppressionWriterRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (supplywrite.Report, error)
	open           func(supplywrite.Config, supplywrite.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built bool
	db    *sql.DB // the writer pool, once opened
	// tel is the telemetry this lane publishes on, retained the way
	// the supply-chain reader retains its own so the code-flow
	// reader lane (#383) can reuse the same providers instead of
	// building a second owned set.
	tel     *telemetry
	writer  *supplyChainSuppressionWriter
	missing []string
	err     error
}

// newSupplyChainSuppressionWriterRuntime returns a runtime over the
// production seams. It must be built after the supply-chain reader
// lane, whose pool it budgets with, and after the mutation lanes,
// whose telemetry it reuses.
func newSupplyChainSuppressionWriterRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *supplyChainSuppressionWriterRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &supplyChainSuppressionWriterRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          supplywrite.Probe,
		open:           supplywrite.Open,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized supplyChainSuppressionWriterSource.
func (rt *supplyChainSuppressionWriterRuntime) source() (*supplyChainSuppressionWriter, []string, error) {
	if !rt.built {
		rt.built = true
		rt.writer, rt.missing, rt.err = rt.build()
	}
	return rt.writer, rt.missing, rt.err
}

// build runs the writer boot steps in order:
//
//  1. Load the writer configuration. Invalid input refuses the
//     boot; an unset DSN is the lane's missing piece and opens
//     nothing.
//  2. Validate the joint primary-line demand of the auth library
//     pools, the admin mutation pools, the delta-union reader pool,
//     the collector-failure reader pool, the supply-chain reader
//     pool, and the suppression writer pool. Overflow refuses the
//     boot. This lane opens sixth of the seven primary-line
//     consumers, so it validates its six-term prefix and publishes
//     its demand (through rt.db's ceiling) for the code-flow
//     reader's full seven-term sum; every earlier opener validates
//     its own prefix.
//  3. Acquire telemetry: the auth library's, else the mutation
//     runtime's, else the collector-failure reader's, else the
//     supply-chain reader's, else lane-owned providers whose
//     closer is recorded. The owned leg is what makes telemetry
//     acquisition work with the read flag OFF: no earlier lane
//     need have run.
//  4. Open the pool lazily with core's bounded connector, counting
//     connect failures by closed reason, record its closer, and
//     publish its gauges.
//  5. Probe the role against supplywrite.Grants with the dest-owned
//     probe (supplywrite.Probe; see internal/supplywrite/probe.go
//     for why the pinned coreserve probe is not the judge). Only a
//     compatible verdict serves; any other outcome is a missing
//     piece, so the upsert answers the local 503 until the next
//     restart and the writer mux is never built over an unprobed
//     pool.
func (rt *supplyChainSuppressionWriterRuntime) build() (*supplyChainSuppressionWriter, []string, error) {
	cfg, err := supplywrite.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"writer pool (" + supplywrite.DSNEnv + ")"}, nil
	}
	auth := authPerReplicaConns(rt.b.authPools)
	writers := 0
	if m := rt.b.adminMutation; m != nil {
		writers = m.perReplicaConns
	}
	// The delta-union reader opened above (delta_union_reader_boot.go)
	// publishes its demand here; unset (flag off or unconfigured) adds
	// nothing.
	delta := rt.b.deltaUnionPerReplicaConns
	collector := collectorReaderPerReplicaConns(rt.b)
	supply := supplyChainReaderPerReplicaConns(rt.b)
	total := poolbudget.SaturatingAdd(poolbudget.SaturatingAdd(
		poolbudget.SaturatingAdd(poolbudget.SaturatingAdd(
			poolbudget.SaturatingAdd(auth, writers), delta), collector), supply), cfg.MaxConns())
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return nil, nil, fmt.Errorf("primary-line pool budget (auth %d + adminwrite %d + delta-union reader %d + collector-failure reader %d + supply-chain reader %d + supply-chain suppression writer %d per replica, share %d): %w",
			auth, writers, delta, collector, supply, cfg.MaxConns(), poolbudget.PrimaryPerReplicaShare(), err)
	}
	rt.log.Info("supply-chain suppression writer pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(supplywrite.PoolName, supplywrite.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, supplywrite.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(supplyChainSuppressionWritePoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(supplywrite.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		// No other lane serves GET /metrics or the otel global tracer from
		// these providers.
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeSupplyChainSuppressionRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &supplyChainSuppressionWriter{DB: db, Instruments: tel.instruments}, nil, nil
}

// probeSupplyChainSuppressionRole runs one bounded boot probe of
// the writer role and applies the sibling lane-gate policy:
// compatible passes; absent, incompatible, or any probe failure
// returns one missing piece, so the upsert answers the local 503
// and never runs with an unprobed role. It never refuses the boot,
// so a primary outage at boot leaves the lane unconfigured until
// the next restart. Every outcome logs one line with a closed
// reason; the missing list names only census tables, columns, and
// privileges, never driver text, a role name, or a DSN.
func probeSupplyChainSuppressionRole(ctx context.Context, probe func(context.Context, *sql.DB) (supplywrite.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("supply-chain suppression schema probe failed",
			"role", supplyChainSuppressionProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", supplyChainSuppressionProbeRole, reason)}
	}
	attrs := []any{
		"role", supplyChainSuppressionProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == supplywrite.VerdictCompatible {
		log.Info("supply-chain suppression schema probe passed", attrs...)
		return nil
	}
	log.Warn("supply-chain suppression schema probe did not pass; suppression writes left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		supplyChainSuppressionProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

// laneTelemetry reuses the auth library's providers, else the
// mutation runtime's, else the collector-failure reader's, else
// the supply-chain reader's (retained on its runtime the way the
// mutation runtime retains its own — when that lane built
// lane-owned providers and installed their /metrics appender,
// building a second owned set here would replace that appender and
// vanish its pool series), and otherwise builds lane-owned
// providers whose closer it records. owned reports the last case,
// which is also the read-flag-OFF case: the writer lane acquires
// working telemetry with no earlier lane running.
func (rt *supplyChainSuppressionWriterRuntime) laneTelemetry() (*telemetry, bool, error) {
	if lib := rt.b.libraryAuth; lib != nil && lib.telemetry != nil {
		return lib.telemetry, false, nil
	}
	if m := rt.b.adminMutation; m != nil && m.tel != nil {
		return m.tel, false, nil
	}
	if c := rt.b.collectorFailureReader; c != nil && c.tel != nil {
		return c.tel, false, nil
	}
	if s := rt.b.supplyChainReader; s != nil && s.tel != nil {
		return s.tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

// supplyChainSuppressionLaneWriter asks source for the writer of
// the ON lane and returns it, or the missing pieces, or the boot
// refusal. It never returns a nil writer without a missing piece.
func supplyChainSuppressionLaneWriter(source supplyChainSuppressionWriterSource) (*supplyChainSuppressionWriter, []string, error) {
	if source == nil {
		return nil, []string{"supply-chain suppression writer (no source in this build)"}, nil
	}
	writer, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (writer == nil || writer.DB == nil) {
		missing = []string{"supply-chain suppression writer (source returned none)"}
	}
	return writer, missing, nil
}
