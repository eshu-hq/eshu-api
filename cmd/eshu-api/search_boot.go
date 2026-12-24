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

const (
	searchEmbedderEnv       = "ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER"
	searchProviderProfiles  = "ESHU_SEMANTIC_PROVIDER_PROFILES_JSON"
	searchQueryProfileEnv   = "ESHU_QUERY_PROFILE"
	searchProductionProfile = localquery.QueryProfile("production")
)

type searchMuxBuilder func(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error)

// applySemanticSearchCompute wires local compute for /api/v0/search/semantic
// when the cohesive read pool (ESHU_API_READ_DSN) is present: validates the
// local embedder and query profile, enforces the provider-profiles guard,
// resolves the probed shared read pool, and mounts the pinned coreserve
// library mux over searchGateGetenv.
func applySemanticSearchCompute(srv *api.Server, getenv func(string) string, apiKey string, source searchReaderSource, build searchMuxBuilder, log *slog.Logger) error {
	return applySemanticSearchComputeUnified(srv, getenv, apiKey, source, build, nil, log)
}

func applySemanticSearchComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, source searchReaderSource, build searchMuxBuilder, unified *unifiedAuthBoot, log *slog.Logger) error {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if !envPresent(getenv, pgpools.ReadDSNEnv) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !searchEmbedderValid(getenv(searchEmbedderEnv)) {
		return fmt.Errorf("eshu-api: semantic search compute: invalid %s (want unset, hash, local_hash, or auto_hash)", searchEmbedderEnv)
	}
	if profile := getenv(searchQueryProfileEnv); !searchQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: semantic search compute: %s=%q in eshu-api's environment; semantic search answers as the production profile only (unset it or set production)", searchQueryProfileEnv, profile)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("semantic search compute has no shared key; nothing opens and /api/v0/search/semantic answers 401",
			"missing", "enforcement source (shared key)")
		return nil
	}
	if searchProviderProfilesBlocked(getenv) {
		srv.WithSemanticSearchProviderProfilesBlocked(true)
		log.Error("semantic search compute has governed semantic provider profiles and no local embedder; /api/v0/search/semantic answers a uniform local 503 without opening the mux (set "+searchEmbedderEnv+" to auto_hash)",
			"env", searchProviderProfiles)
		return nil
	}
	reader, missing, err := searchLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: semantic search compute: %w", err)
	}
	if len(missing) > 0 {
		srv.WithSemanticSearchDBReady(false)
		log.Error("semantic search compute reads are unconfigured; /api/v0/search/semantic answers the local 503",
			"missing", strings.Join(missing, ", "))
		log.Info("semantic search compute lane wired", "library_ready", false)
		return nil
	}
	mux, err := build(getenv, apiKey, reader.DB, reader.Instruments, log)
	if err != nil {
		return fmt.Errorf("eshu-api: semantic search compute: %w", err)
	}
	srv.WithSemanticSearchLibrary(mux).WithSemanticSearchDBReady(true)
	log.Info("semantic search compute lane wired", "library_ready", true)
	return nil
}

func searchEmbedderValid(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "hash", "local_hash", "auto_hash":
		return true
	default:
		return false
	}
}

func searchQueryProfileValid(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "production":
		return true
	default:
		return false
	}
}

func searchProviderProfilesBlocked(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	return strings.TrimSpace(getenv(searchProviderProfiles)) != "" &&
		strings.TrimSpace(getenv(searchEmbedderEnv)) == ""
}

// searchGateGetenv allowlists ONLY ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER into
// localquery.NewCoreServeMux, withholding ESHU_SEMANTIC_PROVIDER_PROFILES_JSON,
// provider profile IDs, source policies, and credentials.
func searchGateGetenv(getenv func(string) string) func(string) string {
	return func(key string) string {
		if key != searchEmbedderEnv || getenv == nil {
			return ""
		}
		return getenv(key)
	}
}

func buildSearchMux(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildSearchMuxWithUnified(nil, getenv, apiKey, db, instruments, log)
}

func searchMuxWithUnified(unified *unifiedAuthBoot) searchMuxBuilder {
	return func(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
		return buildSearchMuxWithUnified(unified, getenv, apiKey, db, instruments, log)
	}
}

func buildSearchMuxWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, searchMuxDeps(getenv, apiKey, db, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("search library mux: %w", err)
	}
	return mux, nil
}

func searchMuxDeps(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) localquery.CoreServeDeps {
	return localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    searchGateGetenv(getenv),
		APIKey:                    apiKey,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   searchProductionProfile,
	}
}
