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

// servicesReader is what one ready reader hands the services mux build:
// the reader pool (CoreServeDeps.DB) and the lane telemetry's Instruments.
type servicesReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// servicesReaderSource returns the reader the services lane serves PG
// legs from, or the missing pieces, or an error that refuses the boot.
type servicesReaderSource func() (*servicesReader, []string, error)

// servicesReaderRuntime builds the services reader once per boot: the
// reader pool, its telemetry, and the boot schema probe.
type servicesReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *servicesReader
	missing []string
	err     error
}

// newServicesReaderRuntime returns a runtime over the production seams.
// It must be built after applyCompareCompute, whose pool it budgets with:
// it opens twenty-third and last among the primary-line consumers, so its
// joint check validates the final full twenty-three-term primary-line sum.
func newServicesReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *servicesReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &servicesReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized servicesReaderSource.
func (rt *servicesReaderRuntime) source() (*servicesReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// build runs the services reader boot steps in order:
//  1. Load servicesread.Config (invalid refuses boot; unset DSN is a missing piece).
//  2. Validate the full twenty-three-term primary-line budget sum.
//  3. Acquire shared or lane-owned telemetry providers.
//  4. Open the lazily connecting primary-pinned pool with core's bounded connector.
//  5. Probe the role against servicesread.Grants with servicesread.Probe.
func (rt *servicesReaderRuntime) build() (*servicesReader, []string, error) {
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
	return &servicesReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *servicesReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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

func servicesLaneReader(source servicesReaderSource) (*servicesReader, []string, error) {
	if source == nil {
		return nil, []string{"services reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"services reader (source returned none)"}
	}
	return reader, missing, nil
}
