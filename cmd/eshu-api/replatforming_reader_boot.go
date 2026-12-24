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

// replatformingReadPoolCloser is the drain closer name of the
// replatforming reader pool (eshu-hq/eshu-api#69 Wave 2B: #256, #435,
// #436, #437).
const (
	replatformingReadPoolCloser = "replatforming_read_pool"
	replatformingProbeRole      = "replatforming reader"
)

type replatformingReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// replatformingReaderSource opens, budgets, registers, and probes the
// dedicated replatforming reader pool at most once per boot.
type replatformingReaderSource func() (*replatformingReader, []string, error)

// replatformingReaderRuntime opens and probes the primary-pinned
// replatforming reader pool at most once per boot when its DSN is
// configured. Function fields hold the production seams so tests can
// replace them cleanly.
type replatformingReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *replatformingReader
	missing []string
	err     error
}

func newReplatformingReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *replatformingReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &replatformingReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

func (rt *replatformingReaderRuntime) source() (*replatformingReader, []string, error) {
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *replatformingReaderRuntime) build() (*replatformingReader, []string, error) {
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
	if rt.b != nil {
	}
	if owned {
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	return &replatformingReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *replatformingReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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
