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
	"runtime"
	"strings"
	"sync"
	"time"
	"weak"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/cloudread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Cloud boot (epic eshu-hq/eshu-api#69 Wave 2A: #202 GET /api/v0/cloud/inventory,
// #203 GET /api/v0/cloud/resources, #204 GET /api/v0/cloud/ssm-host-inventory,
// and #370 POST /api/v0/cloud/runtime-drift/findings; census
// docs/decisions/cloud-census.md). At coreserve v0.9.24 the same
// #203 dual-store lane also serves GET /api/v0/cloud/resource-types
// (eshu#13059) and GET /api/v0/cloud/resources/{id}/relationships
// (eshu#13062) with no new pool, flag, or grant table (the
// resource-types Postgres leg reuses the censused graph_node_owner and
// fact_records columns; see internal/cloudread).
//
// All four lanes share one per-*boot weak-memoized cloudread pool
// (cloud_read_pool closer) so enabling any subset opens at most one primary-line
// PostgreSQL reader pool. Dual-store lanes (#203, #204) also obtain the shared
// graphread QueryRunner and the
// "cloud graph read" span name.
//
// Strict readiness guards prevent upstream degradation/panic paths:
//   - #202 and #370 require dbReady (DB != nil): prevents #202 501 and #370
//     nil-Inner panic on PostgresMultiCloudRuntimeDriftStore.
//   - #203 and #204 require dbReady && graphReady (DB != nil && Graph != nil):
//     prevents #203 boxed-nil 500 and #204 silent active-facts-only downgrade.
//
// Auth carve-out (#69): ScopedTokenResolver stays nil (shared-key callers
// enter local compute behind each route's wave gate; foreign bearer tokens and
// session cookies relay explicitly to core) and GovernanceAudit stays nil (zero
// read-authz audit writes on the local lane).
const (
	cloudReadPoolCloser = "cloud_read_pool"
	cloudProbeRole      = "cloud reader"
	cloudQueryProfile   = coreserve.QueryProfile("production")
	cloudGraphBackend   = coreserve.GraphBackendNeo4j
	cloudGraphSpanName  = "cloud graph read"

	cloudSSMMaxCaptureAgeEnv     = "ESHU_SSM_HOST_MAX_CAPTURE_AGE"
	cloudSSMMaxCrossTypeSkewEnv  = "ESHU_SSM_HOST_MAX_CROSS_TYPE_SKEW"
	cloudSSMMaxPlatformObsAgeEnv = "ESHU_SSM_HOST_MAX_PLATFORM_OBSERVATION_AGE"
)

type cloudLaneMode int

const (
	cloudModePGOnly cloudLaneMode = iota
	cloudModeDual
	cloudModeDualSSM
)

func init() {
	registerWaveLaneWirer(api.WaveLaneCloudInventory, wireCloudInventoryWaveLane)
	registerWaveLaneWirer(api.WaveLaneCloudResources, wireCloudResourcesWaveLane)
	registerWaveLaneWirer(api.WaveLaneCloudSSMHostInventory, wireCloudSSMHostInventoryWaveLane)
	registerWaveLaneWirer(api.WaveLaneCloudRuntimeDrift, wireCloudRuntimeDriftWaveLane)
}

type cloudReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

type cloudMuxBuilder func(mode cloudLaneMode, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error)

// cloudLaneRuntime opens the shared cloudread pool and probes the role at most
// once per *boot, and memoizes each mode's coreserve mux (PG-only, dual-store,
// and dual-store with the 3-var SSM bounds allowlist).
type cloudLaneRuntime struct {
	probe          func(context.Context, *sql.DB) (cloudread.Report, error)
	open           func(cloudread.Config, cloudread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)
	buildMux       cloudMuxBuilder

	mu            sync.Mutex
	readerBuilt   bool
	reader        *cloudReader
	readerMissing []string
	readerErr     error
	muxes         map[cloudLaneMode]http.Handler
}

var (
	cloudBootMu    sync.Mutex
	cloudBootCache = map[weak.Pointer[boot]]*cloudLaneRuntime{}
)

func cloudRuntimeFor(deps waveLaneBootDeps) *cloudLaneRuntime {
	if deps.Boot == nil {
		return newCloudLaneRuntime(deps)
	}
	wp := weak.Make(deps.Boot)
	cloudBootMu.Lock()
	defer cloudBootMu.Unlock()
	if rt, ok := cloudBootCache[wp]; ok {
		return rt
	}
	rt := newCloudLaneRuntime(deps)
	cloudBootCache[wp] = rt
	runtime.AddCleanup(deps.Boot, func(key weak.Pointer[boot]) {
		cloudBootMu.Lock()
		delete(cloudBootCache, key)
		cloudBootMu.Unlock()
	}, wp)
	return rt
}

func newCloudLaneRuntime(deps waveLaneBootDeps) *cloudLaneRuntime {
	telBuilder := deps.buildTelemetry
	if telBuilder == nil {
		telBuilder = telemetryBuilder
	}
	builder := buildCloudMux
	if unified := deps.unifiedAuth(); unified != nil {
		builder = func(mode cloudLaneMode, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
			return buildCloudMuxWithUnified(unified, mode, getenv, apiKey, db, graph, instruments, log)
		}
	}
	return &cloudLaneRuntime{
		probe:          cloudread.Probe,
		open:           cloudread.Open,
		buildTelemetry: telBuilder,
		buildMux:       builder,
		muxes:          map[cloudLaneMode]http.Handler{},
	}
}

func wireCloudInventoryWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireCloudLane(cloudModePGOnly, deps)
}

func wireCloudResourcesWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireCloudLane(cloudModeDual, deps)
}

func wireCloudSSMHostInventoryWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireCloudLane(cloudModeDualSSM, deps)
}

func wireCloudRuntimeDriftWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireCloudLane(cloudModePGOnly, deps)
}

func wireCloudLane(mode cloudLaneMode, deps waveLaneBootDeps) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	hasDSN := envPresent(deps.Getenv, cloudread.DSNEnv)
	hasGraph := mode != cloudModePGOnly && envPresent(deps.Getenv, graphread.EnvURI)
	if !hasDSN && !hasGraph {
		var missing []string
		if mode != cloudModePGOnly {
			missing = append(missing, "graph read ("+graphread.EnvURI+")")
		}
		missing = append(missing, "reader pool ("+cloudread.DSNEnv+")")
		return nil, missing, nil
	}
	if profile := deps.Getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q is unsupported; leave blank or set %q",
			g2PureQueryProfileEnv, strings.TrimSpace(profile), cloudQueryProfile)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}

	var missing []string
	var graphQuery coreserve.GraphQuery
	if mode != cloudModePGOnly {
		if envPresent(deps.Getenv, graphread.EnvURI) {
			_, enabled, err := deps.Graph.load()
			if err != nil {
				return nil, nil, err
			}
			if enabled {
				opened, err := deps.Graph.open()
				if err != nil {
					return nil, nil, err
				}
				if opened != nil {
					graphQuery = opened.QueryRunner().WithSpanName(cloudGraphSpanName)
				}
			}
		}
		if graphQuery == nil {
			missing = append(missing, "graph read ("+graphread.EnvURI+")")
		}
	}

	rt := cloudRuntimeFor(deps)
	reader, readerMissing, err := rt.resolveReader(deps)
	if err != nil {
		return nil, nil, err
	}
	missing = append(missing, readerMissing...)
	if len(missing) > 0 || reader == nil || reader.DB == nil {
		return nil, missing, nil
	}

	mux, err := rt.resolveMux(mode, deps, reader, graphQuery)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func (rt *cloudLaneRuntime) resolveReader(deps waveLaneBootDeps) (*cloudReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.readerBuilt {
		rt.readerBuilt = true
		rt.reader, rt.readerMissing, rt.readerErr = rt.buildReader(deps)
	}
	return rt.reader, rt.readerMissing, rt.readerErr
}

func (rt *cloudLaneRuntime) resolveMux(mode cloudLaneMode, deps waveLaneBootDeps, reader *cloudReader, graph coreserve.GraphQuery) (http.Handler, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if mux, ok := rt.muxes[mode]; ok {
		return mux, nil
	}
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	mux, err := rt.buildMux(mode, deps.Getenv, deps.APIKey, reader.DB, graph, reader.Instruments, log)
	if err != nil {
		return nil, err
	}
	rt.muxes[mode] = mux
	return mux, nil
}

func (rt *cloudLaneRuntime) buildReader(deps waveLaneBootDeps) (*cloudReader, []string, error) {
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !envPresent(deps.Getenv, cloudread.DSNEnv) {
		return nil, []string{"reader pool (" + cloudread.DSNEnv + ")"}, nil
	}
	cfg, err := cloudread.LoadConfig(deps.Getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + cloudread.DSNEnv + ")"}, nil
	}
	bootDeps := waveLaneBootDeps{
		Boot:           deps.Boot,
		Getenv:         deps.Getenv,
		Log:            log,
		buildTelemetry: rt.buildTelemetry,
	}
	total, err := bootDeps.reservePrimaryLinePool(cloudProbeRole, cfg.MaxConns())
	if err != nil {
		return nil, nil, err
	}
	log.Info("cloud reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", total)
	tel, owned, err := bootDeps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	countFailure, err := tel.providers.RegisterConnectFailures(cloudread.PoolName, cloudread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	db, err := rt.open(cfg, cloudread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	if deps.Boot != nil {
		deps.Boot.opened(cloudReadPoolCloser, func(context.Context) { _ = db.Close() })
	}
	if err := tel.providers.RegisterDBStats(cloudread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		if deps.Server != nil {
			deps.Server.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	if missing := probeCloudRole(context.Background(), rt.probe, log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	return &cloudReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func probeCloudRole(ctx context.Context, probe func(context.Context, *sql.DB) (cloudread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("cloud schema probe failed",
			"role", cloudProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", cloudProbeRole, reason)}
	}
	attrs := []any{
		"role", cloudProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == cloudread.VerdictCompatible {
		log.Info("cloud schema probe passed", attrs...)
		return nil
	}
	log.Warn("cloud schema probe did not pass; cloud reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		cloudProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

// cloudGateGetenv returns an empty allowlist for #202, #203, and #370: those
// handlers read zero environment variables directly (Governance derives from
// the unfiltered getenv at the mux build site).
func cloudGateGetenv(string) string { return "" }

// cloudSSMGateGetenv allowlists only the three SSM host freshness bound
// variables read by loadCoreSSMHostBounds in coreserve for #204
// (GET /api/v0/cloud/ssm-host-inventory). Every other env key reads as empty
// so unrelated coreserve sub-wirers stay inert.
func cloudSSMGateGetenv(getenv func(string) string) func(string) string {
	return func(key string) string {
		if getenv == nil {
			return ""
		}
		switch key {
		case cloudSSMMaxCaptureAgeEnv, cloudSSMMaxCrossTypeSkewEnv, cloudSSMMaxPlatformObsAgeEnv:
			return getenv(key)
		default:
			return ""
		}
	}
}

func buildCloudMux(mode cloudLaneMode, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildCloudMuxWithUnified(nil, mode, getenv, apiKey, db, graph, instruments, log)
}

func buildCloudMuxWithUnified(unified *unifiedAuthBoot, mode cloudLaneMode, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	if db == nil {
		return nil, fmt.Errorf("cloud library mux needs the reader pool")
	}
	if mode != cloudModePGOnly && graph == nil {
		return nil, fmt.Errorf("cloud dual-store library mux needs both the graph source and the reader pool")
	}
	mux, err := newCoreServeMuxWithUnified(unified, cloudMuxDeps(mode, getenv, apiKey, db, graph, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("cloud library mux: %w", err)
	}
	return mux, nil
}

func cloudMuxDeps(mode cloudLaneMode, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) coreserve.CoreServeDeps {
	gateGetenv := cloudGateGetenv
	if mode == cloudModeDualSSM {
		gateGetenv = cloudSSMGateGetenv(getenv)
	}
	var graphArg coreserve.GraphQuery
	if mode != cloudModePGOnly {
		graphArg = graph
	}
	return coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graphArg,
		GraphBackend:              cloudGraphBackend,
		GraphDriven:               false,
		Getenv:                    gateGetenv,
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   cloudQueryProfile,
	}
}
