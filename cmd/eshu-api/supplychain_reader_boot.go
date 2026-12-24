// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// supplyChainReader is what one ready reader hands the library mux
// build: the reader pool (CoreServeDeps.DB, from which the library
// builds the advisory stores) and the lane telemetry's Instruments
// (CoreServeDeps.Instruments, so store-query spans and the catalog
// read-route counter emit on the boot's providers — the auth
// library lanes' wiring).
type supplyChainReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// supplyChainReaderSource returns the reader the supply-chain lane
// serves from, or the missing pieces, or an error that refuses the
// boot. The boot hands the lane one memoized source, so the pool
// opens once; later supply-chain leaves share it.
type supplyChainReaderSource func() (*supplyChainReader, []string, error)

// supplyChainReaderRuntime builds the supply-chain reader once per
// boot: the reader pool, its telemetry, and the boot schema probe.
// The function fields are the production seams; tests replace them
// on their own runtime. It mirrors collectorFailureReaderRuntime.
type supplyChainReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu    sync.Mutex
	built bool
	db    *sql.DB // the reader pool, once opened
	// tel is the telemetry this lane publishes on, retained the way
	// the collector-failure reader retains its own so the
	// code-flow reader lane (#383) can reuse the same providers
	// instead of building a second owned set.
	tel     *telemetry
	reader  *supplyChainReader
	missing []string
	err     error
}

// newSupplyChainReaderRuntime returns a runtime over the production
// seams. It must be built after the collector-failure reader lanes,
// whose pool it budgets with, and after the mutation lanes, whose
// telemetry it reuses.
func newSupplyChainReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *supplyChainReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &supplyChainReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized supplyChainReaderSource.
func (rt *supplyChainReaderRuntime) source() (*supplyChainReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// build runs the reader boot steps in order:
//
//  1. Load the reader configuration. Invalid input refuses the boot; an
//     unset DSN is the store-backed routes' missing piece and opens
//     nothing.
//  2. Validate the joint primary-line demand of the auth library pools,
//     the admin mutation pools, the delta-union reader pool, the
//     collector-failure reader pool, and the supply-chain reader pool.
//     Overflow refuses the boot. Later openers (suppression writer,
//     code-flow reader, code-content reader, status reader, impact
//     reader, repositories reader, findings reader, package-registry
//     reader, content reader, semantic search reader, work-item
//     evidence reader, service-catalog reader, Wave 2
//     manifest/correlations/incident readers, codeowners reader, and
//     compare reader) extend this five-term prefix toward the full
//     twenty-two-term demand; every earlier opener validates its own prefix.
//  3. Acquire telemetry: the auth library's, else the mutation
//     runtime's, else the collector-failure reader's, else
//     lane-owned providers whose closer is recorded. (The delta-union
//     reader owns no providers — delta_union_reader_boot.go opens its
//     pool with no telemetry — so there is no delta set to consult.)
//  4. Open the pool lazily with core's bounded connector, counting
//     connect failures by closed reason, record its closer, and publish
//     its gauges.
//  5. Probe the role against supplyread.Grants with the dest-owned
//     probe (supplyread.Probe; the pinned coreserve probe cannot
//     judge these columns — see internal/supplyread/probe.go). Only
//     a compatible verdict serves (owner decision 8); any other
//     outcome is a missing piece, so the store-backed routes
//     answer the local 503 until the next restart while the
//     static scanner route keeps serving.
func (rt *supplyChainReaderRuntime) build() (*supplyChainReader, []string, error) {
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
	return &supplyChainReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// supplyProbeReason classifies a probe error into a closed label:
// connect_<closed connect reason>, timeout, canceled, or failed —
// the admin-mutation probe's vocabulary minus its input leg, which
// only the coreserve probe can produce.
func supplyProbeReason(err error) string {
	var connect interface{ Reason() string }
	switch {
	case errors.As(err, &connect):
		return "connect_" + connect.Reason()
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "failed"
	}
}

// laneTelemetry reuses the first already-installed boot telemetry
// providers (including b.waveTelemetry when a downstream Wave lane
// warms this reader lazily — building a second owned set would replace
// the /metrics appender and vanish earlier pool series), and otherwise
// builds lane-owned providers whose closer it records. owned reports
// the last case.
func (rt *supplyChainReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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

// supplyChainLaneReader asks source for the reader of the ON lane and
// returns it, or the missing pieces, or the boot refusal. It never
// returns a nil reader without a missing piece.
func supplyChainLaneReader(source supplyChainReaderSource) (*supplyChainReader, []string, error) {
	if source == nil {
		return nil, []string{"supply-chain reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"supply-chain reader (source returned none)"}
	}
	return reader, missing, nil
}
