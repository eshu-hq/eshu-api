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

// entityReader is what one ready reader hands the entities mux build:
// the reader pool (CoreServeDeps.DB) and the lane telemetry's Instruments.
type entityReader struct {
	DB          *sql.DB
	Instruments *localtelemetry.Instruments
}

// entityReaderSource returns the reader the entities lane serves PG
// legs from, or the missing pieces, or an error that refuses the boot.
type entityReaderSource func() (*entityReader, []string, error)

// entityReaderRuntime builds the entity reader once per boot: the
// primary-line budget validation, shared/owned telemetry, primary-pinned
// pool, and least-privilege schema/function probe.
type entityReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *entityReader
	missing []string
	err     error
}

func newEntityReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *entityReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &entityReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized entityReaderSource.
func (rt *entityReaderRuntime) source() (*entityReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *entityReaderRuntime) build() (*entityReader, []string, error) {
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
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	return &entityReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *entityReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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
		rt.b.wave5Telemetry = tel
	}
	return tel, true, nil
}

func entitiesLaneReader(source entityReaderSource) (*entityReader, []string, error) {
	if source == nil {
		return nil, []string{"entity reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"entity reader (source returned none)"}
	}
	return reader, missing, nil
}
