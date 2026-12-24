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

const (
	freshnessReadPoolCloser = "freshness_read_pool"
	freshnessProbeRole      = "freshness reader"
)

type freshnessReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

type freshnessReaderSource func() (*freshnessReader, []string, error)

type freshnessReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *freshnessReader
	missing []string
	err     error
}

func newFreshnessReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *freshnessReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &freshnessReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

func (rt *freshnessReaderRuntime) source() (*freshnessReader, []string, error) {
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *freshnessReaderRuntime) build() (*freshnessReader, []string, error) {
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
	if owned && rt.srv != nil {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return &freshnessReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *freshnessReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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

func freshnessLaneReader(source freshnessReaderSource) (*freshnessReader, []string, error) {
	if source == nil {
		return nil, []string{"freshness reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"freshness reader (source returned none)"}
	}
	return reader, missing, nil
}
