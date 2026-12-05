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
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// findingsReadPoolCloser is the drain closer name of the findings
// reader pool (findings drive PR1).
const findingsReadPoolCloser = "findings_read_pool"

// findingsProbeRole is the probe log role value of the reader.
const findingsProbeRole = "findings reader"

// findingsReader is what one ready reader hands the findings mux build:
// the reader pool (CoreServeDeps.DB, from which the library builds the
// secrets/IAM and documentation stores, and later the IaC stores) and
// the lane telemetry's Instruments (CoreServeDeps.Instruments).
type findingsReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

// findingsReaderSource returns the reader the findings lanes serve PG
// legs from, or the missing pieces, or an error that refuses the boot.
type findingsReaderSource func() (*findingsReader, []string, error)

// findingsReaderRuntime builds the findings reader once per boot: the
// reader pool, its telemetry, and the boot schema probe. The function
// fields are the production seams; tests replace them on their own
// runtime. It mirrors repositoriesReaderRuntime, mutex included.
type findingsReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe          func(context.Context, *sql.DB) (findingsread.Report, error)
	open           func(findingsread.Config, findingsread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	// mu serializes source so concurrent callers share one build.
	mu      sync.Mutex
	built   bool
	db      *sql.DB // the reader pool, once opened
	tel     *telemetry
	reader  *findingsReader
	missing []string
	err     error
}

// newFindingsReaderRuntime returns a runtime over the production seams.
// It must be built after the repositories reader lane and before the
// package-registry reader lane: its joint check validates the
// twelve-term prefix (the repositories lane's check becomes a prefix
// too), the package-registry reader's check validates the
// thirteen-term prefix, the content reader's validates the
// fourteen-term prefix, the semantic search reader's validates the
// fifteen-term prefix, the work-item evidence reader's validates the
// sixteen-term prefix, the service-catalog reader's validates the
// seventeen-term prefix, the Wave 2 manifest reader's validates the
// eighteen-term prefix, the Wave 2 correlations reader's validates the
// nineteen-term prefix, the Wave 2 incident reader's validates the
// twenty-term prefix, the codeowners reader's validates the
// twenty-one-term prefix, and the compare reader's twenty-two-term
// check is the final full sum.
func newFindingsReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *findingsReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &findingsReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:          findingsread.Probe,
		open:           findingsread.Open,
		buildTelemetry: telemetryBuilder,
	}
}

// source is the memoized findingsReaderSource.
func (rt *findingsReaderRuntime) source() (*findingsReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

// primaryLineTerm is one named per-replica demand of the joint check.
type primaryLineTerm struct {
	name  string
	conns int
}

// findingsPrimaryLine returns the primary-line terms the boot opened
// before this lane, in open order, plus this lane's ceiling last.
func (rt *findingsReaderRuntime) findingsPrimaryLine(own int) []primaryLineTerm {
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
		{"findings reader", own},
	}
}

// build runs the reader boot steps in order:
//
//  1. Load the reader configuration. Invalid input refuses the boot; an
//     unset DSN is the PG-legged routes' missing piece and opens nothing.
//  2. Validate the joint primary-line demand of every primary-line pool
//     the boot opened plus this one. Overflow refuses the boot. This lane
//     is the twelfth term, so it validates the twelve-term prefix; the
//     package-registry, content, semantic search, work-item evidence,
//     service-catalog, Wave 2 manifest/correlations/incident, and
//     codeowners readers open after it, and the compare reader opens
//     last and validates the full twenty-two-term sum.
//  3. Acquire telemetry: an earlier lane's, else lane-owned providers
//     whose closer is recorded.
//  4. Open the pool lazily with core's bounded connector, counting
//     connect failures by closed reason, record its closer, and publish
//     its gauges.
//  5. Probe the role against findingsread.Grants with the dest-owned
//     probe. Only a compatible verdict serves; any other outcome is a
//     missing piece, so the PG-legged routes answer the local 503 until
//     the next restart.
func (rt *findingsReaderRuntime) build() (*findingsReader, []string, error) {
	cfg, err := findingsread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + findingsread.DSNEnv + ")"}, nil
	}
	terms := rt.findingsPrimaryLine(cfg.MaxConns())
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
	rt.log.Info("findings reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(findingsread.PoolName, findingsread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, findingsread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(findingsReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(findingsread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		// No other lane serves GET /metrics or the otel global tracer from
		// these providers.
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeFindingsRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &findingsReader{DB: db, Instruments: tel.instruments}, nil, nil
}

// probeFindingsRole runs one bounded boot probe of the reader role and
// applies the sibling lane-gate policy: compatible passes; absent,
// incompatible, or any probe failure returns one missing piece, so the
// PG-legged routes answer the local 503 and never run with an unprobed
// role. It never refuses the boot. Every outcome logs one line with a
// closed reason; the missing list names only census tables and columns,
// never driver text, a role name, or a DSN.
func probeFindingsRole(ctx context.Context, probe func(context.Context, *sql.DB) (findingsread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("findings schema probe failed",
			"role", findingsProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", findingsProbeRole, reason)}
	}
	attrs := []any{
		"role", findingsProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == findingsread.VerdictCompatible {
		log.Info("findings schema probe passed", attrs...)
		return nil
	}
	log.Warn("findings schema probe did not pass; PG-legged reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		findingsProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

// laneTelemetry reuses the first earlier lane's providers, in boot
// order, and otherwise builds lane-owned providers whose closer it
// records. owned reports the last case.
func (rt *findingsReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	b := rt.b
	for _, tel := range []func() *telemetry{
		func() *telemetry {
			if b.libraryAuth != nil {
				return b.libraryAuth.telemetry
			}
			return nil
		},
		func() *telemetry {
			if b.adminMutation != nil {
				return b.adminMutation.tel
			}
			return nil
		},
		func() *telemetry {
			if b.collectorFailureReader != nil {
				return b.collectorFailureReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.supplyChainReader != nil {
				return b.supplyChainReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.supplyChainSuppressionWriter != nil {
				return b.supplyChainSuppressionWriter.tel
			}
			return nil
		},
		func() *telemetry {
			if b.codeFlowReader != nil {
				return b.codeFlowReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.codeStores != nil {
				return b.codeStores.tel
			}
			return nil
		},
		func() *telemetry {
			if b.statusReader != nil {
				return b.statusReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.impactReader != nil {
				return b.impactReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.repositoriesReader != nil {
				return b.repositoriesReader.tel
			}
			return nil
		},
	} {
		if t := tel(); t != nil {
			return t, false, nil
		}
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

// repositoriesReaderPerReplicaConns is the per-replica demand of the
// repositories reader pool the boot opened, read from the pool's own
// ceiling; zero when that lane opened nothing.
func repositoriesReaderPerReplicaConns(b *boot) int {
	if b == nil || b.repositoriesReader == nil || b.repositoriesReader.db == nil {
		return 0
	}
	return b.repositoriesReader.db.Stats().MaxOpenConnections
}

// findingsLaneReader asks source for the reader of the ON lanes and
// returns it, or the missing pieces, or the boot refusal. It never
// returns a nil reader without a missing piece.
func findingsLaneReader(source findingsReaderSource) (*findingsReader, []string, error) {
	if source == nil {
		return nil, []string{"findings reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"findings reader (source returned none)"}
	}
	return reader, missing, nil
}
