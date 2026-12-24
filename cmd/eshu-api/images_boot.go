// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"weak"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Images read boot (epic eshu-hq/eshu-api#69 Lane 2D: #231 GET /api/v0/images
// and #232 GET /api/v0/images/tag-history; census
// docs/decisions/images-census.md).
//
// Strictly Neo4j-only (0 PostgreSQL connections, 0 poolbudget delta,
// DB: nil, GraphDriven: false):
//   - Both flags OFF (default): applyWaveComputeLanes never calls either
//     wirer, touches no graph config or telemetry, and keeps byte-identical
//     W8b-narrow core forward.
//   - Either flag ON: validates ESHU_QUERY_PROFILE (blank or "production"),
//     requires shared-key enforcement (deps.APIKey != ""), and requires the
//     shared memoized graphReadRuntime to be configured and open. Missing
//     shared key or unconfigured/unready graph fails closed unwired (local
//     503, zero core calls, never falling back to relay). Invalid profile,
//     invalid graph config, or driver/mux/telemetry failure refuses boot.
//   - Both lanes share one weak-memoized coreserve mux per *boot over
//     opened.QueryRunner().WithSpanName("images graph read"),
//     wrapped with a /api/v1/ -> /api/v0/ rewrite for direct invocation.
//
// Auth carve-out (#69): ScopedTokenResolver and GovernanceAudit stay nil
// (shared-key AllScopes callers enter local compute behind w8bNarrowReadGate;
// foreign bearer tokens and session cookies relay explicitly to core;
// TagHistoryHandler.Cursors == nil uses unsealed cursors for AllScopes).
const (
	imagesQueryProfile  = localquery.QueryProfile("production")
	imagesGraphBackend  = localquery.GraphBackendNeo4j
	imagesGraphSpanName = "images graph read"
)

func init() {
	registerWaveLaneWirer(api.WaveLaneImages, wireImagesWaveLane)
	registerWaveLaneWirer(api.WaveLaneImagesTagHistory, wireImagesTagHistoryWaveLane)
}

type imagesMuxBuilder func(getenv func(string) string, apiKey string, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error)

// imagesLaneRuntime memoizes one Neo4j-only coreserve mux per *boot so
// both images routes share a single mux.
type imagesLaneRuntime struct {
	buildMux imagesMuxBuilder

	mu  sync.Mutex
	mux http.Handler
}

var (
	imagesBootMu    sync.Mutex
	imagesBootCache = map[weak.Pointer[boot]]*imagesLaneRuntime{}
)

func imagesRuntimeFor(deps waveLaneBootDeps) *imagesLaneRuntime {
	builder := buildImagesMux
	if unified := deps.unifiedAuth(); unified != nil {
		builder = func(getenv func(string) string, apiKey string, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
			return buildImagesMuxWithUnified(unified, getenv, apiKey, graph, instruments, log)
		}
	}
	if deps.Boot == nil {
		return &imagesLaneRuntime{buildMux: builder}
	}
	wp := weak.Make(deps.Boot)
	imagesBootMu.Lock()
	defer imagesBootMu.Unlock()
	if rt, ok := imagesBootCache[wp]; ok {
		return rt
	}
	rt := &imagesLaneRuntime{buildMux: builder}
	imagesBootCache[wp] = rt
	runtime.AddCleanup(deps.Boot, func(key weak.Pointer[boot]) {
		imagesBootMu.Lock()
		delete(imagesBootCache, key)
		imagesBootMu.Unlock()
	}, wp)
	return rt
}

func wireImagesWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireImagesCompute(deps)
}

func wireImagesTagHistoryWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireImagesCompute(deps)
}

func wireImagesCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	getenv := deps.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !envPresent(getenv, graphread.EnvURI) {
		return nil, []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}
	if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q is unsupported; leave blank or set %q",
			g2PureQueryProfileEnv, strings.TrimSpace(profile), imagesQueryProfile)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	if deps.Graph == nil {
		return nil, []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}
	_, enabled, err := deps.Graph.load()
	if err != nil {
		return nil, nil, err
	}
	if !enabled {
		return nil, []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}
	opened, err := deps.Graph.open()
	if err != nil {
		return nil, nil, err
	}
	var runner *graphread.QueryRunner
	if opened != nil {
		runner = opened.QueryRunner().WithSpanName(imagesGraphSpanName)
	}
	if runner == nil {
		return nil, []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}

	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	var instruments *localtelemetry.Instruments
	if tel != nil {
		instruments = tel.instruments
	}
	rt := imagesRuntimeFor(deps)
	mux, err := rt.resolveMux(getenv, deps.APIKey, runner, instruments, log)
	if err != nil {
		return nil, nil, err
	}
	if owned && tel != nil {
		if deps.Server != nil {
			deps.Server.WithMetricsAppender(tel.writeMetrics)
		}
		if tel.providers != nil {
			tel.installGlobals()
			if deps.Server != nil {
				if tp := tel.providers.TracerProvider(); tp != nil {
					deps.Server.WithLibraryTracerProvider(tp)
				}
			}
		}
	}
	return mux, nil, nil
}

func (rt *imagesLaneRuntime) resolveMux(getenv func(string) string, apiKey string, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.mux != nil {
		return rt.mux, nil
	}
	builder := rt.buildMux
	if builder == nil {
		builder = buildImagesMux
	}
	mux, err := builder(getenv, apiKey, graph, instruments, log)
	if err != nil {
		return nil, err
	}
	rt.mux = mux
	return mux, nil
}

// imagesGateGetenv is the filtered empty allowlist for the images coreserve
// mux: neither ImageHandler nor TagHistoryHandler reads environment keys, and
// an explicit non-nil function prevents coreserve from falling back to os.Getenv.
func imagesGateGetenv(string) string { return "" }

func buildImagesMux(getenv func(string) string, apiKey string, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildImagesMuxWithUnified(nil, getenv, apiKey, graph, instruments, log)
}

func buildImagesMuxWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	if graph == nil {
		return nil, fmt.Errorf("images library mux requires a graph runner")
	}
	mux, err := newCoreServeMuxWithUnified(unified, imagesMuxDeps(getenv, apiKey, graph, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("images library mux: %w", err)
	}
	return wrapImagesV1Rewrite(mux), nil
}

func imagesMuxDeps(getenv func(string) string, apiKey string, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger) localquery.CoreServeDeps {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return localquery.CoreServeDeps{
		DB:                        nil,
		Graph:                     graph,
		GraphBackend:              imagesGraphBackend,
		GraphDriven:               false,
		Getenv:                    imagesGateGetenv,
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   imagesQueryProfile,
	}
}

// wrapImagesV1Rewrite rewrites /api/v1/* to /api/v0/* so direct invocations of
// the images handler accept /api/v1/images and /api/v1/images/tag-history while
// requests already rewritten by api's v1PrefixAliasMiddleware pass through untouched.
func wrapImagesV1Rewrite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			r2 := r.Clone(r.Context())
			u := *r.URL
			u.Path = "/api/v0/" + strings.TrimPrefix(r.URL.Path, "/api/v1/")
			if strings.HasPrefix(u.RawPath, "/api/v1/") {
				u.RawPath = "/api/v0/" + strings.TrimPrefix(u.RawPath, "/api/v1/")
			}
			r2.URL = &u
			next.ServeHTTP(w, r2)
			return
		}
		next.ServeHTTP(w, r)
	})
}
