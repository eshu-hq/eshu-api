// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

// Query playbooks local compute boot (epic #69, issues #255
// GET /api/v0/query-playbooks and #432 POST /api/v0/query-playbooks/resolve;
// census docs/decisions/query-playbooks-census.md).
//
// Storeless in-binary catalog and resolver (0 PostgreSQL connections,
// 0 Neo4j connections, 0 poolbudget terms, 0 background goroutines):
//   - Flag OFF (default): applyWaveComputeLanes never calls either wirer
//     and builds neither telemetry nor a coreserve mux.
//   - Flag ON with non-production ESHU_QUERY_PROFILE: refuses boot before
//     allocating telemetry or building a mux.
//   - Flag ON with empty deps.APIKey: fails closed unwired without
//     allocating telemetry (d4ReadGate answers 401 externally; direct
//     terminal calls answer local 503 unconfigured).
//   - Flag ON with deps.APIKey: reuses or initializes shared OTEL
//     providers via deps.waveTelemetry(), builds a storeless
//     localquery.NewCoreServeMux, and wraps it with /api/v1/ -> /api/v0/
//     path rewriting while preserving core's 404 on trailing slashes.

const (
	queryPlaybooksV1Prefix = "/api/v1/"
	queryPlaybooksV0Prefix = "/api/v0/"
	queryPlaybooksProfile  = localquery.QueryProfile("production")
)

type queryPlaybooksMuxBuilder func(localquery.CoreServeDeps) (http.Handler, error)

func init() {
	registerWaveLaneWirer(api.WaveLaneQueryPlaybooks, wireQueryPlaybooksLane)
	registerWaveLaneWirer(api.WaveLaneQueryPlaybooksResolve, wireQueryPlaybooksResolveLane)
}

func wireQueryPlaybooksLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireQueryPlaybooksLaneWith(deps, localquery.NewCoreServeMux)
}

func wireQueryPlaybooksResolveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireQueryPlaybooksLaneWith(deps, localquery.NewCoreServeMux)
}

func wireQueryPlaybooksLaneWith(deps waveLaneBootDeps, buildMux queryPlaybooksMuxBuilder) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	if profile := deps.Getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("query playbooks compute: %s=%q in eshu-api's environment; the local lane answers as the %s profile only (unset it or set %s)",
			g2PureQueryProfileEnv, profile, queryPlaybooksProfile, queryPlaybooksProfile)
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
	mux, err := newUnifiedMuxBuilder(deps.unifiedAuth(), buildMux)(queryPlaybooksMuxDeps(deps.Getenv, deps.APIKey, instruments, deps.Log))
	if err != nil {
		if owned && deps.Boot == nil && tel != nil {
			tel.shutdown(context.Background())
		}
		return nil, nil, fmt.Errorf("query playbooks mux: %w", err)
	}
	if owned && deps.Server != nil && tel != nil {
		deps.Server.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return queryPlaybooksHandler(mux), nil, nil
}

func queryPlaybooksMuxDeps(getenv func(string) string, apiKey string, instruments *localtelemetry.Instruments, log *slog.Logger) localquery.CoreServeDeps {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return localquery.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		GraphVerify:               nil,
		GraphDriven:               false,
		GraphBackend:              "",
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   queryPlaybooksProfile,
	}
}

// queryPlaybooksHandler wraps mux so direct /api/v1/* calls rewrite
// identically to api's v1PrefixAliasMiddleware while /api/v0/* calls
// pass straight through with zero extra allocations and trailing-slash
// paths preserve core's 404.
func queryPlaybooksHandler(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, queryPlaybooksV1Prefix) {
			r2 := r.Clone(r.Context())
			u := *r.URL
			u.Path = queryPlaybooksV0Prefix + r.URL.Path[len(queryPlaybooksV1Prefix):]
			if strings.HasPrefix(u.RawPath, queryPlaybooksV1Prefix) {
				u.RawPath = queryPlaybooksV0Prefix + u.RawPath[len(queryPlaybooksV1Prefix):]
			}
			r2.URL = &u
			mux.ServeHTTP(w, r2)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
