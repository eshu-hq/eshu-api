// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

// CI/CD boot (epic #69, issues #199 run-correlations, #200
// run-correlations/count, #201 run-correlations/inventory; census
// docs/decisions/ci-cd-census.md): builds the CI/CD coreserve library
// mux over the probed cohesive read pool (zero Neo4j handles),
// only when dbReady holds so the nil-DB 500/404 degradation paths are
// unreachable.
//
// ScopedTokenResolver stays nil (shared-key carve-out behind d4ReadGate;
// foreign credentials relay explicitly to core) and GovernanceAudit stays
// nil (no read-authz audit writes on the local lane).

const cicdQueryProfile = localquery.QueryProfile("production")

// applyCICDCompute wires the CI/CD lane inside applyWave5Lanes when its
// reader DSN is present.
func applyCICDCompute(srv *api.Server, getenv func(string) string, apiKey string, source cicdReaderSource, log *slog.Logger) error {
	return applyCICDComputeUnified(srv, getenv, apiKey, source, nil, log)
}

func applyCICDComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, source cicdReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	if !envPresent(getenv, pgpools.ReadDSNEnv) {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: cicd compute: %s=%q is unsupported; leave blank or set %q",
				g2PureQueryProfileEnv, strings.TrimSpace(profile), cicdQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("cicd compute lane is unconfigured",
			"missing", "enforcement source (shared key)")
		return nil
	}
	reader, missing, err := cicdLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: cicd compute: %w", err)
	}
	dbReady := len(missing) == 0 && reader != nil
	if !dbReady {
		log.Error("cicd compute reader pool is unconfigured; routes answer local 503",
			"missing", strings.Join(missing, ", "))
	}
	if dbReady {
		mux, err := buildCICDMuxForFlagUnified(unified, getenv, apiKey, reader.DB, reader.Instruments, log, "cicd")
		if err != nil {
			return err
		}
		srv.WithCICDLibrary(mux)
	}
	srv.WithCICDDBReady(dbReady)
	log.Info("cicd compute lane wired",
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

func buildCICDMuxForFlag(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	return buildCICDMuxForFlagUnified(nil, getenv, apiKey, db, instruments, log, lane)
}

func buildCICDMuxForFlagUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	if db == nil {
		return nil, fmt.Errorf("eshu-api: %s: cicd library mux needs the reader pool", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    cicdGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   cicdQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: cicd library mux: %w", lane, err)
	}
	return mux, nil
}
