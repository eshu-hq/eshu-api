// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/failureread"
)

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
		newReader: func(db *sql.DB) apilibadmin.TerminalFailureReadStore {
			return failureread.AdaptCoreReader(coreserve.NewCollectorFailureReader(db))
		},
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
//  2. Resolve the cohesive read pool, opened and probed once by
//     openPGPools (#889); its primary-line demand was validated by
//     LoadConfig before any lane ran.
//  3. Acquire telemetry: the auth library's, else the mutation runtime's,
//     else lane-owned providers whose closer is recorded.
//  4. Open the pool lazily with core's bounded connector, counting connect
//     failures by closed reason, record its closer, and publish its gauges.
//  5. Probe the role against CollectorFailureReadGrants. Only a compatible
//     verdict serves (owner decision 8); any other outcome is a missing
//     piece, so both lanes answer the local 503 until the next restart.
//  6. Build core's reader and the host adapter; neither may be nil.
func (rt *collectorFailureReaderRuntime) build() (*failureread.Store, []string, error) {
	db, missing := rt.b.pgRead()
	if len(missing) > 0 {
		return nil, missing, nil
	}
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	rt.db = db
	if owned {
		// No other lane serves GET /metrics or the otel global tracer from
		// these providers.
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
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
	if rt.b != nil && rt.b.pgPools != nil && rt.b.pgPools.tel != nil {
		return rt.b.pgPools.tel, false, nil
	}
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
