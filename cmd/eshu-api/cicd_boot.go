// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// CI/CD boot (epic #69, issues #199 run-correlations, #200
// run-correlations/count, #201 run-correlations/inventory; census
// docs/decisions/ci-cd-census.md): builds the CI/CD coreserve library
// mux over the probed internal/cicdread pool (zero Neo4j handles),
// only when dbReady holds so the nil-DB 500/404 degradation paths are
// unreachable.
//
// ScopedTokenResolver stays nil (shared-key carve-out behind d4ReadGate;
// foreign credentials relay explicitly to core) and GovernanceAudit stays
// nil (no read-authz audit writes on the local lane).

const cicdQueryProfile = coreserve.QueryProfile("production")

// applyCICDCompute reads ESHU_API_CICD_COMPUTE once at boot and wires the
// lane inside applyWave5Lanes.
func applyCICDCompute(srv *api.Server, getenv func(string) string, apiKey string, source cicdReaderSource, log *slog.Logger) error {
	return applyCICDComputeUnified(srv, getenv, apiKey, source, nil, log)
}

func applyCICDComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, source cicdReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	on := api.CICDComputeEnabled(getenv)
	srv.WithCICDCompute(on)
	if !on {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: cicd compute (%s): %s=%q is unsupported; leave blank or set %q",
				api.CICDComputeEnvVar, g2PureQueryProfileEnv, strings.TrimSpace(profile), cicdQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("cicd compute is on but the lane is unconfigured",
			"flag", api.CICDComputeEnvVar,
			"missing", "enforcement source (shared key)")
		return nil
	}
	reader, missing, err := cicdLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: cicd compute (%s): %w", api.CICDComputeEnvVar, err)
	}
	dbReady := len(missing) == 0
	if !dbReady {
		log.Error("cicd compute is on but the reader pool is unconfigured; routes answer local 503",
			"flag", api.CICDComputeEnvVar,
			"missing", strings.Join(missing, ", "))
	}
	if dbReady {
		mux, err := buildCICDMuxForFlagUnified(unified, getenv, apiKey, reader.DB, reader.Instruments, log, api.CICDComputeEnvVar)
		if err != nil {
			return err
		}
		srv.WithCICDLibrary(mux)
	}
	srv.WithCICDDBReady(dbReady)
	log.Info("cicd compute lane wired",
		"flag", api.CICDComputeEnvVar,
		"db_ready", dbReady,
		"library", dbReady,
		"request_budget_ms", api.CICDRequestBudget.Milliseconds())
	return nil
}

// cicdGateGetenv returns an empty allowlist: the three pinned D4 cicd
// handlers read zero environment variables directly (Governance derives
// from the unfiltered getenv at the build site).
func cicdGateGetenv() func(string) string {
	return func(string) string { return "" }
}

func buildCICDMuxForFlag(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildCICDMuxForFlagUnified(nil, getenv, apiKey, db, instruments, log, flag)
}

func buildCICDMuxForFlagUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	if db == nil {
		return nil, fmt.Errorf("eshu-api: %s on: cicd library mux needs the reader pool", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    cicdGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   cicdQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: cicd library mux: %w", flag, err)
	}
	return mux, nil
}
