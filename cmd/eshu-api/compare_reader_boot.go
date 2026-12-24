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

// compareReader is what one ready reader hands the compare mux build:
// the reader pool (CoreServeDeps.DB, from which the library builds
// ContentReader) and the lane telemetry's Instruments.
type compareReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// compareReaderSource returns the reader the compare lane serves PG
// legs from, or the missing pieces, or an error that refuses the boot.
type compareReaderSource func() (*compareReader, []string, error)

// compareReaderRuntime builds the compare reader once per boot: the
// reader pool, its telemetry, and the boot schema probe.
type compareReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *compareReader
	missing []string
	err     error
}

// newCompareReaderRuntime returns a runtime over the production seams.
// It must be built after applyWaveComputeLanes and the codeowners
// reader lane, whose pools it budgets with: it opens twenty-second and
// last among the primary-line consumers, so its joint check validates
// the final full twenty-two-term primary-line sum (the content reader's
// fourteen-term check, the semantic search reader's fifteen-term check,
// the work-item evidence reader's sixteen-term check, the
// service-catalog reader's seventeen-term check, the Wave 2 manifest
// reader's eighteen-term check, the Wave 2 correlations reader's
// nineteen-term check, the Wave 2 incident reader's twenty-term check,
// and the codeowners reader's twenty-one-term check are prefixes).
func newCompareReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *compareReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &compareReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized compareReaderSource.
func (rt *compareReaderRuntime) source() (*compareReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// build runs the compare reader boot steps in order:
//  1. Load compareread.Config (invalid refuses boot; unset DSN is a missing piece).
//  2. Validate the full twenty-two-term primary-line budget sum.
//  3. Acquire shared or lane-owned telemetry providers.
//  4. Open the lazily connecting primary-pinned pool with core's bounded connector.
//  5. Probe the role against compareread.Grants with compareread.Probe.
func (rt *compareReaderRuntime) build() (*compareReader, []string, error) {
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
	return &compareReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *compareReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if rt.b != nil && rt.b.pgPools != nil && rt.b.pgPools.tel != nil {
		return rt.b.pgPools.tel, false, nil
	}
	if tel := existingWaveTelemetry(rt.b); tel != nil {
		return tel, false, nil
	}
	if rt.b != nil && rt.b.codeownersReader != nil && rt.b.codeownersReader.tel != nil {
		return rt.b.codeownersReader.tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

func compareLaneReader(source compareReaderSource) (*compareReader, []string, error) {
	if source == nil {
		return nil, []string{"compare reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"compare reader (source returned none)"}
	}
	return reader, missing, nil
}
