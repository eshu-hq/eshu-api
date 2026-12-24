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

// cicdReader is what one ready reader hands the CI/CD mux build: the
// reader pool (CoreServeDeps.DB) and the lane telemetry's Instruments.
type cicdReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// cicdReaderSource returns the reader the CI/CD lane serves PG reads
// from, or the missing pieces, or an error that refuses the boot.
type cicdReaderSource func() (*cicdReader, []string, error)

// cicdReaderRuntime builds the CI/CD reader once per boot: the reader
// pool, its telemetry, and the boot schema probe.
type cicdReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *cicdReader
	missing []string
	err     error
}

// newCICDReaderRuntime returns a runtime over the production seams. It
// runs inside applyWave5Lanes after servicesReader, validating against
// postServicesPrimaryLineTerms.
func newCICDReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *cicdReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &cicdReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized cicdReaderSource.
func (rt *cicdReaderRuntime) source() (*cicdReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// build runs the CI/CD reader boot steps in order:
//  1. Load cicdread.Config (invalid refuses boot; unset DSN is a missing piece).
//  2. Validate the cumulative primary-line budget via postServicesPrimaryLineTerms.
//  3. Acquire shared or lane-owned telemetry providers via existingPostServicesTelemetry.
//  4. Open the lazily connecting primary-pinned pool with core's bounded connector.
//  5. Record the pool on wave5PrimaryPools and register drain closer + DB stats.
//  6. Probe the role against cicdread.Grants with cicdread.Probe.
func (rt *cicdReaderRuntime) build() (*cicdReader, []string, error) {
	db, missing := rt.b.pgRead()
	if len(missing) > 0 {
		return nil, missing, nil
	}
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	if owned && rt.b != nil {
		rt.b.wave5Telemetry = tel
	}
	rt.db = db
	if owned {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return &cicdReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *cicdReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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
	if rt.b != nil {
		rt.b.opened(otelProvidersCloser, tel.shutdown)
	}
	return tel, true, nil
}

func cicdLaneReader(source cicdReaderSource) (*cicdReader, []string, error) {
	if source == nil {
		return nil, []string{"cicd reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"cicd reader (source returned none)"}
	}
	return reader, missing, nil
}
