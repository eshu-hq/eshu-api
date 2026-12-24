// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	manifestProbeRole    = "manifest reader"
	manifestQueryProfile = localquery.QueryProfile("production")
	manifestQueryEnv     = "ESHU_QUERY_PROFILE"
)

func init() {
	registerWaveLaneWirer(api.WaveLaneManifest, wireManifestCompute)
}

type manifestWireSeams struct {
	buildMux func(func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error)
}

func defaultManifestWireSeams() manifestWireSeams {
	return manifestWireSeams{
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
		seams.buildMux = func(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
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
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	if !envPresent(deps.Getenv, pgpools.ReadDSNEnv) {
		return nil, []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}, nil
	}
	if profile := deps.Getenv(manifestQueryEnv); !manifestQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q in eshu-api's environment; the manifest lane answers as the production profile only (unset it or set production)",
			manifestQueryEnv, profile)
	}
	db, missing := deps.Boot.pgRead()
	if len(missing) > 0 {
		return nil, missing, nil
	}
	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	if owned && deps.Server != nil {
		deps.Server.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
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

func buildManifestMux(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildManifestMuxWithUnified(nil, getenv, apiKey, db, instruments, log)
}

func buildManifestMuxWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, manifestMuxDeps(getenv, apiKey, db, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("manifest library mux: %w", err)
	}
	return mux, nil
}

func manifestMuxDeps(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) localquery.CoreServeDeps {
	return localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   manifestQueryProfile,
	}
}
