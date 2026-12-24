// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"log/slog"
	"runtime"
	"sync"
	"weak"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// evidenceReadPoolCloser is the drain closer name of the shared
// evidence reader pool (epic eshu-hq/eshu-api#69 Wave 2B evidence
// routes #221/#223/#409 and Wave 2D deployable-unit packet #240).
const (
	evidenceReadPoolCloser = "evidence_read_pool"
	evidenceProbeRole      = "evidence reader"
)

// evidenceReader is what the shared evidence reader runtime hands to
// each ready consumer lane (Wave 2B evidence routes and Wave 2D
// deployable-unit packet): the probed reader pool and the shared lane
// telemetry instruments.
type evidenceReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// evidenceReaderRuntime opens the shared evidence reader pool, reserves
// its primary-line ceiling, registers its drain closer and metrics, and
// probes the role at most once per *boot. Independent Wave 2 leaves
// share one runtime per *boot via evidenceReaderFor(deps) so enabling
// multiple evidence or deployable-unit flags opens at most one pool.
type evidenceReaderRuntime struct {
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	reader  *evidenceReader
	missing []string
	err     error
}

var (
	evidenceBootMu    sync.Mutex
	evidenceBootCache = map[weak.Pointer[boot]]*evidenceReaderRuntime{}
)

// evidenceRuntimeFor returns the per-*boot memoized evidenceReaderRuntime
// (keyed weakly so *boot is never pinned by the cache), or an uncached
// runtime when deps.Boot is nil.
func evidenceRuntimeFor(deps waveLaneBootDeps) *evidenceReaderRuntime {
	if deps.Boot == nil {
		return newEvidenceReaderRuntime(deps)
	}
	wp := weak.Make(deps.Boot)
	evidenceBootMu.Lock()
	defer evidenceBootMu.Unlock()
	if rt, ok := evidenceBootCache[wp]; ok {
		return rt
	}
	rt := newEvidenceReaderRuntime(deps)
	evidenceBootCache[wp] = rt
	runtime.AddCleanup(deps.Boot, func(key weak.Pointer[boot]) {
		evidenceBootMu.Lock()
		delete(evidenceBootCache, key)
		evidenceBootMu.Unlock()
	}, wp)
	return rt
}

func newEvidenceReaderRuntime(deps waveLaneBootDeps) *evidenceReaderRuntime {
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	telBuilder := deps.buildTelemetry
	if telBuilder == nil {
		telBuilder = telemetryBuilder
	}
	return &evidenceReaderRuntime{
		srv:            deps.Server,
		getenv:         deps.Getenv,
		log:            log,
		buildTelemetry: telBuilder,
	}
}

// evidenceReaderFor returns the shared probed evidenceReader for
// deps.Boot (opening the pool at most once per *boot), or a non-empty
// missing list when prerequisites are absent/incompatible, or an error
// that refuses the boot on invalid configuration or primary-line budget
// overflow.
func evidenceReaderFor(deps waveLaneBootDeps) (*evidenceReader, []string, error) {
	return evidenceRuntimeFor(deps).resolve(deps.Boot)
}

func (rt *evidenceReaderRuntime) resolve(b *boot) (*evidenceReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build(b)
		rt.srv = nil
		rt.getenv = nil
		rt.log = nil
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *evidenceReaderRuntime) build(b *boot) (*evidenceReader, []string, error) {
	if !envPresent(rt.getenv, pgpools.ReadDSNEnv) {
		return nil, []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}, nil
	}
	db, missing := b.pgRead()
	if len(missing) > 0 {
		return nil, missing, nil
	}
	bootDeps := waveLaneBootDeps{
		Boot:           b,
		Getenv:         rt.getenv,
		Log:            rt.log,
		buildTelemetry: rt.buildTelemetry,
	}
	tel, owned, err := bootDeps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	if owned {
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	return &evidenceReader{DB: db, Instruments: tel.instruments}, nil, nil
}
