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
	"github.com/eshu-hq/eshu-api/internal/freshnessread"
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

// applyFreshnessCompute wires the PG-only Wave 2B freshness local-compute
// lane (#226, #227, #228) with zero Neo4j dependencies when its reader
// DSN is present.
func applyFreshnessCompute(srv *api.Server, getenv func(string) string, apiKey string, source freshnessReaderSource, log *slog.Logger) error {
	return applyFreshnessComputeUnified(srv, getenv, apiKey, source, nil, log)
}

func applyFreshnessComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, source freshnessReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	if getenv == nil {
		getenv = os.Getenv
	}
	if !envPresent(getenv, freshnessread.DSNEnv) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if profile := strings.TrimSpace(getenv(g2PureQueryProfileEnv)); profile != "" && profile != string(freshnessQueryProfile) {
		return fmt.Errorf("eshu-api: freshness compute (%s=%q): freshness compute only supports the %s profile",
			g2PureQueryProfileEnv, profile, freshnessQueryProfile)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("freshness compute lane is unconfigured",
			"missing", "enforcement source (shared key)")
		return nil
	}
	reader, missing, err := freshnessLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: freshness compute: %w", err)
	}
	dbReady := len(missing) == 0 && reader != nil
	if !dbReady {
		log.Error("freshness compute reader pool is unconfigured; routes answer local 503",
			"missing", strings.Join(missing, ", "))
	} else {
		mux, err := buildFreshnessMuxUnified(unified, getenv, apiKey, reader.DB, reader.Instruments, log, "freshness")
		if err != nil {
			return err
		}
		srv.WithFreshnessComputeLibrary(mux)
	}
	srv.WithFreshnessDBReady(dbReady)
	log.Info("freshness compute lane wired",
		"db_ready", dbReady,
		"library", dbReady,
		"request_budget_ms", api.FreshnessRequestBudget.Milliseconds())
	return nil
}

func buildFreshnessMuxUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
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
		return nil, fmt.Errorf("eshu-api: %s: freshness library mux: %w", lane, err)
	}
	return mux, nil
}
