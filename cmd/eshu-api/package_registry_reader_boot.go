// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/packageregistryread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// packageRegistryReadPoolCloser is the drain closer name of the
// package-registry reader pool (epic eshu-hq/eshu-api#69,
// package-registry vehicle for #248-#254).
const packageRegistryReadPoolCloser = "package_registry_read_pool"

// packageRegistryProbeRole is the probe log role value of the reader.
const packageRegistryProbeRole = "package registry reader"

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

	probe          func(context.Context, *sql.DB) (packageregistryread.Report, error)
	open           func(packageregistryread.Config, packageregistryread.OpenOptions) (*sql.DB, error)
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
		probe:          packageregistryread.Probe,
		open:           packageregistryread.Open,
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

// packageRegistryPrimaryLine returns the primary-line terms the boot
// opened before this lane, in open order, plus this lane's ceiling last:
// the findings reader's twelve-term prefix and this thirteenth term.
func (rt *packageRegistryReaderRuntime) packageRegistryPrimaryLine(own int) []primaryLineTerm {
	writers := 0
	if m := rt.b.adminMutation; m != nil {
		writers = m.perReplicaConns
	}
	return []primaryLineTerm{
		{"auth", authPerReplicaConns(rt.b.authPools)},
		{"adminwrite", writers},
		{"delta-union reader", rt.b.deltaUnionPerReplicaConns},
		{"collector-failure reader", collectorReaderPerReplicaConns(rt.b)},
		{"supply-chain reader", supplyChainReaderPerReplicaConns(rt.b)},
		{"supply-chain suppression writer", supplyChainSuppressionWriterPerReplicaConns(rt.b)},
		{"code-flow reader", codeFlowReaderPerReplicaConns(rt.b)},
		{"code-content reader", codeContentReaderPerReplicaConns(rt.b)},
		{"status reader", statusReaderPerReplicaConns(rt.b)},
		{"impact reader", impactReaderPerReplicaConns(rt.b)},
		{"repositories reader", repositoriesReaderPerReplicaConns(rt.b)},
		{"findings reader", findingsReaderPerReplicaConns(rt.b)},
		{"package registry reader", own},
	}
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
	cfg, err := packageregistryread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + packageregistryread.DSNEnv + ")"}, nil
	}
	terms := rt.packageRegistryPrimaryLine(cfg.MaxConns())
	total := 0
	parts := make([]string, 0, len(terms))
	for _, term := range terms {
		total = poolbudget.SaturatingAdd(total, term.conns)
		parts = append(parts, fmt.Sprintf("%s %d", term.name, term.conns))
	}
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return nil, nil, fmt.Errorf("primary-line pool budget (%s per replica, share %d): %w",
			strings.Join(parts, " + "), poolbudget.PrimaryPerReplicaShare(), err)
	}
	rt.log.Info("package registry reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(packageregistryread.PoolName, packageregistryread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, packageregistryread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(packageRegistryReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(packageregistryread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		// No other lane serves GET /metrics or the otel global tracer from
		// these providers.
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probePackageRegistryRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &packageRegistryReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// probePackageRegistryRole runs one bounded boot probe of the reader role
// and applies the sibling lane-gate policy: compatible passes;
// absent, incompatible, or any probe failure returns one missing
// piece, so every flipped PG-legged route answers the local 503 and
// never runs with an unprobed role. It never refuses the boot, so a
// primary outage at boot leaves the PG legs unconfigured until
// the next restart. Every outcome logs one line with a closed
// reason; the missing list names only census tables and
// columns, never driver text, a role name, or a DSN.
func probePackageRegistryRole(ctx context.Context, probe func(context.Context, *sql.DB) (packageregistryread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("package registry schema probe failed",
			"role", packageRegistryProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", packageRegistryProbeRole, reason)}
	}
	attrs := []any{
		"role", packageRegistryProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == packageregistryread.VerdictCompatible {
		log.Info("package registry schema probe passed", attrs...)
		return nil
	}
	log.Warn("package registry schema probe did not pass; PG-legged reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		packageRegistryProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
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

// findingsReaderPerReplicaConns is the per-replica demand of the
// findings reader pool the boot opened, read from the pool's own
// ceiling so the package-registry joint check needs no second config
// load; zero when no findings lane opened it.
func findingsReaderPerReplicaConns(b *boot) int {
	if b == nil || b.findingsReader == nil || b.findingsReader.db == nil {
		return 0
	}
	return b.findingsReader.db.Stats().MaxOpenConnections
}
