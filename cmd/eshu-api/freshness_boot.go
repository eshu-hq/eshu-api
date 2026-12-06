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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	freshnessQueryProfile     = coreserve.QueryProfile("production")
	freshnessLedgerReadEnvVar = "ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED"
)

// freshnessGateGetenv forwards only the Option A ledger-read flag into
// the pinned coreserve mux so ESHU_QUERY_PROFILE and every unrelated env
// key remain unreachable inside the freshness handlers.
func freshnessGateGetenv(getenv func(string) string) func(string) string {
	return func(key string) string {
		if key == freshnessLedgerReadEnvVar && getenv != nil {
			return getenv(freshnessLedgerReadEnvVar)
		}
		return ""
	}
}

// applyFreshnessCompute reads ESHU_API_FRESHNESS_COMPUTE once at boot and
// wires the PG-only Wave 2B freshness local-compute lane (#226, #227,
// #228) with zero Neo4j dependencies.
func applyFreshnessCompute(srv *api.Server, getenv func(string) string, apiKey string, source freshnessReaderSource, log *slog.Logger) error {
	return applyFreshnessComputeUnified(srv, getenv, apiKey, source, nil, log)
}

func applyFreshnessComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, source freshnessReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	if getenv == nil {
		getenv = os.Getenv
	}
	on := api.FreshnessComputeEnabled(getenv)
	srv.WithFreshnessCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if profile := strings.TrimSpace(getenv(g2PureQueryProfileEnv)); profile != "" && profile != string(freshnessQueryProfile) {
		return fmt.Errorf("eshu-api: %s (%s=%q): freshness compute only supports the %s profile",
			api.FreshnessComputeEnvVar, g2PureQueryProfileEnv, profile, freshnessQueryProfile)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("freshness compute is on but the lane is unconfigured",
			"flag", api.FreshnessComputeEnvVar,
			"missing", "enforcement source (shared key)")
		return nil
	}
	reader, missing, err := freshnessLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: freshness compute (%s): %w", api.FreshnessComputeEnvVar, err)
	}
	dbReady := len(missing) == 0
	if !dbReady {
		log.Error("freshness compute is on but the reader pool is unconfigured; routes answer local 503",
			"flag", api.FreshnessComputeEnvVar,
			"missing", strings.Join(missing, ", "))
	} else {
		mux, err := buildFreshnessMuxUnified(unified, getenv, apiKey, reader.DB, reader.Instruments, log, api.FreshnessComputeEnvVar)
		if err != nil {
			return err
		}
		srv.WithFreshnessComputeLibrary(mux)
	}
	srv.WithFreshnessDBReady(dbReady)
	log.Info("freshness compute lane wired",
		"flag", api.FreshnessComputeEnvVar,
		"db_ready", dbReady,
		"library", dbReady,
		"request_budget_ms", api.FreshnessRequestBudget.Milliseconds())
	return nil
}

func buildFreshnessMuxUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    freshnessGateGetenv(getenv),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		GovernanceAudit:           nil,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, true),
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   freshnessQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: freshness library mux: %w", flag, err)
	}
	return mux, nil
}
