// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"log/slog"
	"sync"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	searchReadPoolCloser = "search_read_pool"
	searchProbeRole      = "search reader"
)

type searchReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

type searchReaderSource func() (*searchReader, []string, error)

type searchReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *searchReader
	missing []string
	err     error
}

func newSearchReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *searchReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &searchReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

func (rt *searchReaderRuntime) source() (*searchReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *searchReaderRuntime) build() (*searchReader, []string, error) {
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
	return &searchReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func (rt *searchReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if rt.b != nil && rt.b.pgPools != nil && rt.b.pgPools.tel != nil {
		return rt.b.pgPools.tel, false, nil
	}
	return reuseOrBuildLaneTelemetry(rt.b, nil, rt.getenv, rt.log, rt.buildTelemetry)
}

func searchLaneReader(source searchReaderSource) (*searchReader, []string, error) {
	if source == nil {
		return nil, []string{"search reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"search reader (source returned none)"}
	}
	return reader, missing, nil
}
