// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// codeStoresGraphCloser is the drain closer name of the shared
// code graph handle.
const codeStoresGraphCloser = "code_stores_graph"

// codeStoresSource returns the shared stores (and the shared handler
// lanes may route into); lane leaves may instead serve through their
// own wave terminals over these stores, as the divergence-findings
// lane does. It also returns the missing pieces, or an error that
// refuses the boot. The handler is never nil without a missing
// piece: with a missing piece the lanes serve the dest local 503,
// never a forward.
type codeStoresSource func() (http.Handler, *codeStores, []string, error)

// codeStores is the shared substrate the 24 code dark lanes (epic
// #69) mount over: one lazy Neo4j graph handle (coreserve
// OpenCodeGraph is Neo4j-only: it opens the shared Bolt driver, no
// Postgres pool) plus one dedicated primary-pinned Postgres pool
// for the content reader. The content pool never rides the
// code-flow pool: that role holds only the three-table
// CodeFlowReadGrants, while the content census spans fourteen
// tables (CodeContentReadGrants).
//
// The content reader itself is built per mount by the lane leaves
// via coreserve.NewCodeContentReader(stores.contentDB, nil), so
// this struct holds the pool, not the reader: coreserve's
// ContentStore type lives in an internal package the satellite
// cannot name, but values of it assign into the mount deps
// without an import.
type codeStores struct {
	graph *coreserve.CodeGraph
	// contentDB is the content reader pool, nil when unopened.
	// Lanes build their reader per mount over it; a nil pool
	// degrades the mount (the lane's 503), never a forward.
	contentDB *sql.DB
}

// codeStoresRuntime builds the shared code stores once per boot:
// the content reader pool, its boot schema probe, the lazy graph
// handle, its one connectivity verify, and the (today empty)
// mount mux. The function fields are the production seams; tests
// replace them on their own runtime.
type codeStoresRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          adminMutationProbeFunc
	openGraph      func(context.Context, func(string) string, *slog.Logger) (*coreserve.CodeGraph, error)
	verifyGraph    func(context.Context, *coreserve.CodeGraph) error
	newHandler     func(*codeStores) (http.Handler, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	built   bool
	handler http.Handler
	stores  *codeStores
	tel     *telemetry
	missing []string
	err     error
}

// newCodeStoresRuntime returns a runtime over the production
// seams. It is built after the code-flow lanes, whose pool its
// joint check budgets with, and before the status reader lane,
// whose joint check sums its demand; the compare reader lane
// validates the final twenty-two-term full sum.
func newCodeStoresRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *codeStoresRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &codeStoresRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		openGraph: func(ctx context.Context, getenv func(string) string, log *slog.Logger) (*coreserve.CodeGraph, error) {
			// The host holds no upstream instruments handle:
			// nil keeps core's staying span-attributes-only
			// behavior (NewCodeContentReader documents it;
			// the graph reader nil-checks instruments at use).
			return coreserve.OpenCodeGraph(ctx, getenv, log, nil)
		},
		newHandler:     buildCodeStoresHandler,
		buildTelemetry: telemetryBuilder,
		verifyGraph: func(ctx context.Context, graph *coreserve.CodeGraph) error {
			return graph.Verify(ctx)
		},
	}
}

// buildCodeStoresHandler returns the shared code-stores mux. It
// mounts NOTHING yet: the per-lane leaves add their coreserve
// mounts here (over stores.graph.Reader(), stores.graph.Backend()
// gated on non-nil, and
// coreserve.NewCodeContentReader(stores.contentDB, nil)), one route
// per lane, following the buildCodeFlowHandler loop shape.
func buildCodeStoresHandler(stores *codeStores) (http.Handler, error) {
	mux := http.NewServeMux()
	// The mount loop lands per lane; the stores handle stays
	// referenced through the closures the mounts capture.
	_ = stores
	return mux, nil
}

// source is the memoized codeStoresSource.
func (rt *codeStoresRuntime) source() (http.Handler, *codeStores, []string, error) {
	if !rt.built {
		rt.built = true
		rt.handler, rt.stores, rt.missing, rt.err = rt.build()
	}
	return rt.handler, rt.stores, rt.missing, rt.err
}

// build runs the stores boot steps in order:
//
//  1. Load the content reader configuration. Invalid input refuses
//     the boot; an unset DSN is the lane's missing piece and the
//     pool opens nothing (content lanes degrade; the graph still
//     opens because every lane needs it).
//  2. Validate the joint primary-line demand of every primary-line
//     pool the boot opened — auth library, admin mutation writers,
//     delta-union reader, collector-failure reader, supply-chain
//     reader, supply-chain suppression writer, code-flow reader —
//     plus this content pool (zero when unconfigured), in one
//     SaturatingAdd sum against PrimaryLine().Validate().
//     Overflow refuses the boot before any open; a zero total
//     (no primary-line pool open yet, or none while the content
//     DSN is unset) skips the check — there is no demand to
//     refuse. The status reader opens after this lane, then the
//     impact, repositories, findings, package-registry, content,
//     semantic search, work-item evidence, service-catalog, Wave 2
//     manifest/correlations/incident, codeowners, and compare readers
//     toward the compare lane's final twenty-two-term full-sum validation;
//     this check validates its eight-term prefix, as every earlier
//     opener validated its own. The graph handle's MaxConns joins
//     NO primary-line sum: it sizes the Neo4j driver, not Postgres
//     (its upstream default is 100, which would refuse every boot
//     on this line); it is logged and exposed for the fleet
//     ceiling instead.
//  3. Acquire telemetry: an earlier lane's, else lane-owned
//     providers whose closer is recorded.
//  4. Open the lazy graph handle (never dials: a graph outage
//     never blocks the boot). Invalid graph env refuses the boot;
//     record its closer.
//  5. Open the content pool lazily with core's bounded connector
//     (inside codecontentread's span connector, relabeled
//     "code-content read"), counting connect failures by closed
//     reason, record its closer, and publish its gauges. Skipped
//     when unconfigured.
//  6. Verify graph connectivity once. On failure: retain the
//     registered drain closer as the handle's owner, leave
//     stores.graph nil, and keep the content pool open — the
//     lane degrades (empty mux + missing piece), never a
//     forward, never process death (the delta-union posture).
//  7. Probe the content role against CodeContentReadGrants. Only
//     a compatible verdict serves content; any other outcome is
//     a missing piece (the pool stays open for its closer), so
//     content lanes degrade until the next restart. Skipped when
//     unconfigured.
//  8. Build the (today empty) mount mux.
func (rt *codeStoresRuntime) build() (http.Handler, *codeStores, []string, error) {
	stores := &codeStores{}
	var missing []string
	contentDB, pgMiss := rt.b.pgRead()
	if len(pgMiss) > 0 {
		missing = append(missing, pgMiss...)
	} else {
		stores.contentDB = contentDB
	}
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, nil, err
	}
	rt.tel = tel
	// The graph opens only when its URI is configured: since #889
	// the cohesive read DSN alone activates this runtime, and a
	// PG-only deployment must degrade the code lanes, not refuse
	// the boot for a missing Neo4j env.
	var graph *coreserve.CodeGraph
	if envPresent(rt.getenv, codeStoresGraphURIEnv, "NEO4J_URI") {
		graph, err = rt.openGraph(context.Background(), rt.getenv, rt.log)
		if err != nil {
			return nil, nil, nil, err
		}
		stores.graph = graph
		rt.b.opened(codeStoresGraphCloser, func(ctx context.Context) { _ = graph.Close(ctx) })
		rt.log.Info("code stores graph configured",
			"backend", graph.Backend(),
			"max_conns", graph.MaxConns())
	} else {
		missing = append(missing, "code stores graph ("+codeStoresGraphURIEnv+")")
	}
	if owned {
		// No other lane serves GET /metrics or the otel global tracer
		// from these providers.
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if graph == nil {
		return rt.degraded(stores, missing)
	}
	if verr := rt.verifyGraph(context.Background(), graph); verr != nil {
		rt.log.Error("code stores graph verify failed; the code lanes are degraded",
			"missing", "code stores graph (verify)")
		// The retained drain closer owns the handle (as on the
		// graph-read lane, which never closes explicitly); nil the
		// stores handle so no lane uses the unverified graph.
		stores.graph = nil
		return rt.degraded(stores, append(missing, "code stores graph (verify)"))
	}
	return rt.wired(stores, missing)
}

// degraded builds the empty mux over partial stores and reports
// the missing pieces; the boot continues.
func (rt *codeStoresRuntime) degraded(stores *codeStores, missing []string) (http.Handler, *codeStores, []string, error) {
	handler, err := rt.newHandler(stores)
	if err != nil {
		return nil, nil, nil, err
	}
	if handler == nil {
		missing = append(missing, "code stores handler (mount returned none)")
	}
	return handler, stores, missing, nil
}

// wired builds the empty mux over full stores; missing stays nil
// unless the content DSN was unset.
func (rt *codeStoresRuntime) wired(stores *codeStores, missing []string) (http.Handler, *codeStores, []string, error) {
	handler, err := rt.newHandler(stores)
	if err != nil {
		return nil, nil, nil, err
	}
	if handler == nil {
		return nil, nil, []string{"code stores handler (mount returned none)"}, nil
	}
	if len(missing) == 0 {
		return handler, stores, nil, nil
	}
	return handler, stores, missing, nil
}

// codeStoresHandler asks source for the shared stores handler and
// returns it, or the missing pieces, or the boot refusal. It
// never returns a nil handler without a missing piece.
func codeStoresHandler(source codeStoresSource) (http.Handler, *codeStores, []string, error) {
	if source == nil {
		return nil, nil, []string{"code stores (no source in this build)"}, nil
	}
	handler, stores, missing, err := source()
	if err != nil {
		return nil, nil, nil, err
	}
	if len(missing) == 0 && handler == nil {
		missing = []string{"code stores (source returned none)"}
	}
	return handler, stores, missing, nil
}

// applyCodeStoresCompute reads the 24 code dark-lane compute flags
// once at boot (epic #69) and wires the shared stores runtime: the
// mux attaches to the server for the lane leaves to route into. No
// per-lane routes change here; the lane leaves add their own
// applicators over the same source.
//
//   - OFF everywhere (default): only the flags are read and every
//     route keeps its core forward; source is never called, so
//     nothing else is read or opened.
//   - Any ON with a missing piece (no content DSN, a probe that
//     did not pass, a failed graph verify): one error-level line
//     names the missing pieces and the empty mux attaches, so
//     flag-ON lanes answer the dest local 503, never a forward.
//     The boot continues.
//   - Any ON with invalid content configuration, invalid graph
//     env, or a primary-line overflow: the boot refuses.
//   - Any ON with stores: the shared mux attaches and the wired
//     line logs once.
//
// codeStoresGraphURIEnv names the Neo4j URI env var for code stores.
const codeStoresGraphURIEnv = "ESHU_NEO4J_URI"

// codeStoresEnvPresent reports whether either the code-content Postgres
// DSN or a Neo4j URI is set in getenv. When neither is set, all
// code-stores lanes skip configuration so stray *_MAX_CONNS env vars do
// not refuse boot.
func codeStoresEnvPresent(getenv func(string) string) bool {
	return envPresent(getenv, pgpools.ReadDSNEnv, codeStoresGraphURIEnv, "NEO4J_URI")
}

// applyCodeStoresCompute wires the shared code-stores runtime when
// either the code-content DSN or Neo4j URI is configured.
func applyCodeStoresCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	if !codeStoresEnvPresent(getenv) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	handler, _, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code stores compute: %w", err)
	}
	if handler != nil {
		srv.WithCodeStoresHandler(handler)
	}
	if len(missing) != 0 {
		log.Error("code stores compute lane is unconfigured",
			"lane", "code_stores",
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code stores compute wired", "lane", "code_stores")
	return nil
}

// laneTelemetry reuses the auth library's providers, else the
// mutation runtime's, else the collector-failure reader's, else
// the supply-chain reader's, else the supply-chain suppression
// writer's, else the code-flow reader's, and otherwise builds
// lane-owned providers whose closer it records. owned reports the
// last case.
func (rt *codeStoresRuntime) laneTelemetry() (*telemetry, bool, error) {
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
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}
