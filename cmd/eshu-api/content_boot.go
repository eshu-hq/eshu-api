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

// Content boot (epic eshu-hq/eshu-api#69 content section, #400-#406;
// binding ruling on #69, comment 7397169629; census
// docs/decisions/content-census.md). The content lane builds its own
// coreserve.NewCoreServeMux over the dedicated content reader pool
// (content_reader_boot.go): Graph nil (no content leg reads the graph),
// GovernanceAudit nil (the local lane appends no read-authz audit rows),
// the production profile core-api runs, and a getenv that mirrors only
// the local embedder. Scoped resolution is excluded: scoped tokens,
// OIDC bearers, and session cookies keep relaying at the wave gates, so
// the mux judges only the shared key.

// contentEmbedderEnv is the one variable the content mux mirrors from
// dest's environment: core's content handler builds its hybrid reranker
// from it (searchembedruntime.ConfigFromEnv at the pinned parent).
const contentEmbedderEnv = "ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER"

// contentProviderProfilesEnv is the governed provider-profile registry.
// It is never passed to the mux; a non-empty value turns the two
// semantic searches (files, entities) into the local 503.
const contentProviderProfilesEnv = "ESHU_SEMANTIC_PROVIDER_PROFILES_JSON"

// contentQueryProfile is the profile core-api runs in deployment.
const contentQueryProfile = coreserve.QueryProfile("production")

// contentMuxBuilder builds the content library mux. getenv is dest's
// unfiltered environment (Governance derives from it); the builder
// filters what the mux itself may read. db is the probed content pool.
type contentMuxBuilder func(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error)

// applyContentCompute reads the seven content compute flags once at
// boot and wires the lane. It runs after the repositories reader; its
// pool joins the primary line as the twelfth and last term, so its
// joint check is the final full-sum validation.
//
//   - Every flag OFF (default): only the seven flags are read; the
//     pool source and the mux builder are never called, and every
//     content route keeps its core forward byte-for-byte.
//   - Any flag ON with an invalid embedder value refuses the boot
//     before any pool opens (the library would refuse the same value
//     at mux build).
//   - ON with no shared key: no enforcement source (scoped resolution
//     is excluded), so one error-level line names it, nothing opens,
//     and the ON routes answer the local 503.
//   - ON with a provider-profile registry: one error-level line; files
//     and entities search answer the local 503, the other routes are
//     unaffected, and the registry never reaches the mux.
//   - ON asks source: invalid reader configuration or a primary-line
//     overflow refuses the boot; a missing piece (no DSN, a probe that
//     did not pass) logs one error-level line and builds no mux, so
//     every ON route answers the local 503, never a forward. With the
//     reader, build runs over its pool.
//
// Values are never logged.
func applyContentCompute(srv *api.Server, getenv func(string) string, apiKey string, source contentReaderSource, build contentMuxBuilder, log *slog.Logger) error {
	srv.WithContentComputeFlags(getenv)
	if !api.AnyContentComputeEnabled(getenv) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !contentEmbedderValid(getenv(contentEmbedderEnv)) {
		return fmt.Errorf("eshu-api: content compute: invalid %s (want unset, hash, local_hash, or auto_hash)", contentEmbedderEnv)
	}
	if apiKey == "" {
		log.Error("content compute is on but the lane is unconfigured; ON routes answer the local 503",
			"missing", "enforcement source (shared key)")
		return nil
	}
	providerProfiles := strings.TrimSpace(getenv(contentProviderProfilesEnv)) != ""
	if providerProfiles {
		srv.WithContentProviderProfiles(true)
		log.Error("content compute is on with governed semantic provider profiles; files and entities search answer the local 503",
			"env", contentProviderProfilesEnv)
	}
	reader, missing, err := contentLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: content compute: %w", err)
	}
	if len(missing) > 0 {
		log.Error("content compute is on but the content reads are unconfigured; ON routes answer the local 503",
			"missing", strings.Join(missing, ", "))
		log.Info("content compute lane wired", "library_ready", false, "provider_profiles", providerProfiles)
		return nil
	}
	mux, err := build(getenv, apiKey, reader.DB, reader.Instruments, log)
	if err != nil {
		return fmt.Errorf("eshu-api: content compute: %w", err)
	}
	srv.WithContentLibrary(mux)
	log.Info("content compute lane wired",
		"library_ready", true,
		"provider_profiles", providerProfiles,
		"request_budget_ms", api.ContentRequestBudget.Milliseconds())
	return nil
}

// contentEmbedderValid reports whether value is an embedder the pinned
// library accepts with no provider profiles: unset, hash, local_hash,
// or auto_hash, after trimming (searchembedruntime.ConfigFromEnv;
// TestContentEmbedderValidMatchesCore pins the agreement).
func contentEmbedderValid(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "hash", "local_hash", "auto_hash":
		return true
	}
	return false
}

// contentGateGetenv is the getenv the content mux may read: the local
// embedder and nothing else. Everything else the mux needs is passed
// explicitly; the provider-profile registry, the content search budget
// (core-api does not apply it either), and every credential stay
// withheld.
func contentGateGetenv(getenv func(string) string) func(string) string {
	return func(key string) string {
		if key != contentEmbedderEnv {
			return ""
		}
		return getenv(key)
	}
}

// buildContentMux is the production contentMuxBuilder: the pinned
// NewCoreServeMux over the content pool with Graph nil, GovernanceAudit
// nil, the production profile, Governance from the unfiltered getenv,
// and the shared key as the only enforcement source.
func buildContentMux(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    contentGateGetenv(getenv),
		APIKey:                    apiKey,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   contentQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("content library mux: %w", err)
	}
	return mux, nil
}
