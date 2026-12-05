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
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// supplyChainReadPoolCloser is the drain closer name of the
// supply-chain reader pool (eshu-hq/eshu-api#295, #296, #310).
const supplyChainReadPoolCloser = "supply_chain_read_pool"

// supplyChainProbeRole is the probe log role value of the reader.
const supplyChainProbeRole = "supply-chain reader"

// supplyChainReader is what one ready reader hands the library mux
// build: the reader pool (CoreServeDeps.DB, from which the library
// builds the advisory stores) and the lane telemetry's Instruments
// (CoreServeDeps.Instruments, so store-query spans and the catalog
// read-route counter emit on the boot's providers — the auth
// library lanes' wiring).
type supplyChainReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// supplyChainReaderSource returns the reader the supply-chain lane
// serves from, or the missing pieces, or an error that refuses the
// boot. The boot hands the lane one memoized source, so the pool
// opens once; later supply-chain leaves share it.
type supplyChainReaderSource func() (*supplyChainReader, []string, error)

// supplyChainReaderRuntime builds the supply-chain reader once per
// boot: the reader pool, its telemetry, and the boot schema probe.
// The function fields are the production seams; tests replace them
// on their own runtime. It mirrors collectorFailureReaderRuntime.
type supplyChainReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (supplyread.Report, error)
	open           func(supplyread.Config, supplyread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built bool
	db    *sql.DB // the reader pool, once opened
	// tel is the telemetry this lane publishes on, retained the way
	// the collector-failure reader retains its own so the
	// code-flow reader lane (#383) can reuse the same providers
	// instead of building a second owned set.
	tel     *telemetry
	reader  *supplyChainReader
	missing []string
	err     error
}

// newSupplyChainReaderRuntime returns a runtime over the production
// seams. It must be built after the collector-failure reader lanes,
// whose pool it budgets with, and after the mutation lanes, whose
// telemetry it reuses.
func newSupplyChainReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *supplyChainReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &supplyChainReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          supplyread.Probe,
		open:           supplyread.Open,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized supplyChainReaderSource.
func (rt *supplyChainReaderRuntime) source() (*supplyChainReader, []string, error) {
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// build runs the reader boot steps in order:
//
//  1. Load the reader configuration. Invalid input refuses the boot; an
//     unset DSN is the store-backed routes' missing piece and opens
//     nothing.
//  2. Validate the joint primary-line demand of the auth library pools,
//     the admin mutation pools, the delta-union reader pool, the
//     collector-failure reader pool, and the supply-chain reader pool.
//     Overflow refuses the boot. Later openers (suppression writer,
//     code-flow reader, code-content reader, status reader, impact
//     reader, repositories reader, findings reader, package-registry
//     reader, content reader, semantic search reader, work-item
//     evidence reader, service-catalog reader, Wave 2
//     manifest/correlations/incident readers, codeowners reader, and
//     compare reader) extend this five-term prefix toward the full
//     twenty-two-term demand; every earlier opener validates its own prefix.
//  3. Acquire telemetry: the auth library's, else the mutation
//     runtime's, else the collector-failure reader's, else
//     lane-owned providers whose closer is recorded. (The delta-union
//     reader owns no providers — delta_union_reader_boot.go opens its
//     pool with no telemetry — so there is no delta set to consult.)
//  4. Open the pool lazily with core's bounded connector, counting
//     connect failures by closed reason, record its closer, and publish
//     its gauges.
//  5. Probe the role against supplyread.Grants with the dest-owned
//     probe (supplyread.Probe; the pinned coreserve probe cannot
//     judge these columns — see internal/supplyread/probe.go). Only
//     a compatible verdict serves (owner decision 8); any other
//     outcome is a missing piece, so the store-backed routes
//     answer the local 503 until the next restart while the
//     static scanner route keeps serving.
func (rt *supplyChainReaderRuntime) build() (*supplyChainReader, []string, error) {
	cfg, err := supplyread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + supplyread.DSNEnv + ")"}, nil
	}
	auth := authPerReplicaConns(rt.b.authPools)
	writers := 0
	if m := rt.b.adminMutation; m != nil {
		writers = m.perReplicaConns
	}
	// The delta-union reader opened above (delta_union_reader_boot.go)
	// publishes its demand here; unset (flag off or unconfigured) adds
	// nothing. Every opener validates its prefix and the last opener
	// validates the full sum.
	delta := rt.b.deltaUnionPerReplicaConns
	collector := collectorReaderPerReplicaConns(rt.b)
	total := poolbudget.SaturatingAdd(poolbudget.SaturatingAdd(
		poolbudget.SaturatingAdd(poolbudget.SaturatingAdd(auth, writers), delta), collector), cfg.MaxConns())
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return nil, nil, fmt.Errorf("primary-line pool budget (auth %d + adminwrite %d + delta-union reader %d + collector-failure reader %d + supply-chain reader %d per replica, share %d): %w",
			auth, writers, delta, collector, cfg.MaxConns(), poolbudget.PrimaryPerReplicaShare(), err)
	}
	rt.log.Info("supply-chain reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(supplyread.PoolName, supplyread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, supplyread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(supplyChainReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(supplyread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		// No other lane serves GET /metrics or the otel global tracer from
		// these providers.
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeSupplyChainRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &supplyChainReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// probeSupplyChainRole runs one bounded boot probe of the reader
// role and applies the sibling lane-gate policy: compatible
// passes; absent, incompatible, or any probe failure returns one
// missing piece, so the store-backed routes answer the local 503
// and never run with an unprobed role. It never refuses the boot,
// so a primary outage at boot leaves the store-backed reads unconfigured
// until the next restart. Every outcome logs one line with a
// closed reason; the missing list names only census tables and
// columns, never driver text, a role name, or a DSN.
func probeSupplyChainRole(ctx context.Context, probe func(context.Context, *sql.DB) (supplyread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("supply-chain schema probe failed",
			"role", supplyChainProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", supplyChainProbeRole, reason)}
	}
	attrs := []any{
		"role", supplyChainProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == supplyread.VerdictCompatible {
		log.Info("supply-chain schema probe passed", attrs...)
		return nil
	}
	log.Warn("supply-chain schema probe did not pass; store-backed reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		supplyChainProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

// supplyProbeReason classifies a probe error into a closed label:
// connect_<closed connect reason>, timeout, canceled, or failed —
// the admin-mutation probe's vocabulary minus its input leg, which
// only the coreserve probe can produce.
func supplyProbeReason(err error) string {
	var connect interface{ Reason() string }
	switch {
	case errors.As(err, &connect):
		return "connect_" + connect.Reason()
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "failed"
	}
}

// laneTelemetry reuses the auth library's providers, else the mutation
// runtime's, else the collector-failure reader's (retained on its
// runtime the way the mutation runtime retains its own — when that
// lane built lane-owned providers and installed their /metrics
// appender, building a second owned set here would replace that
// appender and vanish its pool series), and otherwise builds
// lane-owned providers whose closer it records. owned reports the
// last case.
func (rt *supplyChainReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if lib := rt.b.libraryAuth; lib != nil && lib.telemetry != nil {
		return lib.telemetry, false, nil
	}
	if m := rt.b.adminMutation; m != nil && m.tel != nil {
		return m.tel, false, nil
	}
	if c := rt.b.collectorFailureReader; c != nil && c.tel != nil {
		return c.tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

// collectorReaderPerReplicaConns is the per-replica demand of the
// collector-failure reader pool the boot opened, read from the pool's
// own ceiling so the supply-chain joint check needs no second config
// load; zero when that lane opened nothing.
func collectorReaderPerReplicaConns(b *boot) int {
	if b == nil || b.collectorFailureReader == nil || b.collectorFailureReader.db == nil {
		return 0
	}
	return b.collectorFailureReader.db.Stats().MaxOpenConnections
}

// supplyChainLaneReader asks source for the reader of the ON lane and
// returns it, or the missing pieces, or the boot refusal. It never
// returns a nil reader without a missing piece.
func supplyChainLaneReader(source supplyChainReaderSource) (*supplyChainReader, []string, error) {
	if source == nil {
		return nil, []string{"supply-chain reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"supply-chain reader (source returned none)"}
	}
	return reader, missing, nil
}
