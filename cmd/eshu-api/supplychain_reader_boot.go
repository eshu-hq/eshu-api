// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"sync"

	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

// supplyChainReader is what one ready reader hands the library mux
// build: the reader pool (CoreServeDeps.DB, from which the library
// builds the advisory stores) and the lane telemetry's Instruments
// (CoreServeDeps.Instruments, so store-query spans and the catalog
// read-route counter emit on the boot's providers — the auth
// library lanes' wiring).
type supplyChainReader struct {
	DB          *sql.DB
	Instruments *localtelemetry.Instruments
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

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu    sync.Mutex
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
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized supplyChainReaderSource.
func (rt *supplyChainReaderRuntime) source() (*supplyChainReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// build returns the lane reader over the cohesive read pool:
// pgpools_boot.go opened and probed the shared read pool once
// (internal/pgpools, #889), so this resolves that pool (or its
// missing pieces) and acquires lane telemetry.
func (rt *supplyChainReaderRuntime) build() (*supplyChainReader, []string, error) {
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
	return &supplyChainReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// laneTelemetry reuses the first already-installed boot telemetry
// providers (including b.waveTelemetry when a downstream Wave lane
// warms this reader lazily — building a second owned set would replace
// the /metrics appender and vanish earlier pool series), and otherwise
// builds lane-owned providers whose closer it records. owned reports
// the last case.
func (rt *supplyChainReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if rt.b != nil && rt.b.pgPools != nil && rt.b.pgPools.tel != nil {
		return rt.b.pgPools.tel, false, nil
	}
	if tel := existingPostServicesTelemetry(rt.b); tel != nil {
		return tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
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
