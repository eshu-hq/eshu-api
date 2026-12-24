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

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	semanticQueryEnv     = g2PureQueryProfileEnv
	semanticQueryProfile = localquery.QueryProfile("production")
)

func init() {
	registerWaveLaneWirer(api.WaveLaneSemanticCodeHints, wireSemanticCodeHintsCompute)
	registerWaveLaneWirer(api.WaveLaneSemanticDocumentationObservations, wireSemanticDocumentationObservationsCompute)
}

type (
	semanticReadFn     func(findingsReaderSource) (*findingsReader, []string, error)
	semanticMuxBuildFn func(func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error)
)

// wireSemanticCodeHintsCompute is the Wave 2 lane wirer for
// GET /api/v0/semantic/code-hints (#274). It reuses b.findingsReader
// lazily with +0 grants and +0 poolbudget terms.
func wireSemanticCodeHintsCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireSemanticComputeWith(deps, findingsLaneReader, semanticMuxBuilderWithUnified(deps.unifiedAuth()))
}

// wireSemanticDocumentationObservationsCompute is the Wave 2 lane wirer
// for GET /api/v0/semantic/documentation-observations (#275). It shares
// b.findingsReader lazily with findings lanes and code-hints.
func wireSemanticDocumentationObservationsCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireSemanticComputeWith(deps, findingsLaneReader, semanticMuxBuilderWithUnified(deps.unifiedAuth()))
}

func semanticMuxBuilderWithUnified(unified *unifiedAuthBoot) semanticMuxBuildFn {
	if unified == nil {
		return buildSemanticMux
	}
	return func(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
		mux, err := newCoreServeMuxWithUnified(unified, semanticMuxDeps(getenv, apiKey, db, instruments, log))
		if err != nil {
			return nil, fmt.Errorf("semantic evidence library mux: %w", err)
		}
		return semanticV1RewriteHandler(mux), nil
	}
}

func wireSemanticComputeWith(deps waveLaneBootDeps, readFn semanticReadFn, buildMux semanticMuxBuildFn) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	if !envPresent(deps.Getenv, pgpools.ReadDSNEnv) {
		return nil, []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}, nil
	}
	if profile := deps.Getenv(semanticQueryEnv); !g2PureQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q in eshu-api's environment; the semantic evidence lanes answer as the production profile only (unset it or set production)",
			semanticQueryEnv, profile)
	}

	var source findingsReaderSource
	if deps.Boot != nil && deps.Boot.findingsReader != nil {
		source = deps.Boot.findingsReader.source
	}
	reader, missing, err := readFn(source)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}

	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	if owned && deps.Server != nil {
		deps.Server.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	instruments := reader.Instruments
	if instruments == nil && tel != nil {
		instruments = tel.instruments
	}

	mux, err := buildMux(deps.Getenv, deps.APIKey, reader.DB, instruments, deps.Log)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func buildSemanticMux(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := localquery.NewCoreServeMux(semanticMuxDeps(getenv, apiKey, db, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("semantic evidence library mux: %w", err)
	}
	return semanticV1RewriteHandler(mux), nil
}

func semanticMuxDeps(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) localquery.CoreServeDeps {
	return localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		GraphDriven:               false,
		GraphBackend:              "",
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   semanticQueryProfile,
	}
}

func semanticV1RewriteHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL != nil && strings.HasPrefix(r.URL.Path, "/api/v1/") {
			req := r.Clone(r.Context())
			req.URL.Path = "/api/v0/" + strings.TrimPrefix(req.URL.Path, "/api/v1/")
			if req.URL.RawPath != "" && strings.HasPrefix(req.URL.RawPath, "/api/v1/") {
				req.URL.RawPath = "/api/v0/" + strings.TrimPrefix(req.URL.RawPath, "/api/v1/")
			}
			r = req
		}
		next.ServeHTTP(w, r)
	})
}
