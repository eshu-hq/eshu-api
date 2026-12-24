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

// contentReader is what one ready reader hands the content mux build:
// the reader pool (CoreServeDeps.DB, from which the library builds
// core's content reader and ContentHandler) and the lane telemetry's
// Instruments (CoreServeDeps.Instruments, so store-query spans emit on
// the boot's providers).
type contentReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// contentReaderSource returns the reader the content lane serves
// from, or the missing pieces, or an error that refuses the boot. The
// boot hands the lane one memoized source, so the pool opens once.
type contentReaderSource func() (*contentReader, []string, error)

// contentReaderRuntime builds the content reader once per boot: the
// reader pool, its telemetry, and the boot schema probe. The function
// fields are the production seams; tests replace them on their own
// runtime. It mirrors repositoriesReaderRuntime.
type contentReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	// mu serializes source so concurrent callers share one build.
	mu    sync.Mutex
	built bool
	db    *sql.DB // the reader pool, once opened
	// tel is the telemetry this lane publishes on, retained the way
	// the sibling reader runtimes retain theirs.
	tel     *telemetry
	reader  *contentReader
	missing []string
	err     error
}

// newContentReaderRuntime returns a runtime over the production seams.
// It must be built after the package-registry reader lane, whose pool
// it budgets with, and before the semantic search, work-item evidence,
// service-catalog, Wave 2 manifest/correlations/incident, codeowners,
// and compare reader lanes: its joint check validates the fourteen-term
// primary-line prefix (the package-registry lane's thirteen-term check
// becomes a prefix, search validates fifteen, work-item evidence
// sixteen, service-catalog seventeen, Wave 2 manifest eighteen, Wave 2
// correlations nineteen, Wave 2 incident twenty, codeowners twenty-one,
// and compare twenty-two as final).
func newContentReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *contentReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &contentReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized contentReaderSource.
func (rt *contentReaderRuntime) source() (*contentReader, []string, error) {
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
//     unset DSN is the lane's missing piece and opens nothing.
//  2. Validate the joint primary-line demand of every primary-line
//     pool the boot opened — auth library, admin mutation writers,
//     delta-union reader, collector-failure reader, supply-chain
//     reader, supply-chain suppression writer, code-flow reader,
//     code-content reader, status reader, impact reader, repositories
//     reader, findings reader, package-registry reader — plus this
//     one. Overflow refuses the boot. This lane opens fourteenth, so
//     it validates the fourteen-term prefix; semantic search validates
//     fifteen, work-item evidence sixteen, service-catalog seventeen,
//     Wave 2's manifest reader eighteen, Wave 2's correlations reader
//     nineteen, Wave 2's incident reader twenty, codeowners twenty-one,
//     and the compare reader opens last and validates the full
//     twenty-two-term sum.
//  3. Acquire telemetry: an earlier lane's, else lane-owned providers
//     whose closer is recorded.
//  4. Open the pool lazily with core's bounded connector, counting
//     connect failures by closed reason, record its closer, and
//     publish its gauges.
//  5. Probe the role against contentread.Grants with the dest-owned
//     probe (contentread.Probe; see internal/contentread/probe.go).
//     Only a compatible verdict serves; any other outcome (a
//     superuser or standby refusal at connect, a missing grant, a
//     revoked EXECUTE) is a missing piece, so every flipped ON content
//     route answers the local 503 until the next restart, never a
//     forward; a route whose leaf has not merged keeps the core forward.
func (rt *contentReaderRuntime) build() (*contentReader, []string, error) {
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
	return &contentReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// laneTelemetry reuses the auth library's providers, else the
// mutation runtime's, else the collector-failure reader's, else
// the supply-chain reader's, else the supply-chain suppression
// writer's, else the code-flow reader's, else the code-stores
// runtime's, else the status reader's, else the impact reader's, else
// the repositories reader's, else the findings reader's, else the
// package-registry reader's, and otherwise builds lane-owned providers
// whose closer it records. owned reports the last case.
func (rt *contentReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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
	if rr := rt.b.repositoriesReader; rr != nil && rr.tel != nil {
		return rr.tel, false, nil
	}
	if fr := rt.b.findingsReader; fr != nil && fr.tel != nil {
		return fr.tel, false, nil
	}
	if pr := rt.b.packageRegistryReader; pr != nil && pr.tel != nil {
		return pr.tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

// contentLaneReader asks source for the reader of the ON lane and
// returns it, or the missing pieces, or the boot refusal. It
// never returns a nil reader without a missing piece.
func contentLaneReader(source contentReaderSource) (*contentReader, []string, error) {
	if source == nil {
		return nil, []string{"content reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"content reader (source returned none)"}
	}
	return reader, missing, nil
}
