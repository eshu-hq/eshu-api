// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"weak"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

// Fact schema versions boot (epic #69, issues #224 GET /api/v0/fact-schema-versions
// and #225 GET /api/v0/fact-schema-versions/{fact_kind}; census
// docs/decisions/fact-schema-versions-census.md).
//
// Storeless local compute (0 PostgreSQL pools, 0 Neo4j drivers, 0 poolbudget
// terms, 0 background goroutines): when both flags are OFF (default), the wave
// dispatcher never calls wireFactSchemaVersionsLane and builds neither
// telemetry nor a mux. When either or both flags are ON, this wirer:
//
//   - Validates ESHU_QUERY_PROFILE ("production" or unset) before touching OTEL
//     or building the mux.
//   - Fails closed unwired when deps.APIKey is empty (missing enforcement
//     source), so g2ReadGate rejects external callers with 401 and direct
//     terminal calls answer local 503 unconfigured without allocating telemetry.
//   - Shares ONE lazily-built storeless localquery.NewCoreServeMux per *boot
//     across both lanes and reuses or initializes the boot's shared OTEL
//     providers via deps.waveTelemetry().
//   - Preserves /api/v1/ alias rewriting when the lane handler is invoked
//     directly, while leaving trailing-slash and multi-segment spellings to
//     answer core's plain-text 404.

const (
	factSchemaVersionsQueryProfile = localquery.QueryProfile("production")
	factSchemaVersionsV1Prefix     = "/api/v1/"
	factSchemaVersionsV0Prefix     = "/api/v0/"
)

type factSchemaVersionsMuxBuilder func(localquery.CoreServeDeps) (http.Handler, error)

type factSchemaVersionsLaneRuntime struct {
	mu      sync.Mutex
	built   bool
	handler http.Handler
	missing []string
	err     error
}

var (
	factSchemaVersionsBootMu    sync.Mutex
	factSchemaVersionsBootCache = map[weak.Pointer[boot]]*factSchemaVersionsLaneRuntime{}
)

func init() {
	registerWaveLaneWirer(api.WaveLaneFactSchemaVersions, wireFactSchemaVersionsLane)
	registerWaveLaneWirer(api.WaveLaneFactSchemaVersionsKind, wireFactSchemaVersionsLane)
}

func wireFactSchemaVersionsLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireFactSchemaVersionsLaneWith(deps, localquery.NewCoreServeMux)
}

func wireFactSchemaVersionsLaneWith(deps waveLaneBootDeps, buildMux factSchemaVersionsMuxBuilder) (http.Handler, []string, error) {
	if deps.Boot == nil {
		return buildFactSchemaVersionsLane(deps, buildMux)
	}
	return factSchemaVersionsRuntimeFor(deps.Boot).resolve(deps, buildMux)
}

func factSchemaVersionsRuntimeFor(b *boot) *factSchemaVersionsLaneRuntime {
	wp := weak.Make(b)
	factSchemaVersionsBootMu.Lock()
	defer factSchemaVersionsBootMu.Unlock()
	if rt, ok := factSchemaVersionsBootCache[wp]; ok {
		return rt
	}
	rt := &factSchemaVersionsLaneRuntime{}
	factSchemaVersionsBootCache[wp] = rt
	runtime.AddCleanup(b, func(key weak.Pointer[boot]) {
		factSchemaVersionsBootMu.Lock()
		delete(factSchemaVersionsBootCache, key)
		factSchemaVersionsBootMu.Unlock()
	}, wp)
	return rt
}

func (rt *factSchemaVersionsLaneRuntime) resolve(deps waveLaneBootDeps, buildMux factSchemaVersionsMuxBuilder) (http.Handler, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.handler, rt.missing, rt.err = buildFactSchemaVersionsLane(deps, buildMux)
	}
	return rt.handler, rt.missing, rt.err
}

func buildFactSchemaVersionsLane(deps waveLaneBootDeps, buildMux factSchemaVersionsMuxBuilder) (http.Handler, []string, error) {
	getenv := deps.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("fact schema versions compute: %s=%q in eshu-api's environment; the local lane answers as the %s profile only (unset it or set %s)",
			g2PureQueryProfileEnv, profile, factSchemaVersionsQueryProfile, factSchemaVersionsQueryProfile)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	deps.Getenv = getenv
	deps.Log = log
	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	var instruments *localtelemetry.Instruments
	if tel != nil {
		instruments = tel.instruments
	}
	mux, err := newUnifiedMuxBuilder(deps.unifiedAuth(), buildMux)(factSchemaVersionsMuxDeps(getenv, deps.APIKey, instruments, log))
	if err != nil {
		if owned && deps.Boot == nil && tel != nil && tel.providers != nil {
			tel.shutdown(context.Background())
		}
		return nil, nil, fmt.Errorf("fact schema versions mux: %w", err)
	}
	if owned && deps.Server != nil && tel != nil && tel.providers != nil {
		deps.Server.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if deps.Server != nil && tel != nil && tel.providers != nil {
		if tp := tel.providers.TracerProvider(); tp != nil {
			deps.Server.WithLibraryTracerProvider(tp)
		}
	}
	return factSchemaVersionsHandler(mux), nil, nil
}

func factSchemaVersionsMuxDeps(getenv func(string) string, apiKey string, instruments *localtelemetry.Instruments, log *slog.Logger) localquery.CoreServeDeps {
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
		Profile:                   factSchemaVersionsQueryProfile,
	}
}

// factSchemaVersionsHandler wraps mux so direct /api/v1/* calls rewrite
// identically to api's v1PrefixAliasMiddleware while /api/v0/* calls pass
// straight through and trailing-slash or multi-segment subtrees stay 404.
func factSchemaVersionsHandler(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, factSchemaVersionsV1Prefix) {
			r2 := r.Clone(r.Context())
			u := *r.URL
			u.Path = factSchemaVersionsV0Prefix + r.URL.Path[len(factSchemaVersionsV1Prefix):]
			if strings.HasPrefix(u.RawPath, factSchemaVersionsV1Prefix) {
				u.RawPath = factSchemaVersionsV0Prefix + u.RawPath[len(factSchemaVersionsV1Prefix):]
			}
			r2.URL = &u
			mux.ServeHTTP(w, r2)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
