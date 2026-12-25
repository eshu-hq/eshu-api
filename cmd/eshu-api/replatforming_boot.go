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

const replatformingQueryProfile = localquery.QueryProfile("production")

func replatformingLaneReader(source replatformingReaderSource) (*replatformingReader, []string, error) {
	if source == nil {
		return nil, []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}, nil
	}
	return source()
}

// applyReplatformingCompute wires the replatforming local-compute lane
// (issues #256, #435, #436, #437) onto srv when its reader DSN is
// present. It is PostgreSQL-only (0 Neo4j).
func applyReplatformingCompute(srv *api.Server, getenv func(string) string, apiKey string, source replatformingReaderSource, log *slog.Logger) error {
	return applyReplatformingComputeUnified(srv, getenv, apiKey, source, nil, log)
}

func applyReplatformingComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, source replatformingReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	if !envPresent(getenv, pgpools.ReadDSNEnv) {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: replatforming compute: %s=%q is unsupported; leave blank or set %q",
				g2PureQueryProfileEnv, strings.TrimSpace(profile), replatformingQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("replatforming compute lane is unconfigured",
			"missing", "enforcement source (shared key)")
		return nil
	}
	reader, missing, err := replatformingLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: replatforming compute: %w", err)
	}
	dbReady := len(missing) == 0 && reader != nil && reader.DB != nil
	if !dbReady {
		if len(missing) == 0 {
			missing = []string{"reader pool (unconfigured)"}
		}
		log.Error("replatforming compute reader pool is unconfigured; routes answer local 503",
			"missing", strings.Join(missing, ", "))
	}
	if dbReady {
		mux, err := buildReplatformingMuxForFlagUnified(unified, getenv, apiKey, reader.DB, reader.Instruments, log, "replatforming")
		if err != nil {
			return err
		}
		srv.WithReplatformingLibrary(mux)
	}
	srv.WithReplatformingDBReady(dbReady)
	log.Info("replatforming compute lane wired",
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

func buildReplatformingMuxForFlag(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	return buildReplatformingMuxForFlagUnified(nil, getenv, apiKey, db, instruments, log, lane)
}

func buildReplatformingMuxForFlagUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	if db == nil {
		return nil, fmt.Errorf("eshu-api: %s: replatforming library mux needs the reader pool", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    replatformingGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   replatformingQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: build replatforming library mux: %w", lane, err)
	}
	return mux, nil
}
