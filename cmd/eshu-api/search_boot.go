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

const (
	searchEmbedderEnv       = "ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER"
	searchProviderProfiles  = "ESHU_SEMANTIC_PROVIDER_PROFILES_JSON"
	searchQueryProfileEnv   = "ESHU_QUERY_PROFILE"
	searchProductionProfile = coreserve.QueryProfile("production")
)

type searchMuxBuilder func(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error)

// applySemanticSearchCompute reads ESHU_API_SEMANTIC_SEARCH_COMPUTE once at
// boot. When OFF, it touches nothing else and leaves /api/v0/search/semantic
// forwarding to core. When ON, it validates the local embedder and query
// profile, enforces the provider-profiles guard, opens and probes searchread,
// and mounts the pinned coreserve library mux over searchGateGetenv.
func applySemanticSearchCompute(srv *api.Server, getenv func(string) string, apiKey string, source searchReaderSource, build searchMuxBuilder, log *slog.Logger) error {
	return applySemanticSearchComputeUnified(srv, getenv, apiKey, source, build, nil, log)
}

func applySemanticSearchComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, source searchReaderSource, build searchMuxBuilder, unified *unifiedAuthBoot, log *slog.Logger) error {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	on := api.SemanticSearchComputeEnabled(getenv)
	srv.WithSemanticSearchCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !searchEmbedderValid(getenv(searchEmbedderEnv)) {
		return fmt.Errorf("eshu-api: semantic search compute: invalid %s (want unset, hash, local_hash, or auto_hash)", searchEmbedderEnv)
	}
	if profile := getenv(searchQueryProfileEnv); !searchQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: semantic search compute: %s=%q in eshu-api's environment; semantic search answers as the production profile only (unset it or set production, and run core-api on production)", searchQueryProfileEnv, profile)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("semantic search compute is on but there is no shared key; nothing opens and /api/v0/search/semantic answers 401",
			"missing", "enforcement source (shared key)")
		return nil
	}
	if searchProviderProfilesBlocked(getenv) {
		srv.WithSemanticSearchProviderProfilesBlocked(true)
		log.Error("semantic search compute is on with governed semantic provider profiles and no local embedder; /api/v0/search/semantic answers a uniform local 503 without opening the mux (set "+searchEmbedderEnv+" to auto_hash on both deployments)",
			"env", searchProviderProfiles)
		return nil
	}
	reader, missing, err := searchLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: semantic search compute: %w", err)
	}
	if len(missing) > 0 {
		srv.WithSemanticSearchDBReady(false)
		log.Error("semantic search compute is on but the search reads are unconfigured; /api/v0/search/semantic answers the local 503",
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
// coreserve.NewCoreServeMux, withholding ESHU_SEMANTIC_PROVIDER_PROFILES_JSON,
// provider profile IDs, source policies, and credentials.
func searchGateGetenv(getenv func(string) string) func(string) string {
	return func(key string) string {
		if key != searchEmbedderEnv || getenv == nil {
			return ""
		}
		return getenv(key)
	}
}

func buildSearchMux(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildSearchMuxWithUnified(nil, getenv, apiKey, db, instruments, log)
}

func searchMuxWithUnified(unified *unifiedAuthBoot) searchMuxBuilder {
	return func(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
		return buildSearchMuxWithUnified(unified, getenv, apiKey, db, instruments, log)
	}
}

func buildSearchMuxWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, searchMuxDeps(getenv, apiKey, db, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("search library mux: %w", err)
	}
	return mux, nil
}

func searchMuxDeps(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) coreserve.CoreServeDeps {
	return coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    searchGateGetenv(getenv),
		APIKey:                    apiKey,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   searchProductionProfile,
	}
}
