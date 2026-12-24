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

// packageRegistryReader is what one ready reader hands the
// package-registry mux build: the reader pool (CoreServeDeps.DB,
// from which the library builds the correlation store, the
// collector-readiness store, and the Content store the repository
// selector reads; see internal/packageregistryread/doc.go) and the
// lane telemetry's
// Instruments (CoreServeDeps.Instruments, so store-query spans
// emit on the boot's providers — the supply-chain wiring).
type packageRegistryReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// packageRegistryReaderSource returns the reader the package-registry lane
// serves PG legs from, or the missing pieces, or an error that
// refuses the boot. The boot hands the lane one memoized source,
// so the pool opens once.
type packageRegistryReaderSource func() (*packageRegistryReader, []string, error)

// packageRegistryReaderRuntime builds the package-registry reader once per
// boot: the reader pool, its telemetry, and the boot schema probe.
// The function fields are the production seams; tests replace them
// on their own runtime. It mirrors repositoriesReaderRuntime.
type packageRegistryReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	// mu serializes source so concurrent callers share one build.
	// The boot calls source once, sequentially; the mutex pins
	// that for any future leaf that retains the source. The
	// sibling reader runtimes keep the older sequential-only
	// shape — this lane hardens its own copy without touching
	// theirs.
	mu    sync.Mutex
	built bool
	db    *sql.DB // the reader pool, once opened
	// tel is the telemetry this lane publishes on, retained the way
	// the sibling reader runtimes retain theirs.
	tel     *telemetry
	reader  *packageRegistryReader
	missing []string
	err     error
}

// newPackageRegistryReaderRuntime returns a runtime over the production
// seams. It must be built after the findings reader lane, whose pool
// it budgets with, and before the content, semantic search, Wave 2
// manifest/correlations/incident, codeowners, and compare reader
// lanes: its joint check validates the thirteen-term primary-line
// prefix (the findings lane's twelve-term check becomes a prefix too),
// content validates fourteen, semantic search fifteen, work-item
// evidence sixteen, service-catalog seventeen, Wave 2 manifest
// eighteen, Wave 2 correlations nineteen, Wave 2 incident twenty,
// codeowners twenty-one, and the compare reader's twenty-two-term
// check is the final full sum.
func newPackageRegistryReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *packageRegistryReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &packageRegistryReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized packageRegistryReaderSource.
func (rt *packageRegistryReaderRuntime) source() (*packageRegistryReader, []string, error) {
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
//     unset DSN is the PG-legged routes' missing piece and opens
//     nothing.
//  2. Validate the joint primary-line demand of every primary-line
//     pool the boot opened — auth library, admin mutation writers,
//     delta-union reader, collector-failure reader, supply-chain
//     reader, supply-chain suppression writer, code-flow reader,
//     code-content reader, status reader, impact reader,
//     repositories reader, findings reader — plus this one.
//     Overflow refuses the boot. This lane opens thirteenth, so it
//     validates the thirteen-term prefix; the content, semantic
//     search, work-item evidence, service-catalog, Wave 2
//     manifest/correlations/incident, and codeowners readers open
//     after it, and the compare reader opens last and validates the
//     full twenty-two-term sum.
//  3. Acquire telemetry: an earlier lane's, else lane-owned providers
//     whose closer is recorded.
//  4. Open the pool lazily with core's bounded connector, counting
//     connect failures by closed reason, record its closer, and
//     publish its gauges.
//  5. Probe the role against packageregistryread.Grants with the
//     dest-owned probe (packageregistryread.Probe; the pinned
//     coreserve probe cannot judge these columns — see
//     internal/packageregistryread/probe.go). Only a compatible
//     verdict serves; any other outcome is a missing piece, so
//     every flipped PG-legged route answers the local 503 until the
//     next restart. The library mux is built only with both graph
//     and this probed pool; every package-registry route is
//     flipped (all seven leaves), so a missing piece turns each of
//     them into the local 503, never a forward. The
//     graph-only count and inventory routes are not exempt until a
//     leaf builds the mux with a nil DB and proves they never touch
//     PG.
func (rt *packageRegistryReaderRuntime) build() (*packageRegistryReader, []string, error) {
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
	return &packageRegistryReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// laneTelemetry reuses the auth library's providers, else the
// mutation runtime's, else the collector-failure reader's, else
// the supply-chain reader's, else the supply-chain suppression
// writer's, else the code-flow reader's, else the code-stores
// runtime's, else the status reader's, else the impact reader's,
// else the repositories reader's, else the findings reader's, and
// otherwise builds lane-owned providers whose closer it records.
// owned reports the last case.
func (rt *packageRegistryReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	if rt.b != nil && rt.b.pgPools != nil && rt.b.pgPools.tel != nil {
		return rt.b.pgPools.tel, false, nil
	}
	if lib := rt.b.libraryAuth; lib != nil && lib.telemetry != nil {
		return lib.telemetry, false, nil
	}
	if m := rt.b.adminMutation; m != nil && m.tel != nil {
		return m.tel, false, nil
	}
	if c := rt.b.collectorFailureReader; c != nil && c.tel != nil {
		return c.tel, false, nil
	}
	if s := rt.b.supplyChainReader; s != nil && s.tel != nil {
		return s.tel, false, nil
	}
	if w := rt.b.supplyChainSuppressionWriter; w != nil && w.tel != nil {
		return w.tel, false, nil
	}
	if f := rt.b.codeFlowReader; f != nil && f.tel != nil {
		return f.tel, false, nil
	}
	if cs := rt.b.codeStores; cs != nil && cs.tel != nil {
		return cs.tel, false, nil
	}
	if st := rt.b.statusReader; st != nil && st.tel != nil {
		return st.tel, false, nil
	}
	if im := rt.b.impactReader; im != nil && im.tel != nil {
		return im.tel, false, nil
	}
	if rp := rt.b.repositoriesReader; rp != nil && rp.tel != nil {
		return rp.tel, false, nil
	}
	if fr := rt.b.findingsReader; fr != nil && fr.tel != nil {
		return fr.tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

// packageRegistryLaneReader asks source for the reader of the ON lane and
// returns it, or the missing pieces, or the boot refusal. It
// never returns a nil reader without a missing piece.
func packageRegistryLaneReader(source packageRegistryReaderSource) (*packageRegistryReader, []string, error) {
	if source == nil {
		return nil, []string{"package registry reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"package registry reader (source returned none)"}
	}
	return reader, missing, nil
}
