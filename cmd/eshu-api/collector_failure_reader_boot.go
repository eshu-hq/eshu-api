// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/failureread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// collectorFailureReadPoolCloser is the drain closer name of the
// collector-failure reader pool (eshu-hq/eshu-api#322).
const collectorFailureReadPoolCloser = "collector_failure_read_pool"

// collectorFailureProbeRole is the probe log role value of the reader.
const collectorFailureProbeRole = "collector_failure reader"

// collectorFailureReadSource returns the store both collector-failure read
// lanes serve from, or the missing pieces, or an error that refuses the
// boot. The boot hands the lanes one memoized source, so the pool opens
// once whichever flags are on and never when both are off.
type collectorFailureReadSource func() (*failureread.Store, []string, error)

// collectorFailureReaderRuntime builds the collector-failure reader once per
// boot: the reader pool, its telemetry, the boot schema probe, and core's
// reader behind the host adapter. The function fields are the production
// seams; tests replace them on their own runtime.
type collectorFailureReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          adminMutationProbeFunc
	open           func(failureread.Config, failureread.OpenOptions) (*sql.DB, error)
	newReader      func(*sql.DB) apilibadmin.TerminalFailureReadStore
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built bool
	db    *sql.DB // the reader pool, once opened
	// tel is the telemetry this lane publishes on, retained the way
	// adminMutationRuntime retains its own so a later reader lane
	// (the supply-chain reader) can reuse the same providers
	// instead of building a second owned set whose /metrics
	// appender would replace this lane's.
	tel     *telemetry
	store   *failureread.Store
	missing []string
	err     error
}

// newCollectorFailureReaderRuntime returns a runtime over the production
// seams. It must be built after applyAdminMutationLanes, whose pools and
// telemetry it sums with and reuses.
func newCollectorFailureReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *collectorFailureReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &collectorFailureReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          coreserve.ProbeAdminMutationSchema,
		open:           failureread.Open,
		newReader:      coreserve.NewCollectorFailureReader,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized collectorFailureReadSource.
func (rt *collectorFailureReaderRuntime) source() (*failureread.Store, []string, error) {
	if !rt.built {
		rt.built = true
		rt.store, rt.missing, rt.err = rt.build()
	}
	return rt.store, rt.missing, rt.err
}

// build runs the reader boot steps in order:
//
//  1. Load the reader configuration. Invalid input refuses the boot; an
//     unset DSN is the lanes' missing piece and opens nothing.
//  2. Validate the joint primary-line demand of the auth library pools, the
//     admin mutation pools, and the reader pool. Overflow refuses the boot.
//  3. Acquire telemetry: the auth library's, else the mutation runtime's,
//     else lane-owned providers whose closer is recorded.
//  4. Open the pool lazily with core's bounded connector, counting connect
//     failures by closed reason, record its closer, and publish its gauges.
//  5. Probe the role against CollectorFailureReadGrants. Only a compatible
//     verdict serves (owner decision 8); any other outcome is a missing
//     piece, so both lanes answer the local 503 until the next restart.
//  6. Build core's reader and the host adapter; neither may be nil.
func (rt *collectorFailureReaderRuntime) build() (*failureread.Store, []string, error) {
	cfg, err := failureread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + failureread.DSNEnv + ")"}, nil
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
	total := poolbudget.SaturatingAdd(poolbudget.SaturatingAdd(poolbudget.SaturatingAdd(auth, writers), delta), cfg.MaxConns())
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return nil, nil, fmt.Errorf("primary-line pool budget (auth %d + adminwrite %d + delta-union reader %d + collector-failure reader %d per replica, share %d): %w",
			auth, writers, delta, cfg.MaxConns(), poolbudget.PrimaryPerReplicaShare(), err)
	}
	rt.log.Info("collector-failure reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(failureread.PoolName, failureread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, failureread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(collectorFailureReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(failureread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		// No other lane serves GET /metrics or the otel global tracer from
		// these providers.
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeAdminMutationRole(context.Background(), rt.probe, adminMutationProbeTimeout, rt.log,
		collectorFailureProbeRole, db, coreserve.CollectorFailureReadGrants()); len(missing) > 0 {
		return nil, missing, nil
	}
	store := failureread.NewStore(db, rt.newReader(db))
	if store == nil {
		return nil, []string{"collector-failure reader (coreserve returned none)"}, nil
	}
	return store, nil, nil
}

// laneTelemetry reuses the auth library's providers, else the mutation
// runtime's, and otherwise builds lane-owned providers whose closer it
// records. owned reports the last case.
func (rt *collectorFailureReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if lib := rt.b.libraryAuth; lib != nil && lib.telemetry != nil {
		return lib.telemetry, false, nil
	}
	if m := rt.b.adminMutation; m != nil && m.tel != nil {
		return m.tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

// collectorFailureLaneStore asks source for the store of one ON lane and
// returns it, or the missing pieces, or the boot refusal. It never returns
// a nil store without a missing piece.
func collectorFailureLaneStore(source collectorFailureReadSource) (*failureread.Store, []string, error) {
	if source == nil {
		return nil, []string{"collector-failure reader (no source in this build)"}, nil
	}
	store, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && store == nil {
		missing = []string{"collector-failure reader (source returned none)"}
	}
	return store, missing, nil
}
