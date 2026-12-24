// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/manifestread"
)

const (
	manifestReadPoolCloser = "manifest_read_pool"
	manifestProbeRole      = "manifest reader"
	manifestQueryProfile   = coreserve.QueryProfile("production")
	manifestQueryEnv       = "ESHU_QUERY_PROFILE"
)

func init() {
	registerWaveLaneWirer(api.WaveLaneManifest, wireManifestCompute)
}

type manifestWireSeams struct {
	open     func(manifestread.Config, manifestread.OpenOptions) (*sql.DB, error)
	probe    func(context.Context, *sql.DB) (manifestread.Report, error)
	buildMux func(func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger) (http.Handler, error)
}

func defaultManifestWireSeams() manifestWireSeams {
	return manifestWireSeams{
		open:     manifestread.Open,
		probe:    manifestread.Probe,
		buildMux: buildManifestMux,
	}
}

// wireManifestCompute is the Wave 2 lane wirer for
// GET /api/v0/repository/manifest-dependencies (#268). Unset DSN leaves
// the lane unconfigured (local 503) without reading MAX_CONNS or
// opening a pool.
func wireManifestCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	seams := defaultManifestWireSeams()
	if unified := deps.unifiedAuth(); unified != nil {
		seams.buildMux = func(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
			return buildManifestMuxWithUnified(unified, getenv, apiKey, db, instruments, log)
		}
	}
	return wireManifestComputeWith(deps, seams)
}

func wireManifestComputeWith(deps waveLaneBootDeps, seams manifestWireSeams) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	if profile := deps.Getenv(manifestQueryEnv); !manifestQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q in eshu-api's environment; the manifest lane answers as the production profile only (unset it or set production)",
			manifestQueryEnv, profile)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	if !envPresent(deps.Getenv, manifestread.DSNEnv) {
		return nil, []string{"reader pool (" + manifestread.DSNEnv + ")"}, nil
	}
	cfg, err := manifestread.LoadConfig(deps.Getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + manifestread.DSNEnv + ")"}, nil
	}
	total, err := deps.reservePrimaryLinePool(manifestProbeRole, cfg.MaxConns())
	if err != nil {
		return nil, nil, err
	}
	deps.Log.Info("manifest reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", total)

	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	countFailure, err := tel.providers.RegisterConnectFailures(manifestread.PoolName, manifestread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := deps.Log
	db, err := seams.open(cfg, manifestread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	if deps.Boot != nil {
		deps.Boot.opened(manifestReadPoolCloser, func(context.Context) { _ = db.Close() })
	}
	if err := tel.providers.RegisterDBStats(manifestread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned && deps.Server != nil {
		deps.Server.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if missing := probeManifestRole(context.Background(), seams.probe, deps.Log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	mux, err := seams.buildMux(deps.Getenv, deps.APIKey, db, tel.instruments, deps.Log)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func manifestQueryProfileValid(value string) bool {
	switch strings.TrimSpace(value) {
	case "", string(manifestQueryProfile):
		return true
	}
	return false
}

// probeManifestRole runs one bounded boot probe of the manifest reader
// role. Compatible passes; absent, incompatible, or any probe/connect
// failure returns one missing piece so the lane fails closed 503 with zero
// core calls and never falls back to relay.
func probeManifestRole(ctx context.Context, probe func(context.Context, *sql.DB) (manifestread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("manifest schema probe failed",
			"role", manifestProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", manifestProbeRole, reason)}
	}
	attrs := []any{
		"role", manifestProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == manifestread.VerdictCompatible {
		log.Info("manifest schema probe passed", attrs...)
		return nil
	}
	log.Warn("manifest schema probe did not pass; manifest reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		manifestProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func buildManifestMux(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildManifestMuxWithUnified(nil, getenv, apiKey, db, instruments, log)
}

func buildManifestMuxWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, manifestMuxDeps(getenv, apiKey, db, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("manifest library mux: %w", err)
	}
	return mux, nil
}

func manifestMuxDeps(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) coreserve.CoreServeDeps {
	return coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   manifestQueryProfile,
	}
}
