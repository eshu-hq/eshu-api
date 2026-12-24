// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// statusReader is what one ready reader hands the library mux
// build: the reader pool (CoreServeDeps.DB, from which the library
// builds the status snapshot reader) and the lane telemetry's
// Instruments (CoreServeDeps.Instruments, so store-query spans
// emit on the boot's providers — the supply-chain wiring).
type statusReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// statusReaderSource returns the reader the status lane serves
// from, or the missing pieces, or an error that refuses the boot.
// The boot hands the lane one memoized source, so the pool opens
// once; later status leaves share it.
type statusReaderSource func() (*statusReader, []string, error)

// statusReaderRuntime builds the status reader once per boot: the
// reader pool, its telemetry, and the boot schema probe. The
// function fields are the production seams; tests replace them on
// their own runtime. It mirrors supplyChainReaderRuntime.
type statusReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built bool
	db    *sql.DB // the reader pool, once opened
	// tel is the telemetry this lane publishes on, retained the way
	// the sibling reader runtimes retain theirs.
	tel     *telemetry
	reader  *statusReader
	missing []string
	err     error
}

// newStatusReaderRuntime returns a runtime over the production
// seams. It must be built after the code-stores runtime, whose
// content pool it budgets with, and before the impact reader
// lane, whose joint check extends toward the compare lane's
// final twenty-two-term full-sum validation; this lane validates its
// nine-term prefix.
func newStatusReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *statusReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &statusReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized statusReaderSource.
func (rt *statusReaderRuntime) source() (*statusReader, []string, error) {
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
func (rt *statusReaderRuntime) build() (*statusReader, []string, error) {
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
	return &statusReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// laneTelemetry reuses the first already-installed boot telemetry
// providers (including b.waveTelemetry when a downstream Wave lane
// warms this reader lazily), and otherwise builds lane-owned providers
// whose closer it records. owned reports the last case.
func (rt *statusReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if rt.b != nil && rt.b.pgPools != nil && rt.b.pgPools.tel != nil {
		return rt.b.pgPools.tel, false, nil
	}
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

// statusLaneReader asks source for the reader of the ON lane and
// returns it, or the missing pieces, or the boot refusal. It never
// returns a nil reader without a missing piece.
func statusLaneReader(source statusReaderSource) (*statusReader, []string, error) {
	if source == nil {
		return nil, []string{"status reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"status reader (source returned none)"}
	}
	return reader, missing, nil
}
