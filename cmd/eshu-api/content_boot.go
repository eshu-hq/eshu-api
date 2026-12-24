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
	"github.com/eshu-hq/eshu-api/internal/contentread"
)

// Content boot (epic eshu-hq/eshu-api#69 content section, #400-#406;
// binding ruling on #69, comment 7397169629, and its amendment, comment
// 7397641178; census docs/decisions/content-census.md). The content
// lane builds its own coreserve.NewCoreServeMux over the dedicated
// content reader pool (content_reader_boot.go): Graph nil (no content
// leg reads the graph), GovernanceAudit nil (the local lane appends no
// read-authz audit rows), no scoped-token or browser-session resolver,
// the production profile core-api runs, and a getenv that mirrors only
// the local embedder. Scoped resolution is excluded: scoped tokens,
// OIDC bearers, and session cookies keep relaying at the wave gates, so
// the mux judges only the shared key and performs no identity lookup.
// That is the amendment's carve-out: core-api looks the shared key up
// in its scoped-token chain first, so while its identity store is
// unavailable or erroring, or when the key is also an issued scoped
// token, core and the local lane answer differently, and parity claims
// exclude those three cases.

// contentEmbedderEnv is the one variable the content mux mirrors from
// dest's environment: core's content handler builds its hybrid reranker
// from it (searchembedruntime.ConfigFromEnv at the pinned parent).
const contentEmbedderEnv = "ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER"

// contentProviderProfilesEnv is the governed provider-profile registry.
// It is never passed to the mux. A non-empty value with the embedder
// unset or blank turns flipped ON files and entities search routes
// into the local 503: there core would rerank through a governed
// profile the local mux cannot see. An unflipped route keeps the
// forward. With hash, local_hash, or auto_hash both searches are
// served whatever the registry holds.
const contentProviderProfilesEnv = "ESHU_SEMANTIC_PROVIDER_PROFILES_JSON"

// contentQueryProfile is the only profile the content mux answers as;
// core-api must run it too (ESHU_QUERY_PROFILE unset or production on
// core-api). The mux never reads ESHU_QUERY_PROFILE (contentGateGetenv
// withholds it). eshu-api cannot see core's environment, so that is an
// enablement condition; the boot checks only its own: with a content
// flag on, contentQueryProfileEnv neither blank nor production refuses.
const contentQueryProfile = coreserve.QueryProfile("production")

// contentQueryProfileEnv is the query-profile variable the boot checks
// in eshu-api's own environment when a content flag is on.
const contentQueryProfileEnv = "ESHU_QUERY_PROFILE"

// contentMuxBuilder builds the content library mux. getenv is dest's
// unfiltered environment (Governance derives from it); the builder
// filters what the mux itself may read. db is the probed content pool.
type contentMuxBuilder func(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error)

// applyContentCompute reads the seven content compute flags once at
// boot and wires the lane. It runs after the package-registry reader
// and before the semantic search, Wave 2 manifest/correlations/incident,
// codeowners, and compare lanes; its pool joins the primary line as the
// fourteenth term, so its joint check validates the fourteen-term
// prefix ahead of search (fifteenth), work-item evidence (sixteenth),
// service-catalog (seventeenth), Wave 2 manifest (eighteenth), Wave 2
// correlations (nineteenth), Wave 2 incident (twentieth), codeowners
// (twenty-first), and compare (twenty-second and final full-sum
// validation).
//
//   - Every flag OFF (default): only the seven flags are read; the
//     pool source and the mux builder are never called, and every
//     content route keeps its core forward byte-for-byte.
//   - Any flag ON with an invalid embedder value refuses the boot
//     before the content pool opens (the library would refuse the same
//     value at mux build).
//   - Any flag ON with ESHU_QUERY_PROFILE in eshu-api's environment
//     neither blank nor production (after trimming) refuses the boot
//     before the content pool opens: the content mux answers as
//     production only. The error names the value; it is a profile
//     name, not a credential.
//   - ON with no shared key: no enforcement source (scoped resolution
//     is excluded), so one error-level line names it and nothing
//     opens. The wave gates answer 401 on every content route,
//     flipped or not: no local 503 and no forward.
//   - ON with a non-empty provider-profile registry and the embedder
//     unset or blank: one error-level line; flipped ON files and
//     entities search answer the local 503, the other routes are unaffected. The
//     registry never reaches the mux in any case.
//   - ON asks source: invalid reader configuration or a primary-line
//     overflow refuses the boot; a missing piece (no DSN, a probe that
//     did not pass) logs one error-level line and builds no mux, so
//     every flipped ON route answers the local 503, never a forward; a
//     route whose leaf has not merged keeps the core forward. With the
//     reader, build runs over its pool.
//
// Values are never logged; the query-profile refusal is the one error
// that quotes its value.
func applyContentCompute(srv *api.Server, getenv func(string) string, apiKey string, source contentReaderSource, build contentMuxBuilder, log *slog.Logger) error {
	return applyContentComputeUnified(srv, getenv, apiKey, source, build, nil, log)
}

func applyContentComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, source contentReaderSource, build contentMuxBuilder, unified *unifiedAuthBoot, log *slog.Logger) error {
	if !envPresent(getenv, contentread.DSNEnv) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !contentEmbedderValid(getenv(contentEmbedderEnv)) {
		return fmt.Errorf("eshu-api: content compute: invalid %s (want unset, hash, local_hash, or auto_hash)", contentEmbedderEnv)
	}
	if profile := getenv(contentQueryProfileEnv); !contentQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: content compute: %s=%q in eshu-api's environment; the content lane answers as the production profile only (unset it or set production, and run core-api on production)", contentQueryProfileEnv, profile)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("content compute lane is unconfigured; there is no shared key; nothing opens and every content route answers 401",
			"lane", "content",
			"missing", "enforcement source (shared key)")
		return nil
	}
	semanticRefused := contentSemanticSearchRefused(getenv)
	if semanticRefused {
		srv.WithContentProviderProfiles(true)
		log.Error("content compute has governed semantic provider profiles and no local embedder; files and entities search routes answer the local 503 (set "+contentEmbedderEnv+" to auto_hash on both deployments)",
			"lane", "content",
			"env", contentProviderProfilesEnv)
	}
	reader, missing, err := contentLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: content compute: %w", err)
	}
	if len(missing) > 0 {
		log.Error("content reads are unconfigured; content routes answer the local 503",
			"lane", "content",
			"missing", strings.Join(missing, ", "))
		log.Info("content compute lane wired", "lane", "content", "library_ready", false, "semantic_search_refused", semanticRefused)
		return nil
	}
	mux, err := build(getenv, apiKey, reader.DB, reader.Instruments, log)
	if err != nil {
		return fmt.Errorf("eshu-api: content compute: %w", err)
	}
	srv.WithContentLibrary(mux)
	log.Info("content compute lane wired",
		"lane", "content",
		"library_ready", true,
		"semantic_search_refused", semanticRefused,
		"request_budget_ms", api.ContentRequestBudget.Milliseconds())
	return nil
}

// contentQueryProfileValid reports whether value, after trimming, is
// blank or the production profile the content mux answers as.
func contentQueryProfileValid(value string) bool {
	switch strings.TrimSpace(value) {
	case "", string(contentQueryProfile):
		return true
	}
	return false
}

// contentSemanticSearchRefused reports the amended rule: the governed
// provider-profile registry is non-empty and the local embedder is
// unset or blank, both after trimming. Values are never logged.
func contentSemanticSearchRefused(getenv func(string) string) bool {
	return strings.TrimSpace(getenv(contentProviderProfilesEnv)) != "" &&
		strings.TrimSpace(getenv(contentEmbedderEnv)) == ""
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
// NewCoreServeMux over contentMuxDeps.
func buildContentMux(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildContentMuxWithUnified(nil, getenv, apiKey, db, instruments, log)
}

func contentMuxWithUnified(unified *unifiedAuthBoot) contentMuxBuilder {
	return func(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
		return buildContentMuxWithUnified(unified, getenv, apiKey, db, instruments, log)
	}
}

func buildContentMuxWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, contentMuxDeps(getenv, apiKey, db, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("content library mux: %w", err)
	}
	return mux, nil
}

// contentMuxDeps is the content mux wiring: the content pool, Graph
// nil, GovernanceAudit nil, no scoped-token or browser-session
// resolver (the carve-out), the production profile, Governance from the
// unfiltered getenv, and the shared key as the only enforcement source.
func contentMuxDeps(getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) coreserve.CoreServeDeps {
	return coreserve.CoreServeDeps{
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
	}
}
