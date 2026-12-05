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
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/searchread"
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

	probe          func(context.Context, *sql.DB) (searchread.Report, error)
	open           func(searchread.Config, searchread.OpenOptions) (*sql.DB, error)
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
		probe:          searchread.Probe,
		open:           searchread.Open,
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

func (rt *searchReaderRuntime) searchPrimaryLine(own int) []primaryLineTerm {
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
		{"package registry reader", packageRegistryReaderPerReplicaConns(rt.b)},
		{"content reader", contentReaderPerReplicaConns(rt.b)},
		{"search reader", own},
	}
}

func (rt *searchReaderRuntime) build() (*searchReader, []string, error) {
	cfg, err := searchread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + searchread.DSNEnv + ")"}, nil
	}
	terms := rt.searchPrimaryLine(cfg.MaxConns())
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
	rt.log.Info("search reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	countFailure, err := tel.providers.RegisterConnectFailures(searchread.PoolName, searchread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, searchread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.db = db
	rt.b.opened(searchReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(searchread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeSearchRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &searchReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func probeSearchRole(ctx context.Context, probe func(context.Context, *sql.DB) (searchread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("search schema probe failed",
			"role", searchProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", searchProbeRole, reason)}
	}
	attrs := []any{
		"role", searchProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == searchread.VerdictCompatible {
		log.Info("search schema probe passed", attrs...)
		return nil
	}
	log.Warn("search schema probe did not pass; semantic search reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		searchProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func (rt *searchReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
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
	if cr := rt.b.contentReader; cr != nil && cr.tel != nil {
		return cr.tel, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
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

func contentReaderPerReplicaConns(b *boot) int {
	if b == nil || b.contentReader == nil || b.contentReader.db == nil {
		return 0
	}
	return b.contentReader.db.Stats().MaxOpenConnections
}
