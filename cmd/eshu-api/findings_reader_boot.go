// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"sync"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// findingsReader is what one ready reader hands the findings mux build:
// the reader pool (CoreServeDeps.DB, from which the library builds the
// secrets/IAM and documentation stores, and later the IaC stores) and
// the lane telemetry's Instruments (CoreServeDeps.Instruments).
type findingsReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// findingsReaderSource returns the reader the findings lanes serve PG
// legs from, or the missing pieces, or an error that refuses the boot.
type findingsReaderSource func() (*findingsReader, []string, error)

// findingsReaderRuntime builds the findings reader once per boot: the
// reader pool, its telemetry, and the boot schema probe. The function
// fields are the production seams; tests replace them on their own
// runtime. It mirrors repositoriesReaderRuntime, mutex included.
type findingsReaderRuntime struct {
	b               *boot
	srv             *api.Server
	getenv          func(string) string
	log             *slog.Logger
	requireMinConns int

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	// mu serializes source so concurrent callers share one build.
	mu      sync.Mutex
	built   bool
	db      *sql.DB // the reader pool, once opened
	tel     *telemetry
	reader  *findingsReader
	missing []string
	err     error
}

// newFindingsReaderRuntime returns a runtime over the production seams.
// It must be built after the repositories reader lane and before the
// package-registry reader lane: its joint check validates the
// twelve-term prefix (the repositories lane's check becomes a prefix
// too), the package-registry reader's check validates the
// thirteen-term prefix, the content reader's validates the
// fourteen-term prefix, the semantic search reader's validates the
// fifteen-term prefix, the work-item evidence reader's validates the
// sixteen-term prefix, the service-catalog reader's validates the
// seventeen-term prefix, the Wave 2 manifest reader's validates the
// eighteen-term prefix, the Wave 2 correlations reader's validates the
// nineteen-term prefix, the Wave 2 incident reader's validates the
// twenty-term prefix, the codeowners reader's validates the
// twenty-one-term prefix, and the compare reader's twenty-two-term
// check is the final full sum.
func newFindingsReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *findingsReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &findingsReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized findingsReaderSource.
func (rt *findingsReaderRuntime) source() (*findingsReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// primaryLineTerm is one named per-replica demand of the joint check.
type primaryLineTerm struct {
	name  string
	conns int
}

// build runs the reader boot steps in order:
//
//  1. Load the reader configuration. Invalid input refuses the boot; an
//     unset DSN is the PG-legged routes' missing piece and opens nothing.
//  2. Validate the joint primary-line demand of every primary-line pool
//     the boot opened plus this one. Overflow refuses the boot. This lane
//     is the twelfth term, so it validates the twelve-term prefix; the
//     package-registry, content, semantic search, work-item evidence,
//     service-catalog, Wave 2 manifest/correlations/incident, and
//     codeowners readers open after it, and the compare reader opens
//     last and validates the full twenty-two-term sum.
//  3. Acquire telemetry: an earlier lane's, else lane-owned providers
//     whose closer is recorded.
//  4. Open the pool lazily with core's bounded connector, counting
//     connect failures by closed reason, record its closer, and publish
//     its gauges.
//  5. Probe the role against findingsread.Grants with the dest-owned
//     probe. Only a compatible verdict serves; any other outcome is a
//     missing piece, so the PG-legged routes answer the local 503 until
//     the next restart.
func (rt *findingsReaderRuntime) build() (*findingsReader, []string, error) {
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
	return &findingsReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// laneTelemetry reuses the first already-installed boot telemetry
// providers (including b.waveTelemetry when a downstream Wave lane
// warms this reader lazily), and otherwise builds lane-owned providers
// whose closer it records. owned reports the last case.
func (rt *findingsReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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

// findingsLaneReader asks source for the reader of the ON lanes and
// returns it, or the missing pieces, or the boot refusal. It never
// returns a nil reader without a missing piece.
func findingsLaneReader(source findingsReaderSource) (*findingsReader, []string, error) {
	if source == nil {
		return nil, []string{"findings reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"findings reader (source returned none)"}
	}
	return reader, missing, nil
}
