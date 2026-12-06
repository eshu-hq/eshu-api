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
	"github.com/eshu-hq/eshu-api/internal/replatformingread"
)

const replatformingQueryProfile = coreserve.QueryProfile("production")

func replatformingLaneReader(source replatformingReaderSource) (*replatformingReader, []string, error) {
	if source == nil {
		return nil, []string{"reader pool (" + replatformingread.DSNEnv + ")"}, nil
	}
	return source()
}

// applyReplatformingCompute wires the replatforming local-compute lane
// (issues #256, #435, #436, #437) onto srv. It is PostgreSQL-only (0
// Neo4j). Flag OFF reads zero replatforming env vars and keeps core
// forwarding intact. Flag ON opens the dedicated replatforming_read
// pool, attaches the production coreserve mux only when dbReady holds,
// and leaves dbReady false on missing DSN or failed schema probe so
// flag-ON calls answer the local 503 with zero core contact and never
// hit coreserve's nil-DB panic.
func applyReplatformingCompute(srv *api.Server, getenv func(string) string, apiKey string, source replatformingReaderSource, log *slog.Logger) error {
	return applyReplatformingComputeUnified(srv, getenv, apiKey, source, nil, log)
}

func applyReplatformingComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, source replatformingReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	on := api.ReplatformingComputeEnabled(getenv)
	srv.WithReplatformingCompute(on)
	if !on {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: replatforming compute (%s): %s=%q is unsupported; leave blank or set %q",
				api.ReplatformingComputeEnvVar, g2PureQueryProfileEnv, strings.TrimSpace(profile), replatformingQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("replatforming compute is on but the lane is unconfigured",
			"flag", api.ReplatformingComputeEnvVar,
			"missing", "enforcement source (shared key)")
		return nil
	}
	reader, missing, err := replatformingLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: replatforming compute (%s): %w", api.ReplatformingComputeEnvVar, err)
	}
	dbReady := len(missing) == 0 && reader != nil && reader.DB != nil
	if !dbReady {
		if len(missing) == 0 {
			missing = []string{"reader pool (unconfigured)"}
		}
		log.Error("replatforming compute is on but the reader pool is unconfigured; routes answer local 503",
			"flag", api.ReplatformingComputeEnvVar,
			"missing", strings.Join(missing, ", "))
	}
	if dbReady {
		mux, err := buildReplatformingMuxForFlagUnified(unified, getenv, apiKey, reader.DB, reader.Instruments, log, api.ReplatformingComputeEnvVar)
		if err != nil {
			return err
		}
		srv.WithReplatformingLibrary(mux)
	}
	srv.WithReplatformingDBReady(dbReady)
	log.Info("replatforming compute lane wired",
		"flag", api.ReplatformingComputeEnvVar,
		"db_ready", dbReady,
		"library", dbReady,
		"request_budget_ms", api.ReplatformingRequestBudget.Milliseconds())
	return nil
}

// replatformingGateGetenv returns an empty allowlist: the four pinned
// replatforming handlers read zero environment variables directly
// (Governance derives from the unfiltered getenv at the build site).
func replatformingGateGetenv() func(string) string {
	return func(string) string { return "" }
}

func buildReplatformingMuxForFlag(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildReplatformingMuxForFlagUnified(nil, getenv, apiKey, db, instruments, log, flag)
}

func buildReplatformingMuxForFlagUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	if db == nil {
		return nil, fmt.Errorf("eshu-api: %s on: replatforming library mux needs the reader pool", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    replatformingGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   replatformingQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: build replatforming library mux: %w", flag, err)
	}
	return mux, nil
}
