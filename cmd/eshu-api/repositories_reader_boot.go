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

// repositoriesReader is what one ready reader hands the
// repositories mux build: the reader pool (CoreServeDeps.DB,
// from which the library builds the content reader, the
// freshness reader, the selection and retirement readers, and
// the manifest dependency store) and the lane telemetry's
// Instruments (CoreServeDeps.Instruments, so store-query spans
// emit on the boot's providers — the supply-chain wiring).
type repositoriesReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// repositoriesReaderSource returns the reader the repositories lane
// serves PG legs from, or the missing pieces, or an error that
// refuses the boot. The boot hands the lane one memoized source,
// so the pool opens once.
type repositoriesReaderSource func() (*repositoriesReader, []string, error)

// repositoriesReaderRuntime builds the repositories reader once per
// boot: the reader pool, its telemetry, and the boot schema probe.
// The function fields are the production seams; tests replace them
// on their own runtime. It mirrors impactReaderRuntime.
type repositoriesReaderRuntime struct {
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
	reader  *repositoriesReader
	missing []string
	err     error
}

// newRepositoriesReaderRuntime returns a runtime over the production
// seams. It must be built after the impact reader lane, whose pool
// it budgets with, and before the findings, package-registry, content,
// semantic search, work-item evidence, service-catalog, Wave 2
// manifest/correlations/incident, codeowners, and compare reader
// lanes: its joint check validates its eleven-term primary-line prefix
// (the impact lane's ten-term check becomes a prefix; the compare
// lane's twenty-two-term check is the final full sum).
func newRepositoriesReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *repositoriesReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &repositoriesReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized repositoriesReaderSource.
func (rt *repositoriesReaderRuntime) source() (*repositoriesReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// readyReader returns the probed repositories reader if this boot already
// opened and verified it, or nil without triggering a lazy open. Used by
// downstream lanes (such as the ecosystem dependency-graph summary reader)
// to reuse an already-opened, already-probed pool with zero new poolbudget
// cost.
func (rt *repositoriesReaderRuntime) readyReader() *repositoriesReader {
	if rt == nil {
		return nil
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.reader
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
//     code-content reader, status reader, impact reader — plus this
//     one. Overflow refuses the boot. The findings, package-registry,
//     content, semantic search, work-item evidence, service-catalog,
//     Wave 2 manifest/correlations/incident, codeowners, and compare
//     readers open after this lane, and the compare reader validates
//     the full twenty-two-term sum; this check
//     validates its eleven-term prefix.
//  3. Acquire telemetry: an earlier lane's, else lane-owned providers
//     whose closer is recorded.
//  4. Open the pool lazily with core's bounded connector, counting
//     connect failures by closed reason, record its closer, and
//     publish its gauges.
//  5. Probe the role against repositoriesread.Grants with the
//     dest-owned probe (repositoriesread.Probe; the pinned
//     coreserve probe cannot judge these columns — see
//     internal/repositoriesread/probe.go). Only a compatible
//     verdict serves; any other outcome is a missing piece, so
//     the PG-legged routes answer the local 503 until the next
//     restart while the graph-only routes keep serving.
func (rt *repositoriesReaderRuntime) build() (*repositoriesReader, []string, error) {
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
	return &repositoriesReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// laneTelemetry reuses the auth library's providers, else the
// mutation runtime's, else the collector-failure reader's, else
// the supply-chain reader's, else the supply-chain suppression
// writer's, else the code-flow reader's, else the code-stores
// runtime's, else the status reader's, else the impact reader's,
// and otherwise builds lane-owned providers whose closer it
// records. owned reports the last case.
func (rt *repositoriesReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

// repositoriesLaneReader asks source for the reader of the ON lane and
// returns it, or the missing pieces, or the boot refusal. It
// never returns a nil reader without a missing piece.
func repositoriesLaneReader(source repositoriesReaderSource) (*repositoriesReader, []string, error) {
	if source == nil {
		return nil, []string{"repositories reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"repositories reader (source returned none)"}
	}
	return reader, missing, nil
}
