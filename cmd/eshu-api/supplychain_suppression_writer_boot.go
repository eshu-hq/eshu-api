// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"

	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

// supplyChainSuppressionWriter is what one ready writer hands the
// library mux build: the writer pool (CoreServeDeps.DB, from which
// the library builds the suppression mutation store) and the lane
// telemetry's Instruments (CoreServeDeps.Instruments, so
// store-query spans emit on the boot's providers — the reader
// lane's wiring).
type supplyChainSuppressionWriter struct {
	DB          *sql.DB
	Instruments *localtelemetry.Instruments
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

// build returns the suppression writer over the cohesive admin
// writer pool: pgpools_boot.go opened and probed it once
// (internal/pgpools, #889), so this resolves that pool (or its
// missing pieces) and acquires lane telemetry. The writer mux is
// never built over an unprobed pool.
func (rt *supplyChainSuppressionWriterRuntime) build() (*supplyChainSuppressionWriter, []string, error) {
	db, missing := rt.b.pgAdminWrite()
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
	return &supplyChainSuppressionWriter{DB: db, Instruments: tel.instruments}, nil, nil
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
	if rt.b != nil && rt.b.pgPools != nil && rt.b.pgPools.tel != nil {
		return rt.b.pgPools.tel, false, nil
	}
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
