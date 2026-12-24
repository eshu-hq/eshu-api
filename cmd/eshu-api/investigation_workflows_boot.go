// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

// Investigation workflows boot (epic #69, issues #239 GET
// /api/v0/investigation-workflows and #430 POST
// /api/v0/investigation-workflows/resolve; census
// docs/decisions/investigation-workflows-census.md).
//
// Storeless (0 PostgreSQL connections, 0 Neo4j connections, 0 poolbudget
// terms, 0 background goroutines): when a lane's compute flag is OFF
// (default), applyWaveComputeLanes never calls its wirer and builds
// neither telemetry nor a handler mux. When ON, each wirer:
//
//   - Refuses boot before allocating telemetry if ESHU_QUERY_PROFILE is
//     set to anything other than "" or "production".
//   - Fails closed unwired when deps.APIKey is empty (missing
//     enforcement source), so d4ReadGate rejects external callers with
//     401 and direct terminal calls answer local 503 unconfigured without
//     allocating telemetry.
//   - Reuses or initializes the boot's shared OTEL providers via
//     deps.waveTelemetry().
//   - Builds a storeless localquery.NewCoreServeMux (DB: nil, Graph: nil,
//     GraphVerify: nil, GraphDriven: false, GraphBackend: "", production
//     profile) serving the deterministic workflow catalog and resolver.
//   - Preserves /api/v1/ alias rewriting when the lane handler is
//     invoked directly, while leaving trailing-slash spellings to answer
//     core's 404.

const (
	investigationWorkflowsV1Prefix        = "/api/v1/"
	investigationWorkflowsV0Prefix        = "/api/v0/"
	investigationWorkflowsQueryProfileEnv = "ESHU_QUERY_PROFILE"
	investigationWorkflowsQueryProfile    = localquery.QueryProfile("production")
)

type investigationWorkflowsMuxBuilder func(localquery.CoreServeDeps) (http.Handler, error)

func init() {
	registerWaveLaneWirer(api.WaveLaneInvestigationWorkflows, wireInvestigationWorkflowsLane)
	registerWaveLaneWirer(api.WaveLaneInvestigationWorkflowsResolve, wireInvestigationWorkflowsResolveLane)
}

func wireInvestigationWorkflowsLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireInvestigationWorkflowsLaneWith(deps, localquery.NewCoreServeMux)
}

func wireInvestigationWorkflowsResolveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireInvestigationWorkflowsLaneWith(deps, localquery.NewCoreServeMux)
}

func wireInvestigationWorkflowsLaneWith(deps waveLaneBootDeps, buildMux investigationWorkflowsMuxBuilder) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = func(string) string { return "" }
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	if profile := deps.Getenv(investigationWorkflowsQueryProfileEnv); !investigationWorkflowsQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("investigation workflows compute: %s=%q in eshu-api's environment; the local lane answers as the %s profile only (unset it or set %s)",
			investigationWorkflowsQueryProfileEnv, profile, investigationWorkflowsQueryProfile, investigationWorkflowsQueryProfile)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	var instruments *localtelemetry.Instruments
	if tel != nil {
		instruments = tel.instruments
	}
	mux, err := newUnifiedMuxBuilder(deps.unifiedAuth(), buildMux)(localquery.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		GraphVerify:               nil,
		GraphDriven:               false,
		GraphBackend:              "",
		Getenv:                    func(string) string { return "" },
		APIKey:                    deps.APIKey,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(deps.Getenv, deps.APIKey != ""),
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    deps.Log,
		Profile:                   investigationWorkflowsQueryProfile,
	})
	if err != nil {
		if owned && deps.Boot == nil && tel != nil {
			tel.shutdown(context.Background())
		}
		return nil, nil, fmt.Errorf("investigation workflows library mux: %w", err)
	}
	if owned && deps.Server != nil && tel != nil {
		deps.Server.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return investigationWorkflowsHandler(mux), nil, nil
}

func investigationWorkflowsQueryProfileValid(value string) bool {
	switch strings.TrimSpace(value) {
	case "", string(investigationWorkflowsQueryProfile):
		return true
	}
	return false
}

// investigationWorkflowsHandler wraps mux so direct /api/v1/* calls
// rewrite identically to api's v1PrefixAliasMiddleware while /api/v0/*
// calls pass straight through and trailing-slash spellings preserve
// core's 404.
func investigationWorkflowsHandler(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, investigationWorkflowsV1Prefix) {
			r2 := r.Clone(r.Context())
			u := *r.URL
			u.Path = investigationWorkflowsV0Prefix + r.URL.Path[len(investigationWorkflowsV1Prefix):]
			if strings.HasPrefix(u.RawPath, investigationWorkflowsV1Prefix) {
				u.RawPath = investigationWorkflowsV0Prefix + u.RawPath[len(investigationWorkflowsV1Prefix):]
			}
			r2.URL = &u
			mux.ServeHTTP(w, r2)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
