// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// codeFlowReadSource returns the handler every code-flow lane serves
// from, or the missing pieces, or an error that refuses the
// boot. The handler is never nil without a missing piece: a lane
// with a missing piece gets the mount over a literal-nil reader,
// so calls answer core's own store-unavailable 503 and never
// forward.
type codeFlowReadSource func() (http.Handler, []string, error)

// codeFlowReaderRuntime builds the code-flow reader once per boot:
// the reader pool, its telemetry, the boot schema probe, and
// core's four flow mounts over core's reader. The function fields
// are the production seams; tests replace them on their own
// runtime.
type codeFlowReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          adminMutationProbeFunc
	newHandler     func(*sql.DB) (http.Handler, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built   bool
	db      *sql.DB // the reader pool, once opened
	tel     *telemetry
	handler http.Handler
	missing []string
	err     error
}

// newCodeFlowReaderRuntime returns a runtime over the production
// seams. It must be built after the supply-chain reader lane,
// whose pool it budgets with, and before the status reader lane,
// whose joint check sums its demand into the next primary-line
// prefix.
func newCodeFlowReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *codeFlowReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &codeFlowReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		newHandler:     buildCodeFlowHandler,
		buildTelemetry: telemetryBuilder,
	}
}

// buildCodeFlowHandler mounts core's four code-flow routes over
// core's reader on db: cfg-summary through its pilot deps shape
// and the pdg-summary/reaching-def/taint-path trio through the
// family deps, all over the one reader admission (the read is
// kind-parameterized, so one pool and grant serve the family).
// Every flag-OFF lane simply never routes into this mux. A nil db
// yields core's literal-nil reader: the routes still mount and
// answer core's own store-unavailable 503. Neo4j and Content stay
// nil and Profile zero (each mount defaults it), so only
// canonical repository ids resolve — the census selector
// restriction.
func buildCodeFlowHandler(db *sql.DB) (http.Handler, error) {
	mux := http.NewServeMux()
	reader := coreserve.NewCodeFlowReader(db)
	if err := coreserve.MountCodeFlowCfgSummary(mux, coreserve.CodeFlowCfgSummaryDeps{
		CodeFlow: reader,
	}); err != nil {
		return nil, fmt.Errorf("mount code-flow cfg-summary: %w", err)
	}
	deps := coreserve.CodeFlowDeps{CodeFlow: reader}
	for _, mount := range []func(*http.ServeMux, coreserve.CodeFlowDeps) error{
		coreserve.MountCodeFlowPdgSummary,
		coreserve.MountCodeFlowReachingDef,
		coreserve.MountCodeFlowTaintPath,
	} {
		if err := mount(mux, deps); err != nil {
			return nil, fmt.Errorf("mount code-flow route: %w", err)
		}
	}
	return mux, nil
}

// source is the memoized codeFlowReadSource.
func (rt *codeFlowReaderRuntime) source() (http.Handler, []string, error) {
	if !rt.built {
		rt.built = true
		rt.handler, rt.missing, rt.err = rt.build()
	}
	return rt.handler, rt.missing, rt.err
}

// build runs the reader boot steps in order:
//
//  1. Load the reader configuration. Invalid input refuses the
//     boot; an unset DSN is the lane's missing piece and opens
//     nothing (the lane serves core's 503 over a nil reader).
//  2. Validate the joint primary-line demand of every primary-line
//     pool the boot opened — auth library, admin mutation writers,
//     delta-union reader, collector-failure reader, supply-chain
//     reader, supply-chain suppression writer — plus this one, in
//     one SaturatingAdd sum against PrimaryLine().Validate().
//     Overflow refuses the boot. The code-stores runtime opens after
//     this lane, then the status reader, then the impact,
//     repositories, findings, package-registry, content, semantic
//     search, work-item evidence, service-catalog, Wave 2
//     manifest/correlations/incident, codeowners, and compare readers
//     toward the full twenty-two-term demand.
//     This check validates its seven-term prefix, as every
//     earlier opener validated its own.
//  3. Acquire telemetry: an earlier lane's, else lane-owned
//     providers whose closer is recorded.
//  4. Open the pool lazily with core's bounded connector (inside
//     codeflowread's span connector), counting connect failures by
//     closed reason, record its closer, and publish its gauges.
//  5. Probe the role against CodeFlowReadGrants. Only a compatible
//     verdict serves; any other outcome is a missing piece, so the
//     lane answers core's 503 over a nil reader until the next
//     restart.
//  6. Build core's mount over core's reader.
func (rt *codeFlowReaderRuntime) build() (http.Handler, []string, error) {
	db, missing := rt.b.pgRead()
	if len(missing) > 0 {
		handler, herr := rt.newHandler(nil)
		if herr != nil {
			return nil, nil, herr
		}
		return handler, missing, nil
	}
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	rt.db = db
	if owned {
		// No other lane serves GET /metrics or the otel global tracer
		// from these providers.
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	handler, err := rt.newHandler(db)
	if err != nil {
		return nil, nil, err
	}
	if handler == nil {
		return nil, []string{"code-flow handler (mount returned none)"}, nil
	}
	return handler, nil, nil
}

// laneTelemetry reuses the auth library's providers, else the
// mutation runtime's, else the collector-failure reader's, else
// the supply-chain reader's, else the supply-chain suppression
// writer's, and otherwise builds lane-owned providers whose
// closer it records. owned reports the last case.
func (rt *codeFlowReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}
