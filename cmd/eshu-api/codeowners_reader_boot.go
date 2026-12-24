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

// build runs the codeowners reader boot steps in order:
//  1. Load codeownersread.Config (invalid refuses boot; unset DSN is a missing piece).
//  2. Validate the twenty-one-term primary-line budget prefix.
//  3. Acquire shared or lane-owned telemetry providers.
//  4. Open the lazily connecting primary-pinned pool with core's bounded connector.
//  5. Probe the role against codeownersread.Grants with codeownersread.Probe.
func (rt *codeownersReaderRuntime) build() (*codeownersReader, []string, error) {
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
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return &codeownersReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *codeownersReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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
